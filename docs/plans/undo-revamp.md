# Undo revamp

Planned 2026-11-29 on `docs/undo-revamp`. Builds on the History panel (PR #113).

## Why

Undo works, but it is hard to follow and hard to maintain:

- **Ctrl+Z is global.** It undoes the newest change anywhere, even one in a view the user
  isn't looking at. A Ctrl+Z after "Delete forever" undid a "Create request" in another
  collection and deleted that request with everything typed into it since.
- **Every command is written twice.** 44 commands carry a hand-written `Snapshot` and `Undo`
  (~1,400 lines), plus `Changes` (~180) and `Describe` (~250). Every undo bug found so far
  lived in that second half or in runner workarounds for it.
- **Redo re-runs commands**, so a redone create gets a new id and later redo steps fail
  ("loading group 16: no rows"); the redo list then stays stuck on that step.
- **The history is persisted** in `undo_log` across restarts, which forced snapshots to
  survive schema migrations and secrets handling, and needed clean-up code (delete forever).

## Decisions

- **D1. Undo is contextual.** Each change belongs to the view it was made in. Ctrl+Z and
  Ctrl+Y only act on changes made in the view on screen. Anywhere else they do nothing but say
  so: *"Nothing to undo here — last change: Deleted 2 requests in Auth"*.
- **D2. The context is where the user acted, not what the rows are.** The frontend sends the
  open view's context with every command (`collection:12`, `favourite:3`, `script:7`,
  `trash:1`, `smart:recent:1`, `environments:1`, `cookies:1`). No inference from data: what
  the user did here is what Ctrl+Z undoes here.
- **D3. The history lives in memory**, in the Go backend. It is gone after a restart.
  Big and destructive changes already take a backup first (delete project, collection or
  environment, 10+ requests, delete forever, OpenAPI import, secrets reset), so a restart no
  longer needs undo to protect data. `undo_log` is dropped. The "Undo history limit" setting
  stays and caps the in-memory steps.
- **D4. Undo records rows, not commands.** While an undoable command runs, SQLite triggers
  record every row it inserts, updates or deletes (before and after) into a scratch table.
  The runner moves those rows into the in-memory step and empties the table before commit.
  Undo puts the "before" rows back; redo puts the "after" rows back. Commands only implement
  `Run`. `Snapshot`, `Undo` and `Changes` go away.
- **D5. Redo restores, it never re-runs.** A redone create comes back under its original id,
  so steps after it keep working.
- **D6. Undo refuses to overwrite.** Before undoing (or redoing), each recorded row must still
  match what the step left behind (or found). If it changed since (edited, sent, moved by a
  change in another view, deleted forever), the step is refused with a notice naming what
  changed and where. Nothing is overwritten silently. This replaces the delete-forever
  clean-up and stops "undo create" from destroying later edits.
- **D7. Descriptions are generic.** A command declares a past-tense verb and its subject
  table in `Info` (`Verb: "Deleted", Subject: "http_requests"`). The sentence comes from the
  recorded rows of that table: one row → its name (*Deleted “login”*), several → a count
  (*Deleted 2 requests*), one row whose name changed → *Renamed “a” to “b”*. The place is the
  context's title, sent by the frontend. `Describe`, the `summary`/`place` columns and their
  migration are removed.
- **D8. The frontend stays as it is**, apart from sending the context and the new "nothing
  here" notice. The History panel, toasts and shortcuts keep their look and behaviour, sealed
  by tests before the backend changes (phase 0).

## Design

### Contexts (frontend)

Each `WorkspaceView` gets a `context(): { key: string; title: string }`:

| View | Key | Title |
|---|---|---|
| Collection | `collection:<id>` | collection name |
| Favourite | `favourite:<id>` | favourite name |
| Script | `script:<id>` | script name |
| Trash | `trash:<projectId>` | "Bin" |
| All requests, Recent, Most used, Failing, Not used lately | `smart:<kind>:<projectId>` | view title |

Dialogs that change data outside the list (environments and variables, cookies) use their
own key while open: `environments:<projectId>`, `cookies:<projectId>`. MCP changes use
`assistant`; they are undoable from the History panel only.

`CommandApiService.execute` adds the active context to every call. The text editors keep
their own text undo; app Ctrl+Z still ignores inputs, textareas and CodeMirror.

### Engine (backend)

```
Runner
  steps   map[context][]*Step   // undo stacks, newest last
  redo    map[context][]*Step
  limit   int                   // undo history limit, across all contexts

Step
  id       int
  context  Context              // key + title
  command  string
  verb, subject
  rows     []RowChange          // table, rowid, before (nil = inserted), after (nil = deleted)
  at       time.Time
```

- **Recording.** At startup the runner (re)creates `AFTER INSERT/UPDATE/DELETE` triggers on
  each user-data table, generated from `PRAGMA table_info`, so migrations need no trigger
  maintenance. The triggers write only while a one-row flag table says an undoable command is
  running; the runner sets the flag inside the command's transaction and clears it before
  commit, so sends and typing (`request.update`) are never recorded.
