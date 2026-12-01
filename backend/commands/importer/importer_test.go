package importer_test

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"snap-rq/backend/commands"
	"snap-rq/backend/commands/catalog"
	"snap-rq/backend/commands/importer"
	"snap-rq/backend/database"
	"snap-rq/backend/importengine"
	"snap-rq/backend/importengine/source"
	"snap-rq/backend/secrets"
)

const spec = `openapi: 3.0.3
info: {title: Pets API, version: "1"}
servers: [{url: https://api.example.com}]
paths:
  /pets:
    get:
      tags: [pets]
      summary: List pets
    post:
      tags: [pets]
      summary: Add a pet
      requestBody:
        content:
          application/json:
            example: {name: Rex}
  /pets/{id}:
    get:
      tags: [pets]
      summary: Get a pet
    delete:
      tags: [pets]
      summary: Delete a pet
`

// harness imports the way the window does: the real database, the runner
// and the commands, against spec files in a temp folder.
type harness struct {
	t         *testing.T
	db        *sql.DB
	runner    *commands.Runner
	projectID int64
	specPath  string
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	secrets.SetDefault(secrets.NewVault(secrets.MemoryKeyStore()))
	db, err := database.OpenPath(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	runner := commands.NewRunner(db)
	if err := runner.Register(catalog.All...); err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, db: db, runner: runner, specPath: filepath.Join(t.TempDir(), "openapi.yaml")}
	if err := db.QueryRow(`SELECT project_id FROM collections ORDER BY id LIMIT 1`).Scan(&h.projectID); err != nil {
		t.Fatal(err)
	}
	h.writeSpec(spec)
	return h
}

func (h *harness) writeSpec(text string) {
	h.t.Helper()
	if err := os.WriteFile(h.specPath, []byte(text), 0o644); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) run(name string, in, out any) {
	h.t.Helper()
	raw, err := json.Marshal(in)
	if err != nil {
		h.t.Fatal(err)
	}
	res, err := h.runner.Run(name, raw)
	if err != nil {
		h.t.Fatalf("%s: %v", name, err)
	}
	if out != nil {
		data, _ := json.Marshal(res)
		if err := json.Unmarshal(data, out); err != nil {
			h.t.Fatal(err)
		}
	}
}

func (h *harness) file() *source.Config {
	return &source.Config{Kind: "file", Path: h.specPath}
}

func (h *harness) preview() importer.PreviewResult {
	h.t.Helper()
	var p importer.PreviewResult
	h.run("import.preview", map[string]any{"project_id": h.projectID, "source": h.file()}, &p)
	return p
}

// apply imports the preview with the given ticks; nil leaves them out.
func (h *harness) apply(p importer.PreviewResult, picks []string) importer.ApplyResult {
	h.t.Helper()
	in := map[string]any{"project_id": h.projectID, "catalog": p.Catalog, "format": p.Format, "source": h.file()}
	if picks != nil {
		list := []map[string]string{}
		for _, id := range picks {
			list = append(list, map[string]string{"item_id": id})
		}
		in["picks"] = list
	}
	var res importer.ApplyResult
	h.run("import.apply", in, &res)
	return res
}

// statuses is the review's status per item ID.
func statuses(p importer.PreviewResult) map[string]string {
	out := map[string]string{}
	for _, c := range p.Review.Collections {
		for _, item := range c.Items {
			out[item.ItemID] = string(item.Status)
		}
	}
	return out
}

func (h *harness) column(itemID, column string) string {
	h.t.Helper()
	var v sql.NullString
	if err := h.db.QueryRow(`SELECT `+column+` FROM http_requests WHERE import_item_id = ?`, itemID).Scan(&v); err != nil {
		h.t.Fatalf("%s of %s: %v", column, itemID, err)
	}
	return v.String
}

func (h *harness) exec(query string, args ...any) {
	h.t.Helper()
	if _, err := h.db.Exec(query, args...); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) count(query string, args ...any) int {
	h.t.Helper()
	var n int
	if err := h.db.QueryRow(query, args...).Scan(&n); err != nil {
		h.t.Fatal(err)
	}
	return n
}

func TestImportingTwiceMatchesTheSameRequests(t *testing.T) {
	h := newHarness(t)
	first := h.preview()
	for id, s := range statuses(first) {
		if s != "added" {
			t.Errorf("first preview: %s is %s, want added", id, s)
		}
	}
	res := h.apply(first, nil)
	if res.RequestsCreated != 4 || res.CollectionsCreated != 1 || res.SourceID == 0 {
		t.Fatalf("first import = %+v", res)
	}
	if got := h.column("GET /pets/{id}", "url"); got != "https://api.example.com/pets/{{id}}" {
		t.Errorf("url = %q", got)
	}

	for id, s := range statuses(h.preview()) {
		if s != "unchanged" {
			t.Errorf("second preview: %s is %s, want unchanged", id, s)
		}
	}
	h.apply(h.preview(), nil)
	if n := h.count(`SELECT COUNT(*) FROM http_requests WHERE import_source_id = ?`, res.SourceID); n != 4 {
		t.Errorf("%d linked requests after importing twice, want 4", n)
	}
}

