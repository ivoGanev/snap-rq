package openapi

import (
	"net/url"
	"regexp"
	"sort"
	"strings"

	"snap-rq/backend/importengine/catalog"
	"snap-rq/backend/importengine/format"
	"snap-rq/backend/importengine/format/openapi/api"
)

var (
	specParam     = regexp.MustCompile(`\{([^{}]+)\}`)            // {id}
	templateParam = regexp.MustCompile(`\{\{\s*([^{}]+?)\s*\}\}`) // {{id}}
)

// toCatalog makes the requests an API describes: one folder per first tag
// (or the title), parameters as {{variables}}, bodies from examples.
func toCatalog(a *api.API) *catalog.Catalog {
	fallback := a.Title
	if fallback == "" {
		fallback = "Default"
	}
	byName := map[string]*catalog.Folder{}
	var order []string
	for _, op := range a.Operations {
		name := fallback
		if len(op.Tags) > 0 && strings.TrimSpace(op.Tags[0]) != "" {
			name = op.Tags[0]
		}
		f, ok := byName[name]
		if !ok {
			f = &catalog.Folder{Name: name}
			byName[name] = f
			order = append(order, name)
		}
		f.Requests = append(f.Requests, request(op))
	}
	c := &catalog.Catalog{Title: a.Title}
	for _, name := range order {
		c.Folders = append(c.Folders, *byName[name])
	}
	c.Sort()
	return c
}

func request(op api.Operation) catalog.Request {
	r := catalog.Request{
		ID:     catalog.ItemID(op.ID),
		Name:   firstNonEmpty(op.Summary, op.OperationName, string(op.ID)),
		Method: op.Method,
		Body:   catalog.Body{Type: catalog.BodyNone},
	}

	var query, cookies []string
	for _, p := range op.Parameters {
		switch p.In {
		case api.InQuery:
			query = append(query, p.Name+"={{"+p.Name+"}}")
		case api.InHeader:
			r.Headers = append(r.Headers, catalog.Header{Name: p.Name, Value: "{{" + p.Name + "}}"})
		case api.InCookie:
			cookies = append(cookies, p.Name+"={{"+p.Name+"}}")
		}
	}
	if len(cookies) > 0 {
		r.Headers = append(r.Headers, catalog.Header{Name: "Cookie", Value: strings.Join(cookies, "; ")})
	}

	r.URL = serverURL(op.Servers) + specParam.ReplaceAllString(op.Path, "{{$1}}")
	if len(query) > 0 {
		r.URL += "?" + strings.Join(query, "&")
	}
	if op.Body != nil {
		r.Body = body(op.Body)
	}
	return r
}

// serverURL is the first server with its variables filled in: the default
// when there is one, a {{variable}} otherwise.
//
// A relative server ("/api/v3"), or none, gets {{baseUrl}} in front: the
// requests can be sent once the environment sets it.
func serverURL(servers []api.Server) string {
	if len(servers) == 0 {
		return "{{baseUrl}}"
	}
	s := servers[0]
	u := specParam.ReplaceAllStringFunc(s.URL, func(m string) string {
		name := m[1 : len(m)-1]
		if def := s.Variables[name]; def != "" {
			return def
		}
		return "{{" + name + "}}"
	})
	u = strings.TrimRight(u, "/")
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "{{") {
		u = "{{baseUrl}}" + u
	}
	return u
}

func body(b *api.Body) catalog.Body {
	mt := strings.ToLower(b.MediaType)
	switch {
	case strings.Contains(mt, "json"):
		text := b.Example
		if text == "" {
			text = "{}"
		}
		return catalog.Body{Type: catalog.BodyJSON, Text: text}
	case (mt == "application/x-www-form-urlencoded" || strings.HasPrefix(mt, "multipart/")) && len(b.Fields) == 0:
		return catalog.Body{Type: catalog.BodyNone}
	case mt == "application/x-www-form-urlencoded":
		return catalog.Body{Type: catalog.BodyForm, Fields: fields(b.Fields)}
	case strings.HasPrefix(mt, "multipart/"):
		return catalog.Body{Type: catalog.BodyMultipart, Fields: fields(b.Fields)}
	case b.Example != "":
		return catalog.Body{Type: catalog.BodyText, Text: b.Example}
	default:
		return catalog.Body{Type: catalog.BodyNone}
	}
}

func fields(names []string) []catalog.Header {
	out := make([]catalog.Header, len(names))
	for i, n := range names {
		out[i] = catalog.Header{Name: n}
	}
	return out
}

var writableMethods = map[string]bool{
	"GET": true, "PUT": true, "POST": true, "DELETE": true,
	"OPTIONS": true, "HEAD": true, "PATCH": true, "TRACE": true,
}

