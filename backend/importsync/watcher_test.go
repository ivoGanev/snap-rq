package importsync_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"snap-rq/backend/commands"
	"snap-rq/backend/commands/catalog"
	"snap-rq/backend/commands/importer"
	"snap-rq/backend/database"
	"snap-rq/backend/importsync"
	"snap-rq/backend/secrets"
)

const spec = `openapi: 3.0.3
info: {title: Pets API, version: "1"}
servers: [{url: https://api.example.com}]
paths:
  /pets:
    get: {tags: [pets], summary: List pets}
  /pets/{id}:
    get: {tags: [pets], summary: Get a pet}
`

type harness struct {
	t        *testing.T
	db       *sql.DB
	runner   *commands.Runner
	watcher  *importsync.Watcher
	specPath string
	sourceID int64

	mu     sync.Mutex
	events [][]importsync.Status
}

// newHarness imports spec with keep-in-sync on, through the commands, and
// starts a watcher that records what it would tell the window.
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
	h.writeSpec(spec)

	var projectID int64
	if err := db.QueryRow(`SELECT project_id FROM collections ORDER BY id LIMIT 1`).Scan(&projectID); err != nil {
		t.Fatal(err)
	}
	src := map[string]any{"kind": "file", "path": h.specPath}
	var p importer.PreviewResult
	h.run("import.preview", map[string]any{"project_id": projectID, "source": src}, &p)
	var res importer.ApplyResult
	h.run("import.apply", map[string]any{"project_id": projectID, "catalog": p.Catalog, "format": p.Format,
		"source": src, "auto_sync": true}, &res)
	h.sourceID = res.SourceID

	h.watcher = importsync.New(db, func(name string, data any) {
		if name != importsync.Event {
			t.Errorf("event %q", name)
		}
		h.mu.Lock()
		h.events = append(h.events, data.([]importsync.Status))
		h.mu.Unlock()
	})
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
	raw, _ := json.Marshal(in)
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

func (h *harness) lastEvent() []importsync.Status {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.events) == 0 {
		h.t.Fatal("no event sent")
	}
	return h.events[len(h.events)-1]
}

func TestAnUnchangedSourceHasNoChanges(t *testing.T) {
	h := newHarness(t)
	if s := h.watcher.CheckNow(context.Background(), h.sourceID); s.Changes != 0 || s.Error != "" {
		t.Errorf("status = %+v, want no changes", s)
	}
}

func TestAChangedSourceCountsItsChangesAndTellsTheWindow(t *testing.T) {
	h := newHarness(t)
	h.writeSpec(strings.Replace(spec, "summary: Get a pet", "summary: Fetch a pet", 1) + "  /owners:\n    get: {tags: [pets], summary: Owners}\n")

	s := h.watcher.CheckNow(context.Background(), h.sourceID)
	if s.Changes != 2 {
		t.Errorf("changes = %d, want 2 (one changed, one added)", s.Changes)
	}
	if ev := h.lastEvent(); len(ev) != 1 || ev[0].SourceID != h.sourceID || ev[0].Changes != 2 {
		t.Errorf("event = %+v, want every source's status", ev)
	}
}

func TestOnlyRequestsCount(t *testing.T) {
	h := newHarness(t)
	h.writeSpec(strings.Replace(spec, "version: \"1\"", "version: \"2\", description: reworded", 1))
	if s := h.watcher.CheckNow(context.Background(), h.sourceID); s.Changes != 0 {
		t.Errorf("changes = %d after editing only the spec's info, want 0", s.Changes)
	}
}

func TestAMissingFileIsAnError(t *testing.T) {
	h := newHarness(t)
	if err := os.Remove(h.specPath); err != nil {
		t.Fatal(err)
	}
	if s := h.watcher.CheckNow(context.Background(), h.sourceID); s.Error == "" {
		t.Errorf("status = %+v, want the read error", s)
	}
}

func TestAnUnlinkedSourceDropsOut(t *testing.T) {
	h := newHarness(t)
	h.watcher.CheckNow(context.Background(), h.sourceID)
	h.run("import.source.remove", map[string]any{"source_id": h.sourceID}, nil)

	h.watcher.CheckNow(context.Background(), h.sourceID)
	if ev := h.lastEvent(); len(ev) != 0 {
		t.Errorf("event = %+v after unlinking, want no sources", ev)
	}
	if st := h.watcher.Statuses(); len(st) != 0 {
		t.Errorf("statuses = %+v, want none", st)
	}
}
