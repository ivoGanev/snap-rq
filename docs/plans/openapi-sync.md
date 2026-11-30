# OpenAPI sync

Planned 2026-11-30 on `rnd/openapi-sync` (R&D: no tests until the implementation is verified).

## Goal

A collection imported from an OpenAPI spec can stay linked to where the spec lives. When the
spec changes, the collection shows a badge; clicking it opens the import review dialog with
what changed. Nothing is applied without the user. The import dialog gets a **Keep in sync**
option, off by default.

## Decisions

- **D1. A source only reads bytes.** `Source.Read` returns the documents by file name; it
  knows nothing about hashes, plans or collections. Two sources: `Local` (a file, or the
  spec files at the top level of a folder) and `Remote` (a URL). GitHub, GitLab, S3 and a
  server's live `/openapi.json` are all `Remote`; no provider gets its own adapter.
- **D2. Private and public both work.** `Remote` can send one header (for example
  `Authorization: Bearer …`). The stored config holds the secret's name; the caller resolves
  the value from the vault before reading.
- **D3. Change detection is written once, in `Check`, for every source.**
  1. SHA-256 of the bytes: unchanged bytes end the check.
  2. SHA-256 of the plan (the requests the spec describes, as import builds them). Only this
     hash decides the badge, so formatting, key order and descriptions don't.

  HTTP `If-None-Match` can be added later as a wrapper around `Remote` if downloads matter.
- **D3a. Import and sync parse the same way.** `openapi.PlanFromData` is the only spec parser;
  import reads its file and calls it.
- **D4. Review compares the spec with itself.** A snapshot of the last applied plan is kept.
  Each request is classified three ways (base = snapshot, theirs = new spec, mine = project):

  | base → theirs | base → mine | Shown as |
  |---|---|---|
  | changed | same | update (ticked) |
  | changed | changed | conflict (unticked, existing diff) |
  | same | changed | nothing |
  | new | — | new (ticked) |
  | gone | — | removed upstream (information only, never deleted) |

- **D5. External `$ref`s stay off**, as in import. Undecided whether to allow refs inside the
  source's own folder or URL directory later.
- **D6. Checks:** local sources at start-up, on window focus and every 30 s; URL sources at
  start-up and every 5 min, plus **Sync now**. Nothing is fetched until a URL source exists.

## Steps

1. **Sources and check** — `Source`, `Local`, `Remote`, `Check`, and
   `openapi.PlanFromData` / `Plan.Hash` / `HashDocs`. *(done, not yet verified)*
2. **Storage** — `openapi_sources` table (project, config, auto_sync, state, snapshot,
   last error, pending) and `collections.openapi_source_id`.
3. **Three-way review** — `syncStatus` from the snapshot, conflict status in the dialog.
4. **Watcher and badge** — background checks per D6, badge and error icon in the sidebar.
5. **Import dialog** — source choice (file / folder / URL with optional secret header) and
   **Keep in sync**.
6. **Settings and context menu** — review, Sync now, sync settings, stop syncing; a sources
   list in Settings.
