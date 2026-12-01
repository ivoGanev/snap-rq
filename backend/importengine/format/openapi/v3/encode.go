package v3

import (
	"encoding/json"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"

	"snap-rq/backend/importengine/format/openapi/api"
)

// Encode writes the model as an OpenAPI 3.0 or 3.1 JSON document.
func Encode(a *api.API, version string) ([]byte, error) {
	v, err := Version(version)
	if err != nil {
		return nil, err
	}
	title := a.Title
	if title == "" {
		title = "SnapRQ export"
	}
	doc := &openapi3.T{
		OpenAPI: v,
		Info:    &openapi3.Info{Title: title, Version: orDefault(a.Version, "1.0.0")},
		Paths:   openapi3.NewPaths(),
	}
	doc.Servers = encodeServers(a.Servers)

	tags := map[string]bool{}
	for _, op := range a.Operations {
		item := doc.Paths.Value(op.Path)
		if item == nil {
			item = &openapi3.PathItem{}
			doc.Paths.Set(op.Path, item)
		}
		item.SetOperation(op.Method, operationFor(op))
		for _, t := range op.Tags {
			if !tags[t] {
				tags[t] = true
				doc.Tags = append(doc.Tags, &openapi3.Tag{Name: t})
			}
		}
	}
	return json.MarshalIndent(doc, "", "  ")
}

func operationFor(op api.Operation) *openapi3.Operation {
	o := &openapi3.Operation{
		Summary:     op.Summary,
		OperationID: op.OperationName,
		Tags:        op.Tags,
		Deprecated:  op.Deprecated,
		Responses:   openapi3.NewResponses(),
	}
	o.Responses.Set("200", &openapi3.ResponseRef{Value: openapi3.NewResponse().WithDescription("OK")})
	if len(op.Servers) > 0 {
		servers := encodeServers(op.Servers)
		o.Servers = &servers
	}
	for _, p := range op.Parameters {
		param := &openapi3.Parameter{
			Name:     p.Name,
			In:       string(p.In),
			Required: p.Required || p.In == api.InPath,
			Schema:   &openapi3.SchemaRef{Value: openapi3.NewStringSchema()},
		}
		if p.Example != "" {
			param.Example = p.Example
		}
		o.Parameters = append(o.Parameters, &openapi3.ParameterRef{Value: param})
	}
	if op.Body != nil {
		o.RequestBody = &openapi3.RequestBodyRef{Value: requestBody(op.Body)}
	}
	return o
}

func requestBody(b *api.Body) *openapi3.RequestBody {
	mt := &openapi3.MediaType{}
	if len(b.Fields) > 0 {
		schema := openapi3.NewObjectSchema()
		for _, f := range b.Fields {
			schema.WithProperty(f, openapi3.NewStringSchema())
		}
		mt.Schema = schema.NewRef()
	}
	if b.Example != "" {
		var parsed any
		if strings.Contains(b.MediaType, "json") && json.Unmarshal([]byte(b.Example), &parsed) == nil {
			mt.Example = parsed
		} else {
			mt.Example = b.Example
		}
	}
	return &openapi3.RequestBody{Content: openapi3.Content{b.MediaType: mt}}
}

func encodeServers(list []api.Server) openapi3.Servers {
	var out openapi3.Servers
	for _, s := range list {
		srv := &openapi3.Server{URL: s.URL}
		for name, def := range s.Variables {
			if srv.Variables == nil {
				srv.Variables = map[string]*openapi3.ServerVariable{}
			}
			srv.Variables[name] = &openapi3.ServerVariable{Default: def}
		}
		out = append(out, srv)
	}
	return out
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
