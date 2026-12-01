package source

import (
	"fmt"
	"strings"
)

// Config is what a command input or a stored source holds.
type Config struct {
	Kind string      `json:"kind"` // "file" | "folder" | "url"
	Path string      `json:"path,omitempty"`
	URL  string      `json:"url,omitempty"`
	Auth *AuthConfig `json:"auth,omitempty"`
}

// AuthConfig authenticates a URL source with one header.
type AuthConfig struct {
	Header string `json:"header"`           // "Authorization", "X-API-Key"
	Scheme string `json:"scheme,omitempty"` // "Bearer"; empty sends the token alone
	// Token is only ever in memory: storage keeps it encrypted apart from
	// the config, and results never carry it.
	Token string `json:"token,omitempty"`
}

func (c Config) Open() (Source, error) {
	switch c.Kind {
	case "file", "folder":
		return Local{Path: c.Path}, nil
	case "url":
		r := Remote{URL: c.URL}
		if c.Auth != nil {
			r.Header = c.Auth.Header
			r.Value = strings.TrimSpace(c.Auth.Scheme + " " + c.Auth.Token)
		}
		return r, nil
	default:
		return nil, fmt.Errorf("unknown source kind %q", c.Kind)
	}
}

// Location is where the source points, safe to show: a URL loses its query
// and user info.
func (c Config) Location() string {
	if c.Kind == "url" {
		return Redact(c.URL)
	}
	return c.Path
}

// Key identifies the place a source reads, so importing from it again finds
// the same saved source. Auth is not part of it.
func (c Config) Key() string {
	if c.Kind == "url" {
		return "url " + strings.TrimSpace(c.URL)
	}
	return "local " + strings.TrimSpace(c.Path)
}

// WithoutToken is the config as stored: everything but the token.
func (c Config) WithoutToken() Config {
	if c.Auth != nil {
		auth := *c.Auth
		auth.Token = ""
		c.Auth = &auth
	}
	return c
}