func TestASpecChangeIsOfferedAndTheUsersEditsStay(t *testing.T) {
	h := newHarness(t)
	h.apply(h.preview(), nil)
	h.exec(`UPDATE http_requests SET request_headers = 'X-Tenant: acme' WHERE import_item_id = 'POST /pets'`)
	h.writeSpec(strings.Replace(spec, "{name: Rex}", "{name: Max}", 1))

	p := h.preview()
	if s := statuses(p)["POST /pets"]; s != "changed" {
		t.Fatalf("POST /pets is %s, want changed", s)
	}
	res := h.apply(p, []string{"POST /pets"})
	if res.RequestsUpdated != 1 {
		t.Fatalf("apply = %+v", res)
	}
	if got := h.column("POST /pets", "body"); !strings.Contains(got, "Max") {
		t.Errorf("body = %q, want the spec's new example", got)
	}
	if got := h.column("POST /pets", "request_headers"); got != "X-Tenant: acme" {
		t.Errorf("headers = %q, want the user's edit kept", got)
	}
}

func TestAConflictIsUntickedAndDismissedOrTaken(t *testing.T) {
	h := newHarness(t)
	h.apply(h.preview(), nil)
	h.exec(`UPDATE http_requests SET body = '{"name": "Mine"}' WHERE import_item_id = 'POST /pets'`)
	h.writeSpec(strings.Replace(spec, "{name: Rex}", "{name: Max}", 1))

	p := h.preview()
	if s := statuses(p)["POST /pets"]; s != "conflict" {
		t.Fatalf("POST /pets is %s, want conflict", s)
	}
	h.apply(p, []string{})
	if got := h.column("POST /pets", "body"); got != `{"name": "Mine"}` {
		t.Errorf("an unticked conflict changed the body to %q", got)
	}
	if s := statuses(h.preview())["POST /pets"]; s != "unchanged" {
		t.Errorf("after dismissing, POST /pets is %s, want unchanged until the spec changes it again", s)
	}

	h.writeSpec(strings.Replace(spec, "{name: Rex}", "{name: Bo}", 1))
	p = h.preview()
	if s := statuses(p)["POST /pets"]; s != "conflict" {
		t.Fatalf("after the spec changed again, POST /pets is %s, want conflict", s)
	}
	h.apply(p, []string{"POST /pets"})
	if got := h.column("POST /pets", "body"); !strings.Contains(got, "Bo") {
		t.Errorf("a ticked conflict left the body at %q, want the spec's", got)
	}
}

func TestAMovedRequestStillMatches(t *testing.T) {
	h := newHarness(t)
	h.apply(h.preview(), nil)
	h.exec(`INSERT INTO collections (project_id, name) VALUES (?, 'mine')`, h.projectID)
	h.exec(`UPDATE http_requests SET collection_id = (SELECT id FROM collections WHERE name = 'mine') WHERE import_item_id = 'GET /pets'`)

	if s := statuses(h.preview())["GET /pets"]; s != "unchanged" {
		t.Errorf("a moved request is %s, want unchanged", s)
	}
}

func TestARequestGoneFromTheSpecIsShownAndKept(t *testing.T) {
	h := newHarness(t)
	h.apply(h.preview(), nil)
	h.writeSpec(strings.Replace(spec, "    delete:\n      tags: [pets]\n      summary: Delete a pet\n", "", 1))

	p := h.preview()
	if s := statuses(p)["DELETE /pets/{id}"]; s != "removed" {
		t.Fatalf("DELETE /pets/{id} is %s, want removed", s)
	}
	h.apply(p, []string{"DELETE /pets/{id}"})
	if n := h.count(`SELECT COUNT(*) FROM http_requests WHERE import_item_id = 'DELETE /pets/{id}'`); n != 1 {
		t.Error("a request gone from the spec was deleted")
	}
}

func TestADeletedRequestComesBackOnlyWhenTheSpecChangesIt(t *testing.T) {
	h := newHarness(t)
	h.apply(h.preview(), nil)
	h.exec(`DELETE FROM http_requests WHERE import_item_id = 'GET /pets/{id}'`)

	if s, shown := statuses(h.preview())["GET /pets/{id}"]; shown {
		t.Errorf("a deleted request is offered as %s while the spec hasn't changed it", s)
	}
	h.writeSpec(strings.Replace(spec, "summary: Get a pet", "summary: Fetch a pet", 1))
	if s := statuses(h.preview())["GET /pets/{id}"]; s != "added" {
		t.Errorf("after the spec changed it, the deleted request is %q, want added", s)
	}
}

