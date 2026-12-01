// Package v3 reads and writes OpenAPI 3.0 and 3.1 documents.
package v3

import (
	"fmt"
	"sort"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"

	"snap-rq/backend/importengine/format/openapi/api"
)

// Decode reads one OpenAPI 3.x document into the model. External refs stay
// off: a document must not make the app read other files or URLs.
func Decode(data []byte) (*api.API, error) {
	loader := openapi3.NewLoader()
	loader.IsExternalRefsAllowed = false
	doc, err := loader.LoadFromData(data)
	if err != nil {
		return nil, err
	}
	return FromDoc(doc), nil
}

// FromDoc reads a parsed document, with its refs resolved, into the model.
// Swagger 2.0 comes here too, converted to 3.0 first.
func FromDoc(doc *openapi3.T) *api.API {
	a := &api.API{Servers: servers(doc.Servers), Security: securitySchemes(doc.Components)}
	if doc.Info != nil {
		a.Title, a.Version = strings.TrimSpace(doc.Info.Title), doc.Info.Version
	}
	if doc.Paths == nil {
		return a
	}
	items := doc.Paths.Map()
	for path, item := range items {
		if item == nil {
			continue
		}
		pathServers := a.Servers
		if len(item.Servers) > 0 {
			pathServers = servers(item.Servers)
		}
		for method, op := range item.Operations() {
			a.Operations = append(a.Operations, operation(doc, path, method, item, op, pathServers))
		}
	}
	a.Sort()
	return a
}

func operation(doc *openapi3.T, path, method string, item *openapi3.PathItem, op *openapi3.Operation, pathServers []api.Server) api.Operation {
	o := api.Operation{
		ID:            api.NewID(method, path),
		Method:        strings.ToUpper(method),
		Path:          path,
		OperationName: op.OperationID,
		Summary:       strings.TrimSpace(op.Summary),
		Tags:          op.Tags,
		Parameters:    parameters(item.Parameters, op.Parameters),
		Body:          body(op.RequestBody),
		Servers:       pathServers,
		Deprecated:    op.Deprecated,
	}
	if op.Servers != nil && len(*op.Servers) > 0 {
		o.Servers = servers(*op.Servers)
	}
	requirements := doc.Security
	if op.Security != nil {
		requirements = *op.Security
	}
	o.Security = schemeNames(requirements)
	return o
}

// parameters merges path-level parameters with the operation's; the
// operation's win for the same name and location.
func parameters(pathLevel, opLevel openapi3.Parameters) []api.Parameter {
	var out []api.Parameter
	at := map[string]int{}
	for _, list := range []openapi3.Parameters{pathLevel, opLevel} {
		for _, ref := range list {
			if ref == nil || ref.Value == nil {
				continue
			}
			p := ref.Value
			ap := api.Parameter{
				Name:     p.Name,
				In:       api.Location(p.In),
				Required: p.Required,
				Example:  parameterExample(p),
			}
			key := p.In + "\x00" + p.Name
			if i, ok := at[key]; ok {
				out[i] = ap
				continue
			}
			at[key] = len(out)
			out = append(out, ap)
		}
	}
	return out
}

func parameterExample(p *openapi3.Parameter) string {
	if p.Example != nil {
		return api.ExampleText(p.Example)
	}
	if ex := firstExample(p.Examples); ex != nil {
		return api.ExampleText(ex)
	}
	if p.Schema != nil && p.Schema.Value != nil && p.Schema.Value.Example != nil {
		return api.ExampleText(p.Schema.Value.Example)
	}
	return ""
}

// mediaPreference picks which of a body's media types a request sends.
var mediaPreference = []string{
	"application/json",
	"application/x-www-form-urlencoded",
	"multipart/form-data",
}

func body(ref *openapi3.RequestBodyRef) *api.Body {
	if ref == nil || ref.Value == nil || len(ref.Value.Content) == 0 {
		return nil
	}
	content := ref.Value.Content
	mediaType := ""
	for _, want := range mediaPreference {
		if content[want] != nil {
			mediaType = want
			break
		}
	}
	if mediaType == "" {
		types := make([]string, 0, len(content))
		for t := range content {
			types = append(types, t)
		}
		sort.Strings(types)
		mediaType = types[0]
		for _, t := range types {
			if strings.HasSuffix(t, "+json") {
				mediaType = t
				break
			}
		}
	}
	mt := content[mediaType]
	b := &api.Body{MediaType: mediaType}
	if mt == nil {
		return nil
	}
	switch {
	case mt.Example != nil:
		b.Example = api.ExampleText(mt.Example)
	case firstExample(mt.Examples) != nil:
		b.Example = api.ExampleText(firstExample(mt.Examples))
	case strings.Contains(mediaType, "json"):
		if v := exampleFor(mt.Schema); v != nil {
			b.Example = api.ExampleText(v)
		}
	}
	if mt.Schema != nil && mt.Schema.Value != nil {
		for name := range mt.Schema.Value.Properties {
			b.Fields = append(b.Fields, name)
		}
		sort.Strings(b.Fields)
	}
	// A body with neither a schema nor an example value has nothing to send,
	// like GitHub's optional JSON body on some GET requests.
	if mt.Schema == nil && b.Example == "" {
		return nil
	}
	return b
}

// firstExample is the value of the alphabetically first named example, so
// the choice doesn't change between reads.
func firstExample(examples openapi3.Examples) any {
	names := make([]string, 0, len(examples))
	for name, ex := range examples {
		if ex != nil && ex.Value != nil {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	sort.Strings(names)
	return examples[names[0]].Value.Value
}

func servers(list openapi3.Servers) []api.Server {
	out := make([]api.Server, 0, len(list))
	for _, s := range list {
		if s == nil {
			continue
		}
		srv := api.Server{URL: s.URL}
		if len(s.Variables) > 0 {
			srv.Variables = map[string]string{}
			for name, v := range s.Variables {
				if v != nil {
					srv.Variables[name] = v.Default
				}
			}
		}
		out = append(out, srv)
	}
	return out
}

func securitySchemes(c *openapi3.Components) []api.SecurityScheme {
	if c == nil {
		return nil
	}
	names := make([]string, 0, len(c.SecuritySchemes))
	for name := range c.SecuritySchemes {
		names = append(names, name)
	}
	sort.Strings(names)
	var out []api.SecurityScheme
	for _, name := range names {
		ref := c.SecuritySchemes[name]
		if ref == nil || ref.Value == nil {
			continue
		}
		s := ref.Value
		out = append(out, api.SecurityScheme{
			Name: name, Type: s.Type, In: s.In, ParamName: s.Name, Scheme: strings.ToLower(s.Scheme),
		})
	}
	return out
}

func schemeNames(reqs openapi3.SecurityRequirements) []string {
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

// Version returns "3.0.3" or "3.1.0" for an export version such as "3.1".
func Version(v string) (string, error) {
	switch v {
	case "", "3.0", "3.0.3":
		return "3.0.3", nil
	case "3.1", "3.1.0":
		return "3.1.0", nil
	default:
		return "", fmt.Errorf("OpenAPI version %q can't be written; use 3.0 or 3.1", v)
	}
}
