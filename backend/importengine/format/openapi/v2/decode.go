// Package v2 reads Swagger / OpenAPI 2.0 into the same model as OpenAPI 3:
// host + basePath + the first scheme become the server, an "in: body"
// parameter becomes the body, and formData parameters become form fields. 2.0
// is read-only: exports are written as OpenAPI 3.
package v2

import (
	"slices"
	"sort"
	"strings"

	"github.com/getkin/kin-openapi/openapi2"

	"snap-rq/backend/importengine/format/openapi/api"
)

func Decode(data []byte) (*api.API, error) {
	var doc openapi2.T
	if err := openapi2.UnmarshalFromData(data, &doc); err != nil {
		return nil, err
	}
	a := &api.API{
		Title:    strings.TrimSpace(doc.Info.Title),
		Version:  doc.Info.Version,
		Servers:  servers(doc.Schemes, doc.Host, doc.BasePath),
		Security: securitySchemes(doc.SecurityDefinitions),
	}
	for path, item := range doc.Paths {
		if item == nil {
			continue
		}
		for method, op := range item.Operations() {
			a.Operations = append(a.Operations, operation(&doc, a.Servers, path, method, item, op))
		}
	}
	a.Sort()
	return a, nil
}

// servers builds the one server 2.0 describes from host, basePath and the
// first scheme. Without a host the base path alone is kept, so URLs still
// carry it.
func servers(schemes []string, host, basePath string) []api.Server {
	if host == "" && basePath == "" {
		return nil
	}
	url := basePath
	if host != "" {
		scheme := "https"
		if len(schemes) > 0 {
			scheme = schemes[0]
		}
		url = scheme + "://" + host + basePath
	}
	return []api.Server{{URL: strings.TrimRight(url, "/")}}
}

func operation(doc *openapi2.T, srv []api.Server, path, method string, item *openapi2.PathItem, op *openapi2.Operation) api.Operation {
	o := api.Operation{
		ID:            api.NewID(method, path),
		Method:        strings.ToUpper(method),
		Path:          path,
		OperationName: op.OperationID,
		Summary:       strings.TrimSpace(op.Summary),
		Tags:          op.Tags,
		Servers:       srv,
		Deprecated:    op.Deprecated,
	}
	if len(op.Schemes) > 0 && len(srv) > 0 {
		o.Servers = servers(op.Schemes, doc.Host, doc.BasePath)
	}

	consumes := op.Consumes
	if len(consumes) == 0 {
		consumes = doc.Consumes
	}
	var form []string
	multipart := false
	at := map[string]int{}
	for _, list := range []openapi2.Parameters{item.Parameters, op.Parameters} {
		for _, p := range list {
			p = resolve(doc, p)
			if p == nil {
				continue
			}
			switch p.In {
			case "body":
				o.Body = &api.Body{MediaType: firstOr(consumes, "application/json"), Example: schemaExample(p)}
			case "formData":
				form = append(form, p.Name)
				if p.Type != nil && p.Type.Is("file") {
					multipart = true
				}
			case "path", "query", "header":
				ap := api.Parameter{Name: p.Name, In: api.Location(p.In), Required: p.Required, Example: example(p)}
				key := p.In + "\x00" + p.Name
				if i, ok := at[key]; ok {
					o.Parameters[i] = ap
					continue
				}
				at[key] = len(o.Parameters)
				o.Parameters = append(o.Parameters, ap)
			}
		}
	}
	if len(form) > 0 && o.Body == nil {
		mediaType := "application/x-www-form-urlencoded"
		if multipart || contains(consumes, "multipart/form-data") {
			mediaType = "multipart/form-data"
		}
		sort.Strings(form)
		o.Body = &api.Body{MediaType: mediaType, Fields: form}
	}

	requirements := doc.Security
	if op.Security != nil {
		requirements = *op.Security
	}
	o.Security = schemeNames(requirements)
	return o
}

// resolve follows a parameter's $ref into the document's shared parameters.
func resolve(doc *openapi2.T, p *openapi2.Parameter) *openapi2.Parameter {
	if p == nil || p.Ref == "" {
		return p
	}
	return doc.Parameters[strings.TrimPrefix(p.Ref, "#/parameters/")]
}

// example uses x-example, the vendor extension 2.0 specs use for this.
func example(p *openapi2.Parameter) string {
	if v, ok := p.Extensions["x-example"]; ok {
		return api.ExampleText(v)
	}
	return ""
}

func schemaExample(p *openapi2.Parameter) string {
	if p.Schema != nil && p.Schema.Value != nil && p.Schema.Value.Example != nil {
		return api.ExampleText(p.Schema.Value.Example)
	}
	return ""
}

func securitySchemes(defs map[string]*openapi2.SecurityScheme) []api.SecurityScheme {
	names := make([]string, 0, len(defs))
	for name := range defs {
		names = append(names, name)
	}
	sort.Strings(names)
	var out []api.SecurityScheme
	for _, name := range names {
		s := defs[name]
		if s == nil {
			continue
		}
		scheme := api.SecurityScheme{Name: name, Type: s.Type, In: s.In, ParamName: s.Name}
		if s.Type == "basic" {
			scheme.Type, scheme.Scheme = "http", "basic"
		}
		out = append(out, scheme)
	}
	return out
}

func schemeNames(reqs openapi2.SecurityRequirements) []string {
	seen := map[string]bool{}
	var out []string
	for _, req := range reqs {
		for name := range req {
			if !seen[name] {
				seen[name] = true
				out = append(out, name)
			}
		}
	}
	sort.Strings(out)
	return out
}

func firstOr(list []string, def string) string {
	if len(list) > 0 {
		return list[0]
	}
	return def
}

func contains(list []string, s string) bool {
	return slices.Contains(list, s)
}