func TestApplyWithoutTicksOnlyAdds(t *testing.T) {
	h := newHarness(t)
	h.apply(h.preview(), nil)
	h.writeSpec(strings.Replace(spec, "{name: Rex}", "{name: Max}", 1) + `  /owners:
    get:
      tags: [pets]
      summary: List owners
`)
	res := h.apply(h.preview(), nil)
	if res.RequestsCreated != 1 || res.RequestsUpdated != 0 {
		t.Errorf("apply without ticks = %+v, want one added and nothing updated", res)
	}
	if got := h.column("POST /pets", "body"); strings.Contains(got, "Max") {
		t.Error("apply without ticks changed an existing request")
	}
}

func TestAURLSourceSendsItsTokenAndNeverShowsIt(t *testing.T) {
	h := newHarness(t)
	var headers []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headers = append(headers, r.Header.Get("Authorization"))
		if r.Header.Get("Authorization") != "Bearer s3cret" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		w.Write([]byte(spec))
	}))
	defer srv.Close()

	cfg := &source.Config{Kind: "url", URL: srv.URL + "/openapi.yaml",
		Auth: &source.AuthConfig{Header: "Authorization", Scheme: "Bearer", Token: "s3cret"}}
	var p importer.PreviewResult
	h.run("import.preview", map[string]any{"project_id": h.projectID, "source": cfg}, &p)
	var res importer.ApplyResult
	h.run("import.apply", map[string]any{"project_id": h.projectID, "catalog": p.Catalog, "format": p.Format,
		"source": cfg, "auto_sync": true}, &res)

	var sources []importer.SourceInfo
	h.run("import.source.list", map[string]any{"project_id": h.projectID}, &sources)
	listed, _ := json.Marshal(sources)
	if len(sources) != 1 || !sources[0].HasAuth || !sources[0].AutoSync || strings.Contains(string(listed), "s3cret") {
		t.Errorf("sources = %s; want one with auth and sync, without the token", listed)
	}
	var config, token string
	if err := h.db.QueryRow(`SELECT config, auth_token FROM import_sources`).Scan(&config, &token); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(config, "s3cret") || strings.Contains(token, "s3cret") || token == "" {
		t.Errorf("stored config %q, token %q; want the token encrypted, apart from the config", config, token)
	}

	// A saved source reads with its stored token.
	h.run("import.preview", map[string]any{"project_id": h.projectID, "source_id": res.SourceID}, &p)
	if headers[len(headers)-1] != "Bearer s3cret" {
		t.Errorf("a saved source sent %q", headers[len(headers)-1])
	}
}

func TestUnlinkingKeepsTheRequestsAndForgetsTheLinks(t *testing.T) {
	h := newHarness(t)
	res := h.apply(h.preview(), nil)
	h.run("import.source.remove", map[string]any{"source_id": res.SourceID}, nil)

	if n := h.count(`SELECT COUNT(*) FROM http_requests WHERE name IN ('List pets', 'Add a pet', 'Get a pet', 'Delete a pet')`); n != 4 {
		t.Errorf("%d requests left after unlinking, want 4", n)
	}
	if n := h.count(`SELECT COUNT(*) FROM http_requests WHERE import_source_id IS NOT NULL OR import_item_id IS NOT NULL`); n != 0 {
		t.Errorf("%d requests still linked", n)
	}
	for id, s := range statuses(h.preview()) {
		if s != "added" {
			t.Errorf("after unlinking, %s is %s, want added", id, s)
		}
	}
}

func TestTurningSyncOnAndOff(t *testing.T) {
	h := newHarness(t)
	res := h.apply(h.preview(), nil)
	for _, on := range []bool{true, false} {
		h.run("import.source.update", map[string]any{"source_id": res.SourceID, "auto_sync": on}, nil)
		var sources []importer.SourceInfo
		h.run("import.source.list", map[string]any{"project_id": h.projectID}, &sources)
		if sources[0].AutoSync != on {
			t.Errorf("auto_sync = %v, want %v", sources[0].AutoSync, on)
		}
	}
}

func TestExportWritesTheProjectAsASpec(t *testing.T) {
	h := newHarness(t)
	h.apply(h.preview(), nil)
	h.exec(`INSERT INTO request_groups (collection_id, name) SELECT collection_id, 'Admin' FROM http_requests WHERE import_item_id = 'DELETE /pets/{id}'`)
	h.exec(`UPDATE http_requests SET group_id = (SELECT id FROM request_groups WHERE name = 'Admin') WHERE import_item_id = 'DELETE /pets/{id}'`)

	out := filepath.Join(t.TempDir(), "export.json")
	var res importer.ExportResult
	h.run("import.export", map[string]any{"project_id": h.projectID, "format": "openapi", "version": "3.1", "file_path": out}, &res)

	back, _, err := importengine.New().Read(t.Context(), source.Local{Path: out})
	if err != nil {
		t.Fatal(err)
	}
	folders := map[string]int{}
	for _, f := range back.Folders {
		folders[f.Name] = len(f.Requests)
	}
	if folders["pets"] != 3 || folders["pets / Admin"] != 1 {
		t.Errorf("exported folders = %v; want the collection as a tag, the group as Collection / Group", folders)
	}
}
