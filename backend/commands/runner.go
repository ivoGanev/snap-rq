package commands

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// The runner is deliberately dumb: it looks up the command, opens the
// transaction, calls Snapshot (undoable commands only), calls Run, writes
// the undo log row inside the same transaction, and commits. Undo hands
// the stored snapshot and result back to the command's Undo. Redo re-runs
// the command from its recorded input. It never inspects or reverses any
// data itself.

var (
	// ErrNothingToUndo is returned by Undo on an empty log.
	ErrNothingToUndo = errors.New("nothing to undo")
	// ErrNothingToRedo is returned by Redo on an empty redo list.
	ErrNothingToRedo = errors.New("nothing to redo")
)

const (
	// EventChanged fires after every write command, carrying the command
	// name; the frontend refreshes the matching entity.
	EventChanged = "command:changed"
	// EventHistory fires whenever the undo log changes.
	EventHistory = "command:history"
	// EventUpdate and EventFinish carry an observable command's progress
	// and completion.
	EventUpdate = "command:update"
	EventFinish = "command:finish"
)

type Runner struct {
	db          *sql.DB
	factories   map[string]Factory
	infos       map[string]Info
	undoable    map[string]bool
	guarded     map[string]bool
	observables map[string]ObservableFactory
	guard       BackupGuard

	mu         sync.Mutex
	limit      func() int
	lastAction string // "run", "undo" or "redo" — drives the undo toast
	lastLabel  string
	runSeq     int64

	runsMu  sync.Mutex
	running map[string]context.CancelFunc
}

// NewRunner returns a runner for the given database.
func NewRunner(db *sql.DB) *Runner {
	return &Runner{
		db:          db,
		factories:   map[string]Factory{},
		infos:       map[string]Info{},
		undoable:    map[string]bool{},
		guarded:     map[string]bool{},
		observables: map[string]ObservableFactory{},
		running:     map[string]context.CancelFunc{},
	}
}

// Register makes commands runnable by name.
func (r *Runner) Register(factories ...Factory) error {
	for _, factory := range factories {
		cmd := factory(nil)
		info := cmd.Info()
		if info.FunctionID == "" {
			return errors.New("a command has no FunctionID")
		}
		if _, exists := r.factories[info.FunctionID]; exists {
			return fmt.Errorf("command %s is already registered", info.FunctionID)
		}
		r.factories[info.FunctionID] = factory
		r.infos[info.FunctionID] = info
		_, r.undoable[info.FunctionID] = cmd.(UndoableCommand)
		_, r.guarded[info.FunctionID] = cmd.(BackupGuarded)
		if r.undoable[info.FunctionID] {
			if _, ok := cmd.(ReportsChanges); !ok {
				return fmt.Errorf("command %s is undoable but does not report its changes", info.FunctionID)
			}
		}
	}
	return nil
}

// RegisterObservable makes an observable command startable by name.
func (r *Runner) RegisterObservable(f ObservableFactory) error {
	cmd := f(r.db)
	info := cmd.Info()
	if info.FunctionID == "" {
		return errors.New("an observable command has no FunctionID")
	}
	if _, exists := r.observables[info.FunctionID]; exists {
		return fmt.Errorf("observable command %s is already registered", info.FunctionID)
	}
	r.observables[info.FunctionID] = f
	return nil
}

// SetUndoLimit installs the settings-backed undo log size.
func (r *Runner) SetUndoLimit(fn func() int) { r.limit = fn }

func (r *Runner) undoLimit() int {
	if r.limit != nil {
		if n := r.limit(); n > 0 {
			return n
		}
	}
	return 100
}

// event is one Wails event, sent after the lock is released.
type event struct {
	name string
	data any
}

// emit is a variable so tests can watch the events.
var emit = func(events []event) {
	app := application.Get()
	if app == nil {
		return
	}
	for _, e := range events {
		app.Event.Emit(e.name, e.data)
	}
}

// Run executes a command by name.
func (r *Runner) Run(name string, input json.RawMessage) (any, error) {
	factory, ok := r.factories[name]
	if !ok {
		return nil, fmt.Errorf("unknown command %q", name)
	}
	info := r.infos[name]

	// Read-only commands (queries, sends) run without the writer lock, so
	// a slow send never blocks a rename; the transaction is rolled back,
	// discarding anything a read-only command should not have written.
	if info.ReadOnly {
		tx, err := r.db.Begin()
		if err != nil {
			return nil, err
		}
		defer tx.Rollback()
		return factory(tx).Run(input)
	}

	r.mu.Lock()
	finish, err := r.backupBefore(name, factory, input)
	if err != nil {
		r.mu.Unlock()
		return nil, err
	}
	result, events, err := r.runWrite(name, info, factory, input)
	r.mu.Unlock()
	if finish != nil {
		finish(err == nil)
	}
	emit(events)
	return result, err
}

