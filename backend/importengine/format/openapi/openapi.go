// Package openapi is the OpenAPI format. It reads Swagger 2.0 and OpenAPI 3.0
// and 3.1, and writes OpenAPI 3.0 and 3.1.
//
// Reading looks only at the top-level "swagger" or "openapi" field to pick the
// reader (v2 or v3), reads each file into one API model, merges several files
// (a folder), and turns the operations into requests (catalog.go). Writing
// goes the other way and always produces OpenAPI 3.
package openapi

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"go.yaml.in/yaml/v4"

	"snap-rq/backend/importengine/catalog"
	"snap-rq/backend/importengine/format"
	"snap-rq/backend/importengine/format/openapi/api"
	"snap-rq/backend/importengine/format/openapi/v2"
	"snap-rq/backend/importengine/format/openapi/v3"
	"snap-rq/backend/importengine/source"
)

type Format struct{}

func (Format) Name() string { return "openapi" }

// Detect is true when any document declares a swagger or openapi version.
func (Format) Detect(docs source.Documents) bool {
	for _, data := range docs {
		if v := sniff(data); v.Swagger != "" || v.OpenAPI != "" {
			return true
		}
	}
	return false
}

func (Format) Read(docs source.Documents) (*catalog.Catalog, []format.Warning, error) {
	a, warnings, err := Decode(docs)
	if err != nil {
		return nil, warnings, err
	}
	return toCatalog(a), warnings, nil
}

func (Format) Write(c *catalog.Catalog, version string) ([]byte, []format.Warning, error) {
	a, warnings := fromCatalog(c)
	data, err := v3.Encode(a, version)
	return data, warnings, err
}

// Decode reads every OpenAPI or Swagger document into one model. With
// several documents, ones that aren't specs, or don't parse, are skipped
// with a warning; a single document that fails is an error.
func Decode(docs source.Documents) (*api.API, []format.Warning, error) {
	names := make([]string, 0, len(docs))
	for name := range docs {
		names = append(names, name)
	}
	sort.Strings(names)

	merged := &api.API{}
	var warnings []format.Warning
	for _, name := range names {
		a, err := decodeOne(docs[name])
		if err != nil {
			if len(docs) == 1 {
				return nil, nil, err
			}
			warnings = append(warnings, format.Warning{Document: name, Message: "skipped: " + err.Error()})
			continue
		}
		merged.Merge(a)
	}
	if len(merged.Operations) == 0 {
		return nil, warnings, errors.New("no operations found, nothing to import")
	}
	merged.Sort()
	return merged, warnings, nil
}

func decodeOne(data []byte) (*api.API, error) {
	v := sniff(data)
	switch {
	case strings.HasPrefix(v.Swagger, "2."):
		a, err := v2.Decode(data)
		if err != nil {
			return nil, fmt.Errorf("reading Swagger %s: %w", v.Swagger, err)
		}
		return a, nil
	case strings.HasPrefix(v.OpenAPI, "3."):
		a, err := v3.Decode(data)
		if err != nil {
			return nil, fmt.Errorf("reading OpenAPI %s: %w", v.OpenAPI, err)
		}
		return a, nil
	case v.Swagger != "" || v.OpenAPI != "":
		return nil, fmt.Errorf("version %s%s is not supported", v.Swagger, v.OpenAPI)
	default:
		return nil, errors.New("not an OpenAPI or Swagger document")
	}
}

type versions struct {
	Swagger string `yaml:"swagger"`
	OpenAPI string `yaml:"openapi"`
}

// sniff reads only the top-level version fields. YAML is a superset of JSON,
// so one decoder covers both.
func sniff(data []byte) versions {
	var v versions
	if err := yaml.Unmarshal(data, &v); err != nil {
		return versions{}
	}
	return v
}
