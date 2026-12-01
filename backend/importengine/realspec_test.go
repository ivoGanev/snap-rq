package importengine_test

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v4"

	"snap-rq/backend/importengine"
	"snap-rq/backend/importengine/catalog"
	"snap-rq/backend/importengine/source"
)

// Real, published specs, committed so tests never go online:
//
//	swagger-2.0-petstore.json       petstore.swagger.io/v2/swagger.json
//	swagger-2.0-docker-engine.yaml  github.com/moby/moby api/swagger.yaml
//	openapi-3.0-petstore.json/.yaml Swagger Petstore v3
//	openapi-3.0-stripe.json.gz      github.com/stripe/openapi spec3.json
//	openapi-3.1-github.json.gz      github.com/github/rest-api-description descriptions-next
//
// The two large ones are gzipped to keep the repository small.
var realSpecs = []string{
	"swagger-2.0-petstore.json",
	"swagger-2.0-docker-engine.yaml",
	"openapi-3.0-petstore.json",
	"openapi-3.0-petstore.yaml",
	"openapi-3.0-stripe.json.gz",
	"openapi-3.1-github.json.gz",
}

// realSpec returns a readable path to the spec, unzipping it when needed.
func realSpec(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join("testdata", "real", name)
	if !strings.HasSuffix(name, ".gz") {
		return path
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), strings.TrimSuffix(name, ".gz"))
	w, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if _, err := io.Copy(w, zr); err != nil {
		t.Fatal(err)
	}
	return out
}

var methods = map[string]bool{"get": true, "put": true, "post": true, "delete": true, "options": true, "head": true, "patch": true, "trace": true}

// operations lists the spec's operations as "METHOD /path", read straight
// from the document rather than through the engine.
func operations(t *testing.T, path string) map[string]bool {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]any `yaml:"paths"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for p, item := range doc.Paths {
		for m := range item {
			if methods[m] {
				if len(p) > 1 {
					p = strings.TrimRight(p, "/")
				}
				out[strings.ToUpper(m)+" "+p] = true
			}
		}
	}
	return out
}

var singleBrace = regexp.MustCompile(`(^|[^{])\{[^{}]+\}([^}]|$)`)

func TestRealSpecs(t *testing.T) {
	for _, name := range realSpecs {
		t.Run(name, func(t *testing.T) {
			path := realSpec(t, name)
			want := operations(t, path)

			start := time.Now()
			c, warnings, err := importengine.New().Read(context.Background(), source.Local{Path: path})
			if err != nil {
				t.Fatalf("reading: %v", err)
			}
			t.Logf("%d operations, %d warnings, read in %s", len(want), len(warnings), time.Since(start).Round(time.Millisecond))

			got := map[string]catalog.Request{}
			c.Walk(func(folders []string, r catalog.Request) {
				if _, dup := got[string(r.ID)]; dup {
					t.Errorf("%s imported twice", r.ID)
				}
				got[string(r.ID)] = r
				if len(folders) != 1 || folders[0] == "" {
					t.Errorf("%s is in folders %v, want one collection", r.ID, folders)
				}
				checkRequest(t, r)
			})
			for op := range want {
				if _, ok := got[op]; !ok {
					t.Errorf("operation %s was not imported", op)
				}
			}
			if len(got) != len(want) {
				t.Errorf("%d requests, want one per operation: %d", len(got), len(want))
			}

			checkExport(t, c, len(got))
		})
	}
}

func checkRequest(t *testing.T, r catalog.Request) {
	t.Helper()
	if r.Name == "" {
		t.Errorf("%s has no name", r.ID)
	}
	if !methods[strings.ToLower(r.Method)] {
		t.Errorf("%s has method %q", r.ID, r.Method)
	}
	path := strings.SplitN(string(r.ID), " ", 2)[1]
	if base, _, _ := strings.Cut(r.URL, "?"); !strings.HasSuffix(base, specParamsAsVariables(path)) {
		t.Errorf("%s: URL %q doesn't end with its path", r.ID, r.URL)
	}
	if singleBrace.MatchString(r.URL) {
		t.Errorf("%s: URL %q still has a {param} that isn't a {{variable}}", r.ID, r.URL)
	}
	if r.Body.Type == catalog.BodyJSON && !json.Valid([]byte(r.Body.Text)) {
		t.Errorf("%s: JSON body isn't JSON: %.200s", r.ID, r.Body.Text)
	}
}

func specParamsAsVariables(path string) string {
	return regexp.MustCompile(`\{([^{}]+)\}`).ReplaceAllString(path, "{{$1}}")
}

// checkExport writes the catalog as OpenAPI 3.0 and 3.1 and reads it back:
// every request survives unless export says why it left one out.
func checkExport(t *testing.T, c *catalog.Catalog, requests int) {
	t.Helper()
	for _, version := range []string{"3.0", "3.1"} {
		data, warnings, err := importengine.New().Write(c, "openapi", version)
		if err != nil {
			t.Fatalf("export %s: %v", version, err)
		}
		out := filepath.Join(t.TempDir(), "export.json")
		if err := os.WriteFile(out, data, 0o644); err != nil {
			t.Fatal(err)
		}
		back, _, err := importengine.New().Read(context.Background(), source.Local{Path: out})
		if err != nil {
			t.Fatalf("reading the %s export back: %v", version, err)
		}
		if got := back.Count(); got+len(warnings) != requests {
			t.Errorf("export %s: %d requests back + %d left out, want %d", version, got, len(warnings), requests)
		}
	}
}
