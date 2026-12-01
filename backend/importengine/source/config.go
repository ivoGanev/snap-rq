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

// AuthConfig names the secret; the value never appears in a config.
type AuthConfig struct {
	Header string `json:"header"`           // "Authorization", "X-API-Key"
	Scheme string `json:"scheme,omitempty"` // "Bearer"; empty sends the secret alone
	Secret string `json:"secret"`           // the vault item's name
}

// Open turns the config into a Source. secret resolves a secret's name to its
// value; it is only called for a URL with auth.
func (c Config) Open(secret func(name string) (string, error)) (Source, error) {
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
			if c.Auth.Header == "" || c.Auth.Secret == "" {
				return nil, errors.New("a URL source's auth needs a header and a secret")
			}
			if secret == nil {
				return nil, errors.New("secrets are not available")
			}
			v, err := secret(c.Auth.Secret)
			if err != nil {
				return nil, err
			}
			r.Header = c.Auth.Header
			r.Value = strings.TrimSpace(c.Auth.Scheme + " " + v)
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
