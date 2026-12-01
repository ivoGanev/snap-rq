// Package catalog is the neutral set of requests every format reads into and
// writes from. It knows nothing about OpenAPI, Postman or the database.
package catalog

type Catalog struct {
	Title   string   `json:"title"`
	Folders []Folder `json:"folders"`
}

type Folder struct {
	Name     string    `json:"name"`
	Folders  []Folder  `json:"folders,omitempty"`
	Requests []Request `json:"requests"`
}

// ItemID identifies a request within its source, such as "GET /users/{id}"
// for OpenAPI or an item's id for Postman. Sync matches requests by it.
type ItemID string

type Request struct {
	ID        ItemID            `json:"id"`
	Name      string            `json:"name"`
	Method    string            `json:"method"`
	URL       string            `json:"url"`
	Headers   []Header          `json:"headers,omitempty"`
	Body      Body              `json:"body"`
	Auth      *Auth             `json:"auth,omitempty"`
	Variables map[string]string `json:"variables,omitempty"`
}

type Header struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type BodyType string

const (
	BodyNone      BodyType = "none"
	BodyJSON      BodyType = "json"
	BodyText      BodyType = "text"
	BodyForm      BodyType = "form"
	BodyMultipart BodyType = "multipart"
)

type Body struct {
	Type   BodyType `json:"type"`
	Text   string   `json:"text,omitempty"`
	Fields []Header `json:"fields,omitempty"` // form and multipart fields
}

// Auth describes how a request authenticates. Value is a {{variable}}, never
// a real credential.
type Auth struct {
	Type  string `json:"type"` // "bearer", "basic", "apikey"
	In    string `json:"in,omitempty"`
	Name  string `json:"name,omitempty"`
	Value string `json:"value,omitempty"`
}

// Count is the number of requests in the catalog.
func (c *Catalog) Count() int {
	n := 0
	c.Walk(func([]string, Request) { n++ })
	return n
}

// Walk calls fn for every request with the names of the folders it is in.
func (c *Catalog) Walk(fn func(folders []string, r Request)) {
	var walk func(path []string, f Folder)
	walk = func(path []string, f Folder) {
		path = append(path[:len(path):len(path)], f.Name)
		for _, r := range f.Requests {
			fn(path, r)
		}
		for _, sub := range f.Folders {
			walk(path, sub)
		}
	}
	for _, f := range c.Folders {
		walk(nil, f)
	}
}