// SetBackupGuard sets what takes a backup before guarded commands (main
// wires backend/backup in; tests and a nil guard take none).
func (r *Runner) SetBackupGuard(g BackupGuard) { r.guard = g }

// backupBefore asks a guarded command what it is about to change, in a
// short read transaction, then lets the guard take the backup. It runs under
// the writer lock, so nothing changes between the backup and the command.
func (r *Runner) backupBefore(name string, factory Factory, input json.RawMessage) (func(bool), error) {
	if r.guard == nil || !r.guarded[name] {
		return nil, nil
	}
	tx, err := r.db.Begin()
	if err != nil {
		return nil, err
	}
	need, needed, err := factory(tx).(BackupGuarded).BackupBefore(input)
	tx.Rollback()
	if err != nil || !needed {
		// A run that can't be described fails on its own in Run.
		return nil, nil
	}
	return r.guard(need)
}

// Begin starts an observable command and returns its run id immediately.
// The command runs in its own goroutine, outside the writer lock; progress
// and completion are emitted as command:update / command:finish events.
func (r *Runner) Begin(name string, input json.RawMessage) (string, error) {
	f, ok := r.observables[name]
	if !ok {
		return "", fmt.Errorf("unknown observable command %q", name)
	}
	cmd := f(r.db)
	runID := fmt.Sprintf("run-%d", atomic.AddInt64(&r.runSeq, 1))
	ctx, cancel := context.WithCancel(context.Background())
	r.runsMu.Lock()
	r.running[runID] = cancel
	r.runsMu.Unlock()
	// The runner guarantees the lifecycle: exactly one finish per run, even
	// when the command calls Finish twice or panics.
	var finishOnce sync.Once
	obs := Observer{
		Update: func(data any) {
			emit([]event{{EventUpdate, Update{RunID: runID, Command: name, Data: data}}})
		},
		Finish: func(result any, err error) {
			finishOnce.Do(func() {
				finish := Finish{RunID: runID, Command: name, Result: result}
				if err != nil {
					finish.Error = err.Error()
				}
				emit([]event{{EventFinish, finish}})
			})
		},
		Context: ctx,
	}
	go func() {
		defer r.forgetRun(runID)
		// A panicking command still finishes, and doesn't take the app down.
		defer func() {
			if p := recover(); p != nil {
				obs.Finish(nil, fmt.Errorf("%s failed unexpectedly: %v", name, p))
			}
		}()
		cmd.Run(input, obs)
	}()
	return runID, nil
}

