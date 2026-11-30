// Package openapisync reads OpenAPI specs from where they live and tells
// whether the requests they describe have changed. See docs/plans/openapi-sync.md.
package openapisync

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// Source reads spec documents, keyed by file name.
type Source interface {
	Read(ctx context.Context) (map[string][]byte, error)
}

// Local is a spec file, or the spec files at the top level of a folder.
type Local struct{ Path string }

func (l Local) Read(context.Context) (map[string][]byte, error) {
	info, err := os.Stat(l.Path)
	if err != nil {
		return nil, err
	}
	paths := []string{l.Path}
	if info.IsDir() {
		entries, err := os.ReadDir(l.Path)
		if err != nil {
			return nil, err
		}
		paths = nil
		for _, e := range entries {
			switch strings.ToLower(filepath.Ext(e.Name())) {
			case ".yaml", ".yml", ".json":
				if !e.IsDir() {
					paths = append(paths, filepath.Join(l.Path, e.Name()))
				}
			}
		}
	}
	docs := make(map[string][]byte, len(paths))
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		docs[filepath.Base(p)] = data
	}
	return docs, nil
}

// A response larger than this is refused rather than read into memory.
const maxSpecBytes = 20 << 20

var client = &http.Client{Timeout: 30 * time.Second}

// Remote is a spec at a URL. Header and Value authenticate a private one,
// such as "Authorization" and "Bearer …"; the caller resolves Value from the vault.
type Remote struct {
	URL    string
	Header string
	Value  string
}

func (r Remote) Read(ctx context.Context) (map[string][]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.URL, nil)
	if err != nil {
		return nil, err
	}
	if r.Header != "" {
		req.Header.Set(r.Header, r.Value)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s returned %s", redact(r.URL), resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSpecBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxSpecBytes {
		return nil, fmt.Errorf("the spec at %s is larger than %d MB", redact(r.URL), maxSpecBytes>>20)
	}
	return map[string][]byte{path.Base(req.URL.Path): data}, nil
}

// redact drops the query and user info from messages, since either can hold a token.
func redact(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "the spec URL"
	}
	u.RawQuery, u.User = "", nil
	return u.String()
}
