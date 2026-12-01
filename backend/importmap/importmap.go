// Package importmap maps between the import engine's requests and what SnapRQ
// stores in http_requests.
//
// SnapRQ has one form type (form-data) and no "no body" type, and doesn't
// store auth or variables. So every catalog is put through this mapping
// (Normalise) before it is compared with requests read back from the database;
// otherwise every review would show differences SnapRQ can't keep.
package importmap

import (
	"encoding/json"
	"strings"

	"snap-rq/backend/importengine/catalog"
	"snap-rq/backend/models"
)

// Columns is a request as http_requests stores it.
type Columns struct {
	Name, URL, Method, Body, BodyType, BodyForm, Headers string
}

func ToColumns(r catalog.Request) Columns {
	c := Columns{Name: r.Name, URL: r.URL, Method: strings.ToUpper(r.Method), BodyType: "json"}
	lines := make([]string, len(r.Headers))
	for i, h := range r.Headers {
		lines[i] = h.Name + ": " + h.Value
	}
	c.Headers = strings.Join(lines, "\n")
	switch r.Body.Type {
	case catalog.BodyJSON:
		c.Body = r.Body.Text
	case catalog.BodyText:
		c.BodyType, c.Body = "text", r.Body.Text
	case catalog.BodyForm, catalog.BodyMultipart:
		c.BodyType = "form-data"
		rows := make([]models.FormField, len(r.Body.Fields))
		for i, f := range r.Body.Fields {
			rows[i] = models.FormField{Key: f.Name, Type: "text", Value: f.Value, Enabled: true}
		}
		data, _ := json.Marshal(rows)
		c.BodyForm = string(data)
	}
	return c
}

// FromRequest is a stored request as the catalog sees it. SnapRQ has no
// "no body" type: an empty json or text body reads as none.
func FromRequest(m models.HttpRequest, id catalog.ItemID) catalog.Request {
	r := catalog.Request{ID: id, Name: m.Name, Method: strings.ToUpper(m.Method), URL: m.URL, Body: catalog.Body{Type: catalog.BodyNone}}
	for _, line := range strings.Split(m.RequestHeaders, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		name, value, _ := strings.Cut(line, ":")
		r.Headers = append(r.Headers, catalog.Header{Name: strings.TrimSpace(name), Value: strings.TrimSpace(value)})
	}
	switch m.BodyType {
	case "form-data":
		fields, _ := models.ParseFormFields(m.BodyForm)
		if len(fields) > 0 {
			r.Body.Type = catalog.BodyMultipart
			for _, f := range fields {
				r.Body.Fields = append(r.Body.Fields, catalog.Header{Name: f.Key, Value: f.Value})
			}
		}
	case "text":
		if m.Body != "" {
			r.Body = catalog.Body{Type: catalog.BodyText, Text: m.Body}
		}
	default:
		if m.Body != "" {
			r.Body = catalog.Body{Type: catalog.BodyJSON, Text: m.Body}
		}
	}
	return r
}

// Normalise puts every request through what SnapRQ can store, so a catalog
// from a format compares with requests read back from the database without
// differences SnapRQ can't keep (form vs multipart, an empty body).
func Normalise(c *catalog.Catalog) *catalog.Catalog {
	out := &catalog.Catalog{Title: c.Title, Folders: normaliseFolders(c.Folders)}
	return out
}

func normaliseFolders(folders []catalog.Folder) []catalog.Folder {
	out := make([]catalog.Folder, len(folders))
	for i, f := range folders {
		out[i] = catalog.Folder{Name: f.Name, Folders: normaliseFolders(f.Folders)}
		for _, r := range f.Requests {
			c := ToColumns(r)
			back := FromRequest(models.HttpRequest{
				Name: c.Name, URL: c.URL, Method: c.Method, Body: c.Body,
				BodyType: c.BodyType, BodyForm: c.BodyForm, RequestHeaders: c.Headers,
			}, r.ID)
			out[i].Requests = append(out[i].Requests, back)
		}
	}
	return out
}
