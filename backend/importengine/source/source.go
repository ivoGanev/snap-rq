// Package source reads documents from where they live: a file, a folder or a
// URL. It knows nothing about formats, hashes or the database.
package source

import (
	"context"
	"errors"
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

// Documents are files by name: one for a file or URL, several for a folder.
type Documents map[string][]byte

type Source interface {
	Read(ctx context.Context) (Documents, error)
}

// A document larger than this is refused rather than read into memory.
const MaxBytes = 20 << 20

// Local is a file, or the .yaml, .yml and .json files at the top level of a
// folder; subfolders are not read.
type Local struct{ Path string }

func (l Local) Read(context.Context) (Documents, error) {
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
			if e.IsDir() {
				continue
			}
			switch strings.ToLower(filepath.Ext(e.Name())) {
			case ".yaml", ".yml", ".json":
				paths = append(paths, filepath.Join(l.Path, e.Name()))
			}
		}
		if len(paths) == 0 {
			return nil, fmt.Errorf("no .yaml, .yml or .json files in %s", l.Path)
		}
	}
	docs := make(Documents, len(paths))
	for _, p := range paths {
		data, err := readFile(p)
		if err != nil {
			return nil, err
		}
		docs[filepath.Base(p)] = data
	}
	return docs, nil
}

func readFile(p string) ([]byte, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxBytes {
		return nil, fmt.Errorf("%s is larger than %d MB", filepath.Base(p), MaxBytes>>20)
	}
	return data, nil
}

var defaultClient = &http.Client{Timeout: 30 * time.Second}

// Remote is a document at a URL. Header and Value authenticate a private one,
// such as "Authorization" and "Bearer …"; the caller resolves Value from the vault.
type Remote struct {
	URL    string
	Header string
	Value  string
	Client *http.Client
}

func (r Remote) Read(ctx context.Context) (Documents, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.URL, nil)
	if err != nil {
		return nil, errors.New("the URL is not valid")
	}
	if r.Header != "" {
		req.Header.Set(r.Header, r.Value)
	}
	client := r.Client
	if client == nil {
		client = defaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", Redact(r.URL), unwrapURLError(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s returned %s", Redact(r.URL), resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", Redact(r.URL), err)
	}
	if len(data) > MaxBytes {
		return nil, fmt.Errorf("the document at %s is larger than %d MB", Redact(r.URL), MaxBytes>>20)
	}
	name := path.Base(req.URL.Path)
	if name == "/" || name == "." || name == "" {
		name = req.URL.Host
	}
	return Documents{name: data}, nil
}

// Redact drops the query and user info, since either can hold a token.
func Redact(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "the URL"
	}
	u.RawQuery, u.User, u.Fragment = "", nil, ""
	return u.String()
}

// unwrapURLError drops *url.Error's wrapping, which repeats the full URL.
func unwrapURLError(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}
