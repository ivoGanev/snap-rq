// Package api is the OpenAPI format's own model of an API: what any spec
// version describes, without the version's layout. It is internal to the
// OpenAPI format; the rest of the engine sees catalogs.
package api

import (
	"sort"
	"strings"
)

type API struct {
	Title      string
	Version    string
	Servers    []Server
	Operations []Operation
	Security   []SecurityScheme
}

// OperationID is the identity used by diff and sync: method and normalised path.
type OperationID string

type Operation struct {
	ID            OperationID
	Method        string // upper case
	Path          string // "/users/{id}"
	OperationName string // the spec's operationId
	Summary       string
	Tags          []string
	Parameters    []Parameter
	Body          *Body
	Security      []string // names of the schemes that apply
	Servers       []Server // the servers that apply: the operation's, its path's, or the spec's
	Deprecated    bool
}

type Location string

const (
	InPath   Location = "path"
	InQuery  Location = "query"
	InHeader Location = "header"
	InCookie Location = "cookie"
)

type Parameter struct {
	Name     string
	In       Location
	Required bool
	Example  string
}

type Body struct {
	MediaType string
	Example   string
	Fields    []string // form and multipart field names
}

type Server struct {
	URL       string
	Variables map[string]string // name → default
}

type SecurityScheme struct {
	Name      string
	Type      string // "http", "apiKey", "oauth2", "openIdConnect"
	In        string // for apiKey: header, query, cookie
	ParamName string // for apiKey: the header, query or cookie name
	Scheme    string // for http: "bearer", "basic"
}

// NewID builds an operation's identity. Trailing slashes are dropped and
// method case is ignored, so "get /pets/" and "GET /pets" are the same.
func NewID(method, path string) OperationID {
	if len(path) > 1 {
		path = strings.TrimRight(path, "/")
	}
	if path == "" {
		path = "/"
	}
	return OperationID(strings.ToUpper(method) + " " + path)
}

// Merge adds other's operations and security schemes. Servers stay per
// operation, so specs with different servers keep them.
func (a *API) Merge(other *API) {
	if a.Title == "" {
		a.Title = other.Title
	}
	if a.Version == "" {
		a.Version = other.Version
	}
	if len(a.Servers) == 0 {
		a.Servers = other.Servers
	}
	a.Operations = append(a.Operations, other.Operations...)
	have := map[string]bool{}
	for _, s := range a.Security {
		have[s.Name] = true
	}
	for _, s := range other.Security {
		if !have[s.Name] {
			a.Security = append(a.Security, s)
		}
	}
}

// Sort orders operations by path then method.
func (a *API) Sort() {
	sort.SliceStable(a.Operations, func(i, j int) bool {
		oi, oj := a.Operations[i], a.Operations[j]
		if oi.Path != oj.Path {
			return oi.Path < oj.Path
		}
		return oi.Method < oj.Method
	})
}
