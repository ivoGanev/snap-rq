package importengine_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"snap-rq/backend/importengine"
	"snap-rq/backend/importengine/catalog"
	"snap-rq/backend/importengine/source"
)

type found struct {
	folder string
	req    catalog.Request
}

func read(t *testing.T, src source.Source) (*catalog.Catalog, map[catalog.ItemID]found) {
	t.Helper()
	c, _, err := importengine.New().Read(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	return c, index(c)
}

func index(c *catalog.Catalog) map[catalog.ItemID]found {
	out := map[catalog.ItemID]found{}
	c.Walk(func(folders []string, r catalog.Request) {
		out[r.ID] = found{strings.Join(folders, "/"), r}
	})
	return out
}

func mustFind(t *testing.T, all map[catalog.ItemID]found, id catalog.ItemID) found {
	t.Helper()
	f, ok := all[id]
	if !ok {
		t.Fatalf("no request %q; have %v", id, keys(all))
	}
	return f
}

func keys(all map[catalog.ItemID]found) []string {
	var out []string
	for id := range all {
		out = append(out, string(id))
	}
	sort.Strings(out)
	return out
}

func TestOpenAPI30BecomesRequests(t *testing.T) {
	_, all := read(t, source.Local{Path: "testdata/petstore-3.0.yaml"})
	if len(all) != 5 {
		t.Fatalf("requests = %v, want 5", keys(all))
	}

	list := mustFind(t, all, "GET /pets")
	if list.folder != "pets" || list.req.Name != "List pets" ||
		list.req.URL != "https://api.example.com/v1/pets?limit={{limit}}" ||
		!reflect.DeepEqual(list.req.Headers, []catalog.Header{{Name: "X-Tenant", Value: "{{X-Tenant}}"}}) {
		t.Errorf("GET /pets = %+v in %q", list.req, list.folder)
	}

	add := mustFind(t, all, "POST /pets")
	if add.req.Body.Type != catalog.BodyJSON || add.req.Body.Text != "{\n  \"name\": \"Rex\"\n}" {
		t.Errorf("POST /pets body = %+v", add.req.Body)
	}

	get := mustFind(t, all, "GET /pets/{id}")
	if get.req.Name != "getPet" || get.req.URL != "https://api.example.com/v1/pets/{{id}}" {
		t.Errorf("GET /pets/{id} = %+v; a missing summary falls back to the operationId", get.req)
	}

	upload := mustFind(t, all, "POST /upload")
	if upload.folder != "files" || upload.req.Body.Type != catalog.BodyMultipart ||
		!reflect.DeepEqual(upload.req.Body.Fields, []catalog.Header{{Name: "file"}, {Name: "note"}}) {
		t.Errorf("POST /upload = %+v in %q", upload.req, upload.folder)
	}

	if health := mustFind(t, all, "GET /health"); health.folder != "Pets API" {
		t.Errorf("an untagged operation is in %q, want the spec's title", health.folder)
	}
}

func TestOpenAPI31FillsServerVariables(t *testing.T) {
	_, all := read(t, source.Local{Path: "testdata/petstore-3.1.json"})
	put := mustFind(t, all, "PUT /pets/{id}")
	if put.req.URL != "https://api.example.com/pets/{{id}}" || put.req.Body.Text != "{\n  \"name\": \"Max\"\n}" {
		t.Errorf("PUT /pets/{id} = %+v", put.req)
	}
}

func TestSwagger20BecomesRequests(t *testing.T) {
	_, all := read(t, source.Local{Path: "testdata/swagger-2.0.yaml"})
	add := mustFind(t, all, "POST /pets")
	if add.req.URL != "http://legacy.example.com/v2/pets" || add.req.Body.Type != catalog.BodyJSON ||
		add.req.Body.Text != "{\n  \"name\": \"Rex\"\n}" {
		t.Errorf("POST /pets = %+v; host, basePath and scheme make the server, in: body the body", add.req)
	}
	photo := mustFind(t, all, "POST /pets/{id}/photo")
	if photo.req.URL != "http://legacy.example.com/v2/pets/{{id}}/photo" || photo.req.Body.Type != catalog.BodyMultipart ||
		!reflect.DeepEqual(photo.req.Body.Fields, []catalog.Header{{Name: "photo"}}) {
		t.Errorf("POST /pets/{id}/photo = %+v; formData parameters make the form", photo.req)
	}
}

func TestAFolderMergesItsSpecsAndSkipsTheRest(t *testing.T) {
	c, warnings, err := importengine.New().Read(context.Background(), source.Local{Path: "testdata/folder"})
	if err != nil {
		t.Fatal(err)
	}
	all := index(c)
	a, b := mustFind(t, all, "GET /a"), mustFind(t, all, "GET /b")
	if a.folder != "shared" || b.folder != "shared" || a.req.URL != "https://a.example.com/a" || b.req.URL != "https://b.example.com/b" {
		t.Errorf("merged = %+v, %+v; each spec keeps its own server", a, b)
	}
	if len(warnings) != 1 || warnings[0].Document != "notes.json" {
		t.Errorf("warnings = %+v, want one for notes.json", warnings)
	}
}

func TestASingleFileThatIsNotASpecFails(t *testing.T) {
	if _, _, err := importengine.New().Read(context.Background(), source.Local{Path: "testdata/folder/notes.json"}); err == nil {
		t.Fatal("a file that isn't a spec was read")
	}
}

// What export writes, read back, gives the same requests.
func TestExportReadsBackTheSame(t *testing.T) {
	original, _ := read(t, source.Local{Path: "testdata/petstore-3.0.yaml"})
	for _, version := range []string{"3.0", "3.1"} {
		data, warnings, err := importengine.New().Write(original, "openapi", version)
		if err != nil || len(warnings) != 0 {
			t.Fatalf("%s: err %v, warnings %+v", version, err, warnings)
		}
		path := filepath.Join(t.TempDir(), "out.json")
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
		back, _ := read(t, source.Local{Path: path})
		if got, want := sameShape(back), sameShape(original); !reflect.DeepEqual(got, want) {
			t.Errorf("%s round trip:\n got %v\nwant %v", version, got, want)
		}
	}
}

// sameShape is what a round trip keeps; item IDs are not kept, as an export
// puts the server's path in each operation's path.
func sameShape(c *catalog.Catalog) []string {
	var out []string
	c.Walk(func(folders []string, r catalog.Request) {
		out = append(out, strings.Join([]string{strings.Join(folders, "/"), r.Method, r.URL, r.Name,
			catalogHeaders(r.Headers), string(r.Body.Type), r.Body.Text, catalogHeaders(r.Body.Fields)}, " | "))
	})
	sort.Strings(out)
	return out
}

func catalogHeaders(hs []catalog.Header) string {
	var parts []string
	for _, h := range hs {
		parts = append(parts, h.Name+"="+h.Value)
	}
	return strings.Join(parts, ",")
}

func TestExportLeavesOutARepeatedMethodAndPath(t *testing.T) {
	c := &catalog.Catalog{Title: "Dupes", Folders: []catalog.Folder{{Name: "a", Requests: []catalog.Request{
		{ID: "1", Name: "one", Method: "GET", URL: "https://api.example.com/x"},
		{ID: "2", Name: "two", Method: "GET", URL: "https://api.example.com/x"},
	}}}}
	_, warnings, err := importengine.New().Write(c, "openapi", "3.0")
	if err != nil || len(warnings) != 1 {
		t.Fatalf("err %v, warnings %+v; want one warning", err, warnings)
	}
}

func TestARemoteSourceSendsItsHeader(t *testing.T) {
	spec, err := os.ReadFile("testdata/petstore-3.0.yaml")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer s3cret" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		w.Write(spec)
	}))
	defer srv.Close()

	cfg := source.Config{Kind: "url", URL: srv.URL + "/openapi.yaml",
		Auth: &source.AuthConfig{Header: "Authorization", Scheme: "Bearer", Token: "s3cret"}}
	src, err := cfg.Open()
	if err != nil {
		t.Fatal(err)
	}
	if _, all := read(t, src); len(all) != 5 {
		t.Errorf("read %d requests through the header, want 5", len(all))
	}

	cfg.Auth = nil
	src, _ = cfg.Open()
	if _, _, err := importengine.New().Read(context.Background(), src); err == nil || !strings.Contains(err.Error(), "401") {
		t.Errorf("without the header: %v, want the 401", err)
	}
}

func TestARemoteErrorLeavesOutTheQuery(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	src, _ := source.Config{Kind: "url", URL: srv.URL + "/spec.yaml?token=s3cret"}.Open()
	_, _, err := importengine.New().Read(context.Background(), src)
	if err == nil || strings.Contains(err.Error(), "s3cret") || !strings.Contains(err.Error(), "404") {
		t.Errorf("error = %v; want the 404 without the query", err)
	}
}