- **Undo** (in a transaction): check D6, then apply the rows in reverse: delete inserted rows,
  re-insert deleted rows with their original ids, restore the changed columns of updated rows.
  Move the step to the context's redo list.
- **Redo**: the same, forwards, from the "after" rows.
- **New step** in a context clears that context's redo list only.
- **Changes event.** `command:changed` is derived from the recorded rows (table → UI
  component, ids), for runs, undos and redos alike.
- **Volatile columns** that the send flow updates on its own (`status_code`, `response_id`,
  `last_used_at`, `use_score`) are neither restored nor compared in D6.

### API

| Call | Change |
|---|---|
| `Execute(name, payload)` | + `context` (key, title) |
| `Undo()` / `Redo()` | → `Undo(contextKey)` / `Redo(contextKey)`; refusals and "nothing here" come back in the result, not as errors |
| `UndoStep(id)` | new: the toast's Undo button and History panel clicks, which act on a step the user can see |
| `History()` / `Stack()` | per context: counts and next labels for the open view; the panel's list carries each step's context |

### History panel

Shows the open view's changes first, with an "All changes" toggle. Steps of other views show
their place and a "Go there" button instead of undoing from afar. Clicking a step in the
open view keeps today's behaviour (undo back to it, asking first for several).

## Phases

- [ ] **P0. Seal the frontend** (`test/undo-seal`, before any backend change). Playwright,
  Chromium and WebKit, through the UI only: no `undo_log`, no step internals, no
  `commands.undo()` from `page.evaluate` except to seed. See *Seal tests* below.
- [ ] **P1. Spike** (R&D branch): triggers, cascade capture, undo/redo replay, D6 check, on
  three commands (`request.delete`, `group.create`, `request.bulk_set`). Answers the risks
  below.
- [ ] **P2. Engine**: in-memory steps, triggers for all user-data tables, replay, D6,
  derived `command:changed`. Port every undoable command to `Run` only. Drop `undo_log`.
- [ ] **P3. Contexts**: views provide their context; `execute` sends it; contextual Ctrl+Z /
  Ctrl+Y; the "nothing to undo here" notice; toast Undo by step id; MCP approval text no
  longer promises Ctrl+Z.
- [ ] **P4. Generic descriptions**: `Verb`/`Subject` in `Info` for every undoable command;
  remove `Describe` and the `summary`/`place` columns.
- [ ] **P5. History panel**: open view first, "All changes", "Go there".
- [ ] **P6. Clean-up**: delete `Snapshot`, `Undo`, `Changes`, `Describe` methods,
  `ReportsChanges`, the delete-forever undo clean-up and the redo re-insert workaround.
  Enable the P0 tests marked `fixme`.

## Seal tests (P0)

Written against today's app. Tests for behaviour that is about to change are added now as
`test.fixme`, with the expected new behaviour, and switched on in P3/P5.

| Area | Test | Now |
|---|---|---|
| Shortcuts | Ctrl+Z in a collection undoes a delete made there; Ctrl+Y redoes it | pass |
| Shortcuts | Ctrl+Z / Ctrl+Y inside a text field and the code editor leave app history alone | pass |
| Toast | an action shows its toast with Undo; clicking it undoes, then offers Redo | pass |
| Journeys | in one view, do → Ctrl+Z → old state on screen → Ctrl+Y → new state: delete requests, multi-select Body Apply, group, rename group, move to group, rename collection, restore from bin, delete script, delete environment, delete variable | pass |
| History panel | opens from the toolbar; newest first; undone above "Now"; click undoes back with confirmation; Escape; live update; no toast while open | pass (sentences checked by name only, not exact wording, since D7 rewrites them) |
| Context | Ctrl+Z in collection B does not undo a change made in collection A, and says where it was | fixme |
| Context | the toast's Undo still works after switching view | fixme |
| Redo | create → rename group → undo both → redo both: the group is back with its new name | fixme |
| Safety | create request → type a URL → Ctrl+Z refuses and keeps the request | fixme |
| Memory | after a restart the history is empty | fixme |

## Risks (answered by P1)

- **Cascades.** SQLite must fire triggers for rows removed by `ON DELETE CASCADE` (a
  request's responses, script links, favourite items) or undo can't restore them.
- **Size.** Deleting a request records its response bodies in memory. Bounded by the step
  limit; large deletes are also backed up (D3).
- **Undoing a create that has been used since** (sent, responses added): D6 must refuse it
  rather than cascade the responses away.
- **Secrets.** Variable and cookie values are encrypted at rest, so recorded rows hold
  ciphertext only, as the undo log does today.

## Open questions

- After a refusal (D6), does the step stay (Ctrl+Z repeats the notice) or is it dropped?
  Proposal: it stays, and the notice says which change in which view to undo first.
- Do the smart views (Recent, Most used…) share one context per project, or one each?
  Proposal: one each; it matches "the view on screen".