// Cancel stops a running observable command; unknown or finished runs are
// ignored.
func (r *Runner) Cancel(runID string) {
	r.runsMu.Lock()
	cancel := r.running[runID]
	r.runsMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (r *Runner) forgetRun(runID string) {
	r.runsMu.Lock()
	cancel := r.running[runID]
	delete(r.running, runID)
	r.runsMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (r *Runner) runWrite(name string, info Info, factory Factory, input json.RawMessage) (any, []event, error) {
	tx, err := r.db.Begin()
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()

	cmd := factory(tx)

	var snapshot string
	if r.undoable[name] {
		saved, err := cmd.(UndoableCommand).Snapshot(input)
		if err != nil {
			return nil, nil, err
		}
		raw, err := json.Marshal(saved)
		if err != nil {
			return nil, nil, err
		}
		snapshot = string(raw)
	}

	result, err := cmd.Run(input)
	if err != nil {
		return nil, nil, err
	}

	reporter, reports := cmd.(ReportsChanges)
	var resultRaw []byte
	if reports || r.undoable[name] {
		resultRaw, _ = json.Marshal(result)
	}

	var events []event
	if reports {
		events = append(events, event{EventChanged, changedEvent(name, reporter.Changes(input, resultRaw))})
	}
	if r.undoable[name] {
		desc := describe(cmd, info.Label, input, []byte(snapshot), resultRaw)
		if err := r.recordUndo(tx, name, info.Label, string(input), snapshot, string(resultRaw), desc, false); err != nil {
			return nil, nil, err
		}
		r.lastAction, r.lastLabel = "run", desc.Summary
		events = append(events, event{EventHistory, r.status()})
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	return result, events, nil
}

// recordUndo stores how to reverse this run — inside the run's own
// transaction, so a committed change can never lack its undo row.
// A redo keeps the rest of the redo list; any other run ends it.
func (r *Runner) recordUndo(tx *sql.Tx, name, label, input, snapshot, result string, desc Description, isRedo bool) error {
	_, err := tx.Exec(
		`INSERT INTO undo_log (command, label, input, snapshot, result, created_at, state, summary, place)
		 VALUES (?, ?, ?, ?, ?, ?, 'undo', ?, ?)`,
		name, label, input, snapshot, result, time.Now().UnixMilli(), desc.Summary, desc.Place,
	)
	if err != nil {
		return err
	}

	if !isRedo {
		if _, err := tx.Exec(`DELETE FROM undo_log WHERE state = 'redo'`); err != nil {
			return err
		}
	}
	// trim to the limit, oldest first
	_, err = tx.Exec(
		`DELETE FROM undo_log WHERE state = 'undo' AND id NOT IN
		 (SELECT id FROM undo_log WHERE state = 'undo' ORDER BY id DESC LIMIT ?)`,
		r.undoLimit(),
	)
	return err
}

// Undo reverses the newest undoable run. An Undo error means the data is
// gone for good or the state has diverged: the step is dropped with a
// notice and the next one is tried.
func (r *Runner) Undo() (UndoResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	var skipped []string
	for {
		row := r.newestRow("undo")
		if row == nil {
			return UndoResult{Skipped: skipped}, ErrNothingToUndo
		}

		tx, err := r.db.Begin()
		if err != nil {
			return UndoResult{Skipped: skipped}, err
		}
		cmd := r.factories[row.Command](tx)
		undoable, ok := cmd.(UndoableCommand)
		if !ok {
			tx.Rollback()
			r.deleteRow(row.ID)
			continue
		}

		if err := undoable.Undo([]byte(row.Snapshot), []byte(row.Result)); err != nil {
			tx.Rollback()
			r.deleteRow(row.ID)
			skipped = append(skipped, fmt.Sprintf("Skipped %q: %v", row.summary(), err))
			continue
		}
		// Re-inserted rather than flipped: the new id puts the step on top of
		// the redo list, so redo repeats the most recently undone step first.
		if _, err := tx.Exec(
			`INSERT INTO undo_log (command, label, input, snapshot, result, created_at, state, summary, place)
			 SELECT command, label, input, snapshot, result, created_at, 'redo', summary, place FROM undo_log WHERE id = ?`,
			row.ID,
		); err != nil {
			tx.Rollback()
			return UndoResult{Skipped: skipped}, err
		}
		if _, err := tx.Exec(`DELETE FROM undo_log WHERE id = ?`, row.ID); err != nil {
			tx.Rollback()
			return UndoResult{Skipped: skipped}, err
		}
		if err := tx.Commit(); err != nil {
			return UndoResult{Skipped: skipped}, err
		}

		r.lastAction, r.lastLabel = "undo", row.summary()
		emit([]event{
			{EventChanged, changedEvent(row.Command, changesOf(cmd, row.Input, row.Result))},
			{EventHistory, r.status()},
		})
		return UndoResult{Command: row.Command, Label: row.summary(), Skipped: skipped}, nil
	}
}

// Redo re-runs the newest undone run from its recorded input; the re-run's
// own Snapshot and log row replace the old one.
func (r *Runner) Redo() (UndoResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	row := r.newestRow("redo")
	if row == nil {
		return UndoResult{}, ErrNothingToRedo
	}

	tx, err := r.db.Begin()
	if err != nil {
		return UndoResult{}, err
	}
	defer tx.Rollback()

	cmd := r.factories[row.Command](tx)

	var snapshot string
	if r.undoable[row.Command] {
		saved, err := cmd.(UndoableCommand).Snapshot([]byte(row.Input))
		if err != nil {
			return UndoResult{}, err
		}
		raw, _ := json.Marshal(saved)
		snapshot = string(raw)
	}
	result, err := cmd.Run([]byte(row.Input))
	if err != nil {
		return UndoResult{}, err
	}
	resultRaw, _ := json.Marshal(result)
	desc := describe(cmd, row.Label, []byte(row.Input), []byte(snapshot), resultRaw)
	if err := r.recordUndo(tx, row.Command, row.Label, row.Input, snapshot, string(resultRaw), desc, true); err != nil {
		return UndoResult{}, err
	}
	if _, err := tx.Exec(`DELETE FROM undo_log WHERE id = ?`, row.ID); err != nil {
		return UndoResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return UndoResult{}, err
	}

	r.lastAction, r.lastLabel = "redo", desc.Summary
	emit([]event{
		{EventChanged, changedEvent(row.Command, changesOf(cmd, row.Input, string(resultRaw)))},
		{EventHistory, r.status()},
	})
	return UndoResult{Command: row.Command, Label: desc.Summary}, nil
}

// Status is the summary the undo menu keeps on screen.
type Status struct {
	UndoSteps     int    `json:"undoSteps"`
	RedoSteps     int    `json:"redoSteps"`
	NextUndoLabel string `json:"nextUndoLabel"`
	NextRedoLabel string `json:"nextRedoLabel"`
	LastAction    string `json:"lastAction"`
	LastLabel     string `json:"lastLabel"`
}

// Status returns the current summary.
func (r *Runner) Status() Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.status()
}

func (r *Runner) status() Status {
	status := Status{LastAction: r.lastAction, LastLabel: r.lastLabel}
	r.db.QueryRow(`SELECT COUNT(*) FROM undo_log WHERE state = 'undo'`).Scan(&status.UndoSteps)
	r.db.QueryRow(`SELECT COUNT(*) FROM undo_log WHERE state = 'redo'`).Scan(&status.RedoSteps)
	if row := r.newestRow("undo"); row != nil {
		status.NextUndoLabel = row.summary()
	}
	if row := r.newestRow("redo"); row != nil {
		status.NextRedoLabel = row.summary()
	}
	return status
}

// StepInfo is one undo step as the History panel shows it.
type StepInfo struct {
	Command string `json:"command"`
	Summary string `json:"summary"`
	Place   string `json:"place"`
	At      int64  `json:"at"` // unix milliseconds
}

// StepList is the history in the order Undo and Redo take it: Undo newest
// first, Redo most recently undone first.
type StepList struct {
	Undo []StepInfo `json:"undo"`
	Redo []StepInfo `json:"redo"`
}

// Steps lists the undo and redo steps.
func (r *Runner) Steps() StepList {
	r.mu.Lock()
	defer r.mu.Unlock()

	list := StepList{Undo: []StepInfo{}, Redo: []StepInfo{}}
	rows, err := r.db.Query(
		`SELECT command, label, summary, place, created_at, state FROM undo_log ORDER BY id DESC`)
	if err != nil {
		return list
	}
	defer rows.Close()
	for rows.Next() {
		var row undoRow
		if err := rows.Scan(&row.Command, &row.Label, &row.Summary, &row.Place, &row.CreatedAt, &row.State); err != nil {
			return list
		}
		step := StepInfo{Command: row.Command, Summary: row.summary(), Place: row.Place, At: row.CreatedAt}
		if row.State == "redo" {
			list.Redo = append(list.Redo, step)
		} else {
			list.Undo = append(list.Undo, step)
		}
	}
	return list
}

// ListCommands returns the catalog.
func (r *Runner) ListCommands() []CommandInfo {
	infos := make([]CommandInfo, 0, len(r.infos))
	for name, info := range r.infos {
		infos = append(infos, CommandInfo{
			Name:     name,
			Label:    info.Label,
			Undoable: r.undoable[name],
			ReadOnly: info.ReadOnly,
		})
	}
	return infos
}

// CommandChanged is the payload of EventChanged: the operation plus the
// rows it changed, so the frontend refreshes exactly those.
type CommandChanged struct {
	Operation string      `json:"operation"`
	Changes   []RowChange `json:"changes"`
}

// changesOf asks the command which rows it changed, from the same input and
// result the run is logged with.
func changesOf(cmd Command, input, result string) []RowChange {
	if reporter, ok := cmd.(ReportsChanges); ok {
		return reporter.Changes([]byte(input), []byte(result))
	}
	return nil
}

// changedEvent splits the command name ("request.delete") into its
// operation.
func changedEvent(name string, changes []RowChange) CommandChanged {
	_, operation, _ := strings.Cut(name, ".")
	return CommandChanged{Operation: operation, Changes: changes}
}

// UndoResult reports what an Undo or Redo did.
type UndoResult struct {
	Command string `json:"command"`
	Label   string `json:"label"`
	// Skipped lists steps that could not be undone because their rows were
	// destroyed for good.
	Skipped []string `json:"skipped,omitempty"`
}

func (r *Runner) newestRow(state string) *undoRow {
	var row undoRow
	err := r.db.QueryRow(
		`SELECT id, command, label, input, snapshot, result, created_at, state, summary, place
		 FROM undo_log WHERE state = ? ORDER BY id DESC LIMIT 1`, state,
	).Scan(&row.ID, &row.Command, &row.Label, &row.Input, &row.Snapshot, &row.Result, &row.CreatedAt, &row.State,
		&row.Summary, &row.Place)
	if err != nil {
		return nil
	}
	return &row
}

func (r *Runner) deleteRow(id int64) {
	r.db.Exec(`DELETE FROM undo_log WHERE id = ?`, id)
}

type undoRow struct {
	ID        int64
	Command   string
	Label     string
	Input     string
	Snapshot  string
	Result    string
	CreatedAt int64
	State     string
	Summary   string
	Place     string
}

func (row undoRow) summary() string {
	if row.Summary != "" {
		return row.Summary
	}
	return row.Label
}

// describe asks a Describer for the step's words; others get their label.
func describe(cmd Command, label string, input, snapshot, result json.RawMessage) Description {
	if d, ok := cmd.(Describer); ok {
		desc := d.Describe(input, snapshot, result)
		if desc.Summary == "" {
			desc.Summary = label
		}
		return desc
	}
	return Description{Summary: label}
}
