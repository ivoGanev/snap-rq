package openapisync

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

type urlSettings struct {
	URL string `json:"url"`
	// Header carries the secret; empty means no authentication.
	Header string `json:"header,omitempty"`
	// Scheme goes before the secret, such as "Bearer"; empty sends the secret alone.
	Scheme string `json:"scheme,omitempty"`
	// Secret is the name of the secret to send, never the value itself.
	Secret string `json:"secret,omitempty"`
}

type urlSource struct {
	cfg     urlSettings
	secrets Secrets
	client  *http.Client
}

func newURLSource(raw json.RawMessage, secrets Secrets) (Source, error) {
	var s urlSettings
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, err
	}
	u, err := url.Parse(s.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("a URL source needs an http or https address, not %q", s.URL)
	}
	if (s.Header == "") != (s.Secret == "") {
		return nil, fmt.Errorf("a URL source's header and secret go together")
	}
	return &urlSource{cfg: s, secrets: secrets, client: &http.Client{Timeout: 30 * time.Second}}, nil
}

func (s *urlSource) Fetch(ctx context.Context, prev Version) (Fetched, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.cfg.URL, nil)
	if err != nil {
		return Fetched{}, err
	}
	if s.cfg.Secret != "" {
		if s.secrets == nil {
			return Fetched{}, fmt.Errorf("secrets are not available")
		}
		token, err := s.secrets.Lookup(s.cfg.Secret)
		if err != nil {
			return Fetched{}, err
		}
		req.Header.Set(s.cfg.Header, strings.TrimSpace(s.cfg.Scheme+" "+token))
	}
	if prev.ETag != "" {
		req.Header.Set("If-None-Match", prev.ETag)
	}
	if prev.LastModified != "" {
		req.Header.Set("If-Modified-Since", prev.LastModified)
	}

	resp, err := s.client.Do(req)
	if err != nil {
		return Fetched{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified {
		return Fetched{Unchanged: true, Version: prev}, nil
	}
	if resp.StatusCode != http.StatusOK {
		return Fetched{}, fmt.Errorf("%s returned %s", redact(s.cfg.URL), resp.Status)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSpecBytes+1))
	if err != nil {
		return Fetched{}, err
	}
	if len(data) > maxSpecBytes {
		return Fetched{}, fmt.Errorf("the spec at %s is larger than %d MB", redact(s.cfg.URL), maxSpecBytes>>20)
	}
	v := Version{
		ETag:         resp.Header.Get("ETag"),
		LastModified: resp.Header.Get("Last-Modified"),
		ContentHash:  hashOf(data),
	}
	if v.ContentHash == prev.ContentHash {
		return Fetched{Unchanged: true, Version: v}, nil
	}
	name := path.Base(req.URL.Path)
	if name == "/" || name == "." {
		name = req.URL.Host
	}
	return Fetched{Docs: map[string][]byte{name: data}, Version: v}, nil
}

// redact drops the query string and user info from errors, since either can hold a token.
func redact(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "the spec URL"
	}
	u.RawQuery, u.User = "", nil
	return u.String()
}
