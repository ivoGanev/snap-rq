// Package openapisync fetches OpenAPI specs from where they live and tells
// whether the requests they describe have changed. See docs/plans/openapi-sync.md.
package openapisync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

// A spec larger than this is refused rather than read into memory.
const maxSpecBytes = 20 << 20

// Source is where specs come from. It knows nothing about collections or diffs.
type Source interface {
	// Fetch returns the documents, or Unchanged when prev still matches.
	Fetch(ctx context.Context, prev Version) (Fetched, error)
}

// Version is what a source remembers to answer "changed since?" cheaply.
type Version struct {
	ETag         string `json:"etag,omitempty"`
	LastModified string `json:"last_modified,omitempty"`
	// Stamp is a source's own cheap fingerprint, such as file times and sizes.
	Stamp       string `json:"stamp,omitempty"`
	ContentHash string `json:"content_hash,omitempty"`
}

type Fetched struct {
	Unchanged bool
	// Docs holds each document's bytes by file name; a folder returns several.
	Docs    map[string][]byte
	Version Version
}

// Secrets resolves a secret's name to its value, so configs never hold tokens.
type Secrets interface {
	Lookup(name string) (string, error)
}

// Config is stored per source; Kind picks the implementation.
type Config struct {
	Kind     string          `json:"kind"`
	Settings json.RawMessage `json:"settings"`
}

var kinds = map[string]func(json.RawMessage, Secrets) (Source, error){
	"file":   newFileSource,
	"folder": newFolderSource,
	"url":    newURLSource,
}

func Open(c Config, secrets Secrets) (Source, error) {
	open, ok := kinds[c.Kind]
	if !ok {
		return nil, fmt.Errorf("unknown source kind %q", c.Kind)
	}
	return open(c.Settings, secrets)
}

func hashOf(parts ...[]byte) string {
	h := sha256.New()
	for _, p := range parts {
		fmt.Fprintf(h, "%d:", len(p))
		h.Write(p)
	}
	return hex.EncodeToString(h.Sum(nil))
}
