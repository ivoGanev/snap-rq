// Package importsync checks sources with keep-in-sync on, in the background:
// local ones every 30 s, URLs every 5 min.
//
// Each check reads the source, compares it with the snapshot of the last
// import, and sends every source's status to the window ("import:sync"), which
// shows the badge on the source's collections. It reads through the repository
// and the import engine; it never runs a command and never changes anything.
package importsync

import (
	"cmp"
	"context"
	"database/sql"
	"slices"
	"sync"
	"time"

	"snap-rq/backend/importengine"
	"snap-rq/backend/importengine/catalog"
	"snap-rq/backend/importengine/diff"
	"snap-rq/backend/importmap"
	"snap-rq/backend/repository"
)

// Event is what the window hears after every check: every source's status.
const Event = "import:sync"

// Status is one source's last check.
type Status struct {
	SourceID  int64  `json:"source_id"`
	ProjectID int64  `json:"project_id"`
	Changes   int    `json:"changes"` // requests added, removed or changed since the last import
	Error     string `json:"error,omitempty"`
	CheckedAt int64  `json:"checked_at"`
}

const (
	localEvery  = 30 * time.Second
	remoteEvery = 5 * time.Minute
	tick        = 10 * time.Second
)

type Watcher struct {
	db     *sql.DB
	engine *importengine.Engine
	emit   func(name string, data any)

	mu      sync.Mutex
	status  map[int64]Status
	checked map[int64]time.Time
}

func New(db *sql.DB, emit func(name string, data any)) *Watcher {
	return &Watcher{
		db: db, engine: importengine.New(), emit: emit,
		status: map[int64]Status{}, checked: map[int64]time.Time{},
	}
}

// Run checks due sources until ctx ends.
func (w *Watcher) Run(ctx context.Context) {
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		w.checkDue(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Statuses are the last results of every auto-sync source.
func (w *Watcher) Statuses() []Status {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]Status, 0, len(w.status))
	for _, s := range w.status {
		out = append(out, s)
	}
	slices.SortFunc(out, func(a, b Status) int { return cmp.Compare(a.SourceID, b.SourceID) })
	return out
}

// CheckNow checks one source straight away, auto sync or not.
func (w *Watcher) CheckNow(ctx context.Context, sourceID int64) Status {
	src, err := repository.NewImports(w.db).Source(sourceID, repository.KeepEncrypted)
	if err != nil {
		w.forget(sourceID)
		return Status{SourceID: sourceID, Error: err.Error()}
	}
	s := w.check(ctx, src)
	w.publish()
	return s
}

func (w *Watcher) checkDue(ctx context.Context) {
	sources, err := repository.NewImports(w.db).Sources(0)
	if err != nil {
		return
	}
	present := map[int64]bool{}
	for _, src := range sources {
		if !src.AutoSync {
			continue
		}
		present[src.ID] = true
		every := localEvery
		if src.Config.Kind == "url" {
			every = remoteEvery
		}
		w.mu.Lock()
		last, seen := w.checked[src.ID]
		w.mu.Unlock()
		if seen && time.Since(last) < every {
			continue
		}
		w.check(ctx, src)
	}
	w.mu.Lock()
	for id := range w.status {
		if !present[id] {
			delete(w.status, id)
			delete(w.checked, id)
		}
	}
	w.mu.Unlock()
	w.publish()
}

func (w *Watcher) check(ctx context.Context, src repository.ImportSource) Status {
	s := Status{SourceID: src.ID, ProjectID: src.ProjectID, CheckedAt: time.Now().Unix()}
	changes, err := w.compare(ctx, src.ID)
	if err != nil {
		s.Error = err.Error()
	} else {
		s.Changes = changes
	}
	w.mu.Lock()
	w.status[src.ID] = s
	w.checked[src.ID] = time.Now()
	w.mu.Unlock()
	return s
}

// compare reads the source and counts the requests that differ from the
// snapshot of the last import.
func (w *Watcher) compare(ctx context.Context, sourceID int64) (int, error) {
	saved, err := repository.NewImports(w.db).Source(sourceID, repository.Decrypt)
	if err != nil {
		return 0, err
	}
	src, err := saved.Config.Open()
	if err != nil {
		return 0, err
	}
	incoming, _, err := w.engine.Read(ctx, src)
	if err != nil {
		return 0, err
	}
	return countChanged(saved.Snapshot, importmap.Normalise(incoming)), nil
}

func countChanged(before, after *catalog.Catalog) int {
	n := 0
	for _, c := range diff.Two(before.DiffTree(), after.DiffTree()) {
		if c.Kind == "request" && c.Status != diff.Unchanged {
			n++
		}
	}
	return n
}

func (w *Watcher) forget(sourceID int64) {
	w.mu.Lock()
	delete(w.status, sourceID)
	delete(w.checked, sourceID)
	w.mu.Unlock()
	w.publish()
}

func (w *Watcher) publish() {
	if w.emit != nil {
		w.emit(Event, w.Statuses())
	}
}
