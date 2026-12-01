// Package importengine imports and exports request collections in other
// formats. It is self-contained: nothing here imports the app. See
// docs/plans/import-engine.md.
package importengine

import (
	"context"
	"fmt"

	"snap-rq/backend/importengine/catalog"
	"snap-rq/backend/importengine/diff"
	"snap-rq/backend/importengine/format"
	"snap-rq/backend/importengine/format/openapi"
	"snap-rq/backend/importengine/source"
)

type Engine struct {
	Formats format.Registry
}

func New() *Engine {
	return &Engine{Formats: format.Registry{openapi.Format{}}}
}

// Read reads a source and turns it into a catalog with the first format that
// recognises it.
func (e *Engine) Read(ctx context.Context, src source.Source) (*catalog.Catalog, []format.Warning, error) {
	docs, err := src.Read(ctx)
	if err != nil {
		return nil, nil, err
	}
	return e.Formats.Read(docs)
}

// Write turns a catalog into a document of the named format and version.
func (e *Engine) Write(c *catalog.Catalog, formatName, version string) ([]byte, []format.Warning, error) {
	f, ok := e.Formats.Lookup(formatName)
	if !ok {
		return nil, nil, fmt.Errorf("unknown format %q", formatName)
	}
	return f.Write(c, version)
}

// Diff compares two versions of anything that can describe itself as a tree.
func (e *Engine) Diff(before, after diff.Diffable) []diff.Change {
	return diff.Two(before.DiffTree(), after.DiffTree())
}
