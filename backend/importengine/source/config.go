package source

import (
	"errors"
	"fmt"
	"net/url"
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
		if strings.TrimSpace(c.Path) == "" {
			return nil, fmt.Errorf("a %s source needs a path", c.Kind)
		}
		return Local{Path: c.Path}, nil
	case "url":
		u, err := url.Parse(c.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return nil, errors.New("a URL source needs an http or https address")
		}
		r := Remote{URL: c.URL}
		if c.Auth != nil {
			if strings.TrimSpace(c.Auth.Header) == "" {
				return nil, errors.New("a URL source's auth needs a header name")
			}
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