// Headers OpenAPI describes elsewhere: a header parameter with one of these
// names is ignored by the spec.
var reservedHeaders = map[string]bool{"content-type": true, "accept": true, "authorization": true}

// fromCatalog describes a catalog as an API for export. Folder names become
// tags. A request whose method OpenAPI can't describe, or whose method and
// path another request already has, is left out with a warning.
func fromCatalog(c *catalog.Catalog) (*api.API, []format.Warning) {
	a := &api.API{Title: c.Title}
	warnings := []format.Warning{}
	seen := map[api.OperationID]bool{}
	origins := map[string]int{}

	c.Walk(func(folders []string, r catalog.Request) {
		method := strings.ToUpper(strings.TrimSpace(r.Method))
		if !writableMethods[method] {
			warnings = append(warnings, format.Warning{Message: r.Name + ": method " + method + " can't be described in OpenAPI"})
			return
		}
		origin, path, rawQuery := splitURL(r.URL)
		op := api.Operation{
			Method:  method,
			Path:    templateParam.ReplaceAllString(path, "{$1}"),
			Summary: r.Name,
			Tags:    []string{strings.Join(folders, " / ")},
		}
		op.ID = api.NewID(op.Method, op.Path)
		if seen[op.ID] {
			warnings = append(warnings, format.Warning{Message: r.Name + ": another request already uses " + string(op.ID)})
			return
		}
		seen[op.ID] = true
		if origin != "" {
			origins[origin]++
			op.Servers = []api.Server{server(origin)}
		}

		for _, m := range specParam.FindAllStringSubmatch(op.Path, -1) {
			op.Parameters = append(op.Parameters, api.Parameter{Name: m[1], In: api.InPath, Required: true})
		}
		if q, err := url.ParseQuery(rawQuery); err == nil {
			for _, name := range sortedKeys(q) {
				op.Parameters = append(op.Parameters, api.Parameter{Name: name, In: api.InQuery, Example: literal(q.Get(name))})
			}
		}
		for _, h := range r.Headers {
			if !reservedHeaders[strings.ToLower(h.Name)] {
				op.Parameters = append(op.Parameters, api.Parameter{Name: h.Name, In: api.InHeader, Example: literal(h.Value)})
			}
		}
		op.Body = exportBody(r.Body)
		a.Operations = append(a.Operations, op)
	})

	main := mostUsed(origins)
	if main != "" {
		a.Servers = []api.Server{server(main)}
	}
	for i := range a.Operations {
		if len(a.Operations[i].Servers) > 0 && a.Operations[i].Servers[0].URL == server(main).URL {
			a.Operations[i].Servers = nil
		}
	}
	a.Sort()
	return a, warnings
}

// splitURL separates "https://api.example.com/users?id=1" into origin, path
// and query. A URL starting with a {{variable}} keeps it as the origin.
func splitURL(raw string) (origin, path, query string) {
	raw = strings.TrimSpace(raw)
	if i := strings.Index(raw, "?"); i >= 0 {
		raw, query = raw[:i], raw[i+1:]
	}
	if loc := templateParam.FindStringIndex(raw); loc != nil && loc[0] == 0 {
		origin, path = raw[:loc[1]], raw[loc[1]:]
	} else if u, err := url.Parse(raw); err == nil && u.Scheme != "" && u.Host != "" {
		origin, path = u.Scheme+"://"+u.Host, u.Path
	} else {
		path = raw
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return origin, path, query
}

// server turns an origin into a server; a {{variable}} origin becomes a
// server variable with no default.
func server(origin string) api.Server {
	if m := templateParam.FindStringSubmatch(origin); m != nil {
		return api.Server{URL: "{" + m[1] + "}", Variables: map[string]string{m[1]: ""}}
	}
	return api.Server{URL: origin}
}

func exportBody(b catalog.Body) *api.Body {
	names := func() []string {
		out := make([]string, len(b.Fields))
		for i, f := range b.Fields {
			out[i] = f.Name
		}
		return out
	}
	switch b.Type {
	case catalog.BodyJSON:
		return &api.Body{MediaType: "application/json", Example: b.Text}
	case catalog.BodyText:
		return &api.Body{MediaType: "text/plain", Example: b.Text}
	case catalog.BodyForm:
		return &api.Body{MediaType: "application/x-www-form-urlencoded", Fields: names()}
	case catalog.BodyMultipart:
		return &api.Body{MediaType: "multipart/form-data", Fields: names()}
	default:
		return nil
	}
}

// literal keeps a value as an example only when it isn't a {{variable}}.
func literal(v string) string {
	if templateParam.MatchString(v) {
		return ""
	}
	return v
}

func mostUsed(counts map[string]int) string {
	best, n := "", 0
	for _, k := range sortedKeys(counts) {
		if counts[k] > n {
			best, n = k, counts[k]
		}
	}
	return best
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
