# OpenAPI sync

Planned 2026-11-30 on `rnd/openapi-sync` (R&D: no tests until the implementation is verified).

## Goal

A collection imported from an OpenAPI spec can stay linked to where the spec lives. When the
spec changes, the collection shows a badge; clicking it opens the import review dialog with
what changed. Nothing is applied without the user. The import dialog gets a **Keep in sync**
option, off by default.

## Decisions

- **D1. Sources are generic.** One `Source` interface (`backend/openapisync`) with three
  kinds: `file`, `folder` (top level only) and `url`. GitHub, GitLab, S3 and a server's live
  `/openapi.json` are all URL sources; no provider gets its own adapter. A new kind is a new
  entry in `kinds`, and nothing else changes.
- **D2. Private and public both work.** A URL source can send one header (for example
  `Authorization: Bearer …`). The config holds the secret's name; the value comes from the
  secrets vault when fetching.
- **D3. Change detection has three steps, cheapest first.**
  1. Skip the download: HTTP `If-None-Match` / `If-Modified-Since` (a 304 ends the check);
     files compare name, size and modification time.
  2. SHA-256 of the bytes: unchanged bytes end the check.
  3. SHA-256 of the plan (the requests the spec describes, as import builds them). Only this
     hash decides the badge, so formatting, key order and descriptions don't.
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

1. **Sources and check** — `Source`, `file` / `folder` / `url`, `Check`, and
   `openapi.PlanFromData` / `Plan.Hash`. *(started)*
2. **Storage** — `openapi_sources` table (project, config, auto_sync, state, snapshot,
   last error, pending) and `collections.openapi_source_id`.
3. **Three-way review** — `syncStatus` from the snapshot, conflict status in the dialog.
4. **Watcher and badge** — background checks per D6, badge and error icon in the sidebar.
5. **Import dialog** — source choice (file / folder / URL with optional secret header) and
   **Keep in sync**.
6. **Settings and context menu** — review, Sync now, sync settings, stop syncing; a sources
   list in Settings.
