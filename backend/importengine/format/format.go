// Package format is the contract every import and export format meets.
package format

import (
	"errors"
	"fmt"
	"strings"

	"snap-rq/backend/importengine/catalog"
	"snap-rq/backend/importengine/source"
)

// Format turns documents of one kind into a catalog, and back where it can.
type Format interface {
	Name() string // "openapi", "postman"
	Detect(docs source.Documents) bool
	Read(docs source.Documents) (*catalog.Catalog, []Warning, error)
	// Write returns ErrUnsupported for a read-only format.
	Write(c *catalog.Catalog, version string) ([]byte, []Warning, error)
}

var ErrUnsupported = errors.New("this format can't be written")

// Warning is something read or written that the user should know about, but
// that didn't stop the work.
type Warning struct {
	Document string `json:"document,omitempty"`
	Message  string `json:"message"`
}

// Registry is ordered: the first format whose Detect matches reads.
type Registry []Format

func (r Registry) Read(docs source.Documents) (*catalog.Catalog, []Warning, error) {
	for _, f := range r {
		if f.Detect(docs) {
			return f.Read(docs)
		}
	}
	return nil, nil, fmt.Errorf("not a supported format (%s)", strings.Join(r.names(), ", "))
}

func (r Registry) Lookup(name string) (Format, bool) {
	for _, f := range r {
		if f.Name() == name {
			return f, true
		}
	}
	return nil, false
}

func (r Registry) names() []string {
	names := make([]string, len(r))
	for i, f := range r {
		names[i] = f.Name()
	}
	return names
}
