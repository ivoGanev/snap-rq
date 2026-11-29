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
- **D6. Undo and redo always complete, and never destroy what they didn't make.** No step
  is ever refused or skipped. When the data moved on since the step (edited, sent, changed
  from another view, deleted forever), the rules under *Resilience* decide what happens.
  When the outcome differs from a plain undo, the toast says so: *"Undone: Created “login” —
  it had been edited since, so it went to the bin."*
- **D7. Descriptions are generic.** A command declares a past-tense verb and its subject
  table in `Info` (`Verb: "Deleted", Subject: "http_requests"`). The sentence comes from the
  recorded rows of that table: one row → its name (*Deleted “login”*), several → a count
  (*Deleted 2 requests*), one row whose name changed → *Renamed “a” to “b”*. The place is the
  context's title, sent by the frontend. `Describe`, the `summary`/`place` columns and their
  migration are removed.
- **D8. The frontend stays as it is**, apart from sending the context and the new "nothing
  here" notice. The History panel, toasts and shortcuts keep their look and behaviour.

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
- **Undo** (in one transaction): apply the rows in reverse under the *Resilience* rules:
  remove inserted rows, re-insert deleted rows with their original ids, restore the changed
  columns of updated rows. Move the step to the context's redo list.
- **Redo**: the same, forwards, from the "after" rows.
- **All or nothing.** A database error rolls the whole undo back, leaves the step where it
  was and reports the error; a retry can succeed.
- **New step** in a context clears that context's redo list only.
- **Changes event.** `command:changed` is derived from the recorded rows (table → UI
  component, ids), for runs, undos and redos alike.
- **Volatile columns** that the send flow updates on its own (`status_code`, `response_id`,
  `last_used_at`, `use_score`) are never restored.

### Resilience

Undo and redo always finish. These rules decide what they do when the data moved on:

1. **Put back only what the step changed.** An update restores only the columns the step
   changed; later edits to other columns stay. If the same column was changed again later
   (from another view), it is still set back: undo means "put back what this change did".
2. **Undoing a create never deletes content added since.** An inserted row is deleted
   outright only while it is unchanged and nothing new hangs off it. Otherwise it is removed
   the way the user would remove it by hand, through that kind's own delete:
   - a request edited or sent since goes to the **bin**, with its responses;
   - a group that gained requests is **ungrouped**; the requests stay;
   - a collection that gained requests is deleted the usual way: its requests go to the
     bin, and the delete-collection **backup** is taken first;
   - an environment that gained variables: the delete-environment backup is taken first.
3. **Re-inserting deleted rows accepts what changed since.**
   - A row that is already back (restored from the bin) is left as it is.
   - A request whose collection is gone returns to the **bin**, restorable from there.
   - A link whose other end is gone (a script link to a deleted script, a favourite item of
     a deleted favourite) is dropped: it holds no content of its own.
4. **Delete forever is final.** It removes the destroyed requests from every step in
   memory, so no undo brings them back; the rest of those steps still undo.
5. **Redo follows the same rules forwards.**

### API

| Call | Change |
|---|---|
| `Execute(name, payload)` | + `context` (key, title) |
| `Undo()` / `Redo()` | → `Undo(contextKey)` / `Redo(contextKey)`; "nothing here" and any note on the outcome (D6) come back in the result, not as errors |
| `UndoStep(id)` | new: the toast's Undo button and History panel clicks, which act on a step the user can see |
| `History()` / `Stack()` | per context: counts and next labels for the open view; the panel's list carries each step's context |

### History panel

Shows the open view's changes first, with an "All changes" toggle. Steps of other views show
their place and a "Go there" button instead of undoing from afar. Clicking a step in the
open view keeps today's behaviour (undo back to it, asking first for several).

## Phases

- [ ] **P1. Spike** (R&D branch): triggers, cascade capture, undo/redo replay and the
  *Resilience* rules, on three commands (`request.delete`, `group.create`,
  `request.bulk_set`). Answers the risks below.
- [ ] **P2. Engine**: in-memory steps, triggers for all user-data tables, replay, the
  *Resilience* rules, derived `command:changed`. Port every undoable command to `Run` only.
  Drop `undo_log`.
- [ ] **P3. Contexts**: views provide their context; `execute` sends it; contextual Ctrl+Z /
  Ctrl+Y; the "nothing to undo here" notice; toast Undo by step id; MCP approval text no
  longer promises Ctrl+Z.
- [ ] **P4. Generic descriptions**: `Verb`/`Subject` in `Info` for every undoable command;
  remove `Describe` and the `summary`/`place` columns.
- [ ] **P5. History panel**: open view first, "All changes", "Go there".
- [ ] **P6. Clean-up**: delete `Snapshot`, `Undo`, `Changes`, `Describe` methods,
  `ReportsChanges`, the delete-forever undo clean-up and the redo re-insert workaround.

## Risks (answered by P1)

- **Cascades.** SQLite must fire triggers for rows removed by `ON DELETE CASCADE` (a
  request's responses, script links, favourite items) or undo can't restore them.
- **Size.** Deleting a request records its response bodies in memory. Bounded by the step
  limit; large deletes are also backed up (D3).
- **"Unchanged and nothing new hangs off it"** (rule 2) needs a cheap, generic test: compare
  the row with its recorded "after" (volatile columns aside) and look for rows that reference
  it and were not created by the same step.
- **Secrets.** Variable and cookie values are encrypted at rest, so recorded rows hold
  ciphertext only, as the undo log does today.

## Open questions

- Do the smart views (Recent, Most used…) share one context per project, or one each?
  Proposal: one each; it matches "the view on screen".
