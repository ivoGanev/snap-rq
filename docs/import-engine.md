# Import, export and sync

SnapRQ can import requests from an API spec, export a project as a spec, and keep imported
collections in sync with the spec they came from. Today the one format is OpenAPI: Swagger 2.0,
OpenAPI 3.0 and 3.1 are read; OpenAPI 3.0 and 3.1 are written.

This document explains how that works, from the user's click down to the database.

## The pieces

| Code | What it does |
|---|---|
| `backend/importengine` | The engine. Reads specs into requests and writes requests back as specs. Knows nothing about the database, commands, the UI or MCP. |
| `backend/importmap` | Converts between the engine's requests and the rows SnapRQ stores. |
| `backend/commands/importer` | The commands: `import.preview`, `import.apply`, `import.export`, `import.source.*`. The only way in, for the window and for MCP. |
| `backend/repository/imports.go` | Database reads for the commands and the watcher. |
| `backend/importsync` | The sync watcher: checks sources in the background and tells the window. |
| `frontend/src/app/import-dialog` | The import and review dialog. |
| `frontend/src/app/core/services/import.service.ts` | Calls the commands; holds the project's sources and the watcher's results. |
| `backend/mcp/tools_import.go` | The MCP tools. |

Dependencies point one way. The window and MCP run commands; commands use the engine, `importmap`
and the repository. The watcher uses the engine, `importmap` and the repository too, and never runs
a command. Nothing in the engine imports the app.

```mermaid
flowchart LR
    subgraph frontend[Frontend]
        UI[Import dialog, sidebar]
    end
    subgraph backend[Backend]
        CMD[Commands]
        W[Sync watcher]
        ENG[Engine]
        MAP[importmap]
        REPO[repository]
        DB[(SQLite)]
    end
    MCP[MCP client]

    UI -- runs --> CMD
    MCP -- runs --> CMD
    CMD --> ENG
    CMD --> MAP
    CMD --> REPO
    CMD -- writes --> DB
    REPO --> DB
    W --> ENG
    W --> MAP
    W --> REPO
    W -- "event import:sync" --> UI
```

## An import, start to finish

The user opens **Collections → Import…**.

1. **They choose where to read from:** a file, a folder (the `.yaml`, `.yml` and `.json` files
   directly in it; subfolders are not read) or a URL. A URL can need a token: they give the
   header name (`Authorization`), a scheme (`Bearer`) and the token. They can tick **Keep in sync**;
   it is off by default.
2. **Preview.** The dialog runs `import.preview`. It reads the source, turns the spec into
   requests, and compares them with what is already in the project. The dialog shows, per
   collection, each request as **new**, **changed**, **conflict**, **removed from source** or
   **unchanged**, and lets the user expand a changed request to see what changed.
3. **Import.** The user ticks what they want and clicks Import. The dialog runs `import.apply`
   with the requests the preview read, unchanged, and the ticks. A backup is taken first; an
   import can't be undone.

The preview hands the requests it read back to the dialog, and apply gets them from there. The
spec is read once, so what the user reviewed is exactly what gets applied, even if the URL
changes in between.

```mermaid
sequenceDiagram
    actor U as User
    box Frontend
        participant D as Import dialog
    end
    box Backend
        participant P as import.preview
        participant A as import.apply
        participant DB as SQLite
    end
    participant S as File, folder or URL

    U->>D: choose the source
    D->>P: run
    P->>S: read
    P->>DB: last import and linked requests
    P-->>D: requests read and the review
    U->>D: tick, Import
    D->>A: run with the requests read and the ticks
    A->>DB: backup, then write
    A-->>D: counts
```

## How a spec becomes requests

The engine's OpenAPI format (`importengine/format/openapi`) does this.

- **Which version:** it reads only the top-level `swagger` or `openapi` field. `swagger: "2.0"`
  goes to the 2.0 reader, `openapi: 3.x` to the 3.x reader. Both produce the same model, so
  everything after this step is the same for every version.
- **Swagger 2.0** is converted to OpenAPI 3.0 first (kin-openapi's converter), then read like
  any 3.0 spec: `host` + `basePath` + the first of `schemes` become the server, an `in: body`
  parameter the request body, and `in: formData` parameters form fields.
- **A folder** is read file by file and merged into one set of requests. A file that isn't a
  spec, or doesn't parse, is skipped with a warning shown in the review. A single file that
  fails is an error.
- **External `$ref`s are off:** a spec can't make SnapRQ read other files or URLs.

Then each operation becomes a request:

| From the spec | In SnapRQ |
|---|---|
| the operation's first tag (or the spec's title if it has none) | the collection |
| `summary`, else `operationId`, else `GET /pets/{id}` | the request's name |
| first server + path, with `{id}` written as `{{id}}` | the URL |
| query parameters | `?limit={{limit}}` on the URL |
| header parameters | `X-Tenant: {{X-Tenant}}` headers |
| cookie parameters | one `Cookie` header |
| JSON body | the spec's example, or one built from the schema (below) |
| form or multipart body | form fields by name; a form with no fields is no body |
| a body with neither a schema nor an example | no body |

A server URL with variables (`https://{env}.example.com`) gets each variable's default, or
`{{env}}` when it has none. A relative server (`/api/v3`), or no server at all, gets
`{{baseUrl}}` in front (`{{baseUrl}}/api/v3/pet`), so the requests can be sent once an
environment sets `baseUrl`.

**Bodies built from the schema.** Most specs describe bodies by schema rather than by example.
For each part of the schema, SnapRQ uses its `example`, else its `default`, else its first `enum`
value, else a placeholder by type: `"string"` (or a value that fits its `format`, such as a date
or an email), `0`, `false`, a list with one item, or an object with its properties. It follows
`$ref`s, merges `allOf`, takes the first of `oneOf` / `anyOf`, leaves out `readOnly` properties,
and stops where a schema refers back to itself. Petstore's `PUT /pet` becomes
`{"id": 10, "name": "doggie", "category": {"id": 1, "name": "Dogs"}, "photoUrls": ["string"], …}`.

**Tested against real specs.** `backend/importengine/testdata/real` holds published specs:
Swagger 2.0 (Petstore, Docker Engine), OpenAPI 3.0 (Petstore v3, Stripe) and OpenAPI 3.1
(GitHub's REST API, 1,288 operations). The tests check every operation becomes one request
that can be sent, with no empty bodies or forms, and that export reads back the same.

Every request also gets an **item ID**: its method and path, such as `GET /pets/{id}`. That is how
the same request is recognised the next time the spec is read.

## The review: comparing three versions

A plain "spec versus project" comparison can't tell who changed what. If the user edited a header
and the spec didn't, it would show the header as changed on every import. So the review compares
three versions of each request, matched by item ID:

- **base:** the request as the spec had it at the last import (the snapshot)
- **theirs:** the request as the spec has it now
- **mine:** the request as it is in SnapRQ

Each field (URL, method, name, each header, the body) is decided on its own:

| Spec since last import | User since last import | Result |
|---|---|---|
| didn't change it | anything | nothing to do: the user's value stays |
| changed it | didn't change it | **changed**: offered, ticked |
| changed it | changed it to the same | nothing to do |
| changed it | changed it differently | **conflict**: offered, unticked, with both values and the old one |

Then per request:

- in the spec, never imported: **new**, ticked
- gone from the spec: **removed from source**, shown for information; nothing is ever deleted
- deleted by the user, and the spec hasn't changed it since: not shown again
- deleted by the user, and the spec changed it since: offered as **new** again
- a request the user made themselves: never shown, because it isn't from this source

Example: the spec changes the body of `POST /pets`, and the user had only changed its
`X-Tenant` header. The body is a **change** (the spec changed it, the user didn't); the header is
left alone. If the user had also changed the body, the body would be a **conflict**.

Before comparing, the spec's requests go through the same conversion as a save would
(`importmap.Normalise`). SnapRQ has one form type and no "no body" type, and doesn't store auth or
variables; without this step a spec's urlencoded form and SnapRQ's stored form would always look
different.

The comparison itself is `importengine/diff`. It doesn't know about requests: anything that
describes itself as a tree of nodes (an ID, a label, named fields, children) can be compared.
`diff.Three` is the review above; `diff.Two` compares two versions (the watcher uses it);
`diff.Lines` is the line-by-line view of a changed body.

## What `import.apply` does

1. **Finds the source.** If the user imported from this path or URL before, that saved source is
   used. Otherwise a new one is created.
2. **Compares again**, the same way as the preview. The project may have changed between the
   preview and the click, so the review isn't taken on trust.
3. **Saves the source:** its location, the token (encrypted), Keep in sync, and the snapshot,
   which is now the spec that was just reviewed.
4. **Applies the ticks**, one request at a time:
   - **new:** added to the collection named after its folder (the tag). If the project has no
     collection by that name, one is created. The request is linked to the source and its item ID.
   - **changed or conflict:** the user's request keeps everything except the fields that differ,
     which take the spec's value.
   - **removed** and **unticked:** nothing.
5. **Returns** how many collections and requests were created and how many requests were updated.
   The dialog then reloads the sidebar and asks the watcher to check the source again, so its
   badge clears.

Because step 3 saves the reviewed spec as the snapshot, an unticked change is dismissed: it shows
again only when the spec changes it again.

Called without ticks (MCP does this when a client gives none), apply adds every new request and
changes nothing that exists.

## Sources and links

Every import saves its source, whether or not Keep in sync is on. That is what makes a second
import update the same requests instead of adding copies.

- **`import_sources`** has one row per place imported from, per project: the format, the location
  (`location_key` is the path or URL, used to find the source again), the config, the token, Keep
  in sync, and the snapshot.
- **The token** is encrypted with the same key as secret variables, and stored in its own column.
  The config never holds it, no command returns it, and it is only sent to that source's URL.
- **Links:** each imported request has `import_source_id` and `import_item_id`. Requests are
  matched by these only: requests imported before links existed, or made by hand, are never
  matched.

The source commands:

| Command | What it does |
|---|---|
| `import.source.list` | A project's sources: kind, location (a URL without its query string or user info), whether it has a token, Keep in sync, and the collections holding its requests. |
| `import.source.update` | Turns Keep in sync on or off. |
| `import.source.remove` | Forgets a source. Its requests stay; their links are cleared, so a later import from that place adds them as new. |

## Keep in sync

The watcher (`backend/importsync`) runs in the background for sources with Keep in sync on.
Local files and folders are checked every 30 seconds, URLs every 5 minutes.

A check reads the source, turns it into requests, and compares them with the snapshot. The
number of requests that differ is that source's status, or the error if reading failed. After
each round the watcher sends every source's status to the window as the event `import:sync`.

The watcher reads through the repository and the engine. It never runs a command and never
changes anything.

In the sidebar, a collection holding a source's requests shows:

- a sync icon when Keep in sync is on and nothing changed
- a badge with the number of changes when the spec changed; clicking it opens the review
- a red **!** when the last check failed, with the error as tooltip

The collection's context menu has **Review source changes…**, **Check source now**,
**Keep in sync** / **Stop keeping in sync** and **Unlink source…**.

## Export

**Collections → Export OpenAPI 3.0… / 3.1…** runs `import.export`. It reads the project's requests,
writes them through the engine and saves the file.

- each collection becomes a tag; a request group becomes `Collection / Group`
- the most common origin (`https://api.example.com`, or a `{{baseUrl}}` variable) becomes the
  server; a request on another origin gets its own
- `{{id}}` in a path becomes the path parameter `{id}`
- a request that repeats another's method and path, or whose method OpenAPI can't describe, is
  left out; the toast says how many

## MCP

| Tool | Runs | Class | On by default |
|---|---|---|---|
| `list_import_sources` | `import.source.list` | read | yes |
| `get_import_preview` | `import.preview` on a local file, folder or saved source | read | yes |
| `import_collection` | `import.preview`, then `import.apply` with what it read | content: the user approves each call | yes |
| `set_import_auto_sync` | `import.source.update` | organize | yes |
| `unlink_import_source` | `import.source.remove` | organize | yes |
| `preview_import_url`, `import_collection_url` | the same, for a public URL | external | no |

A client can never set or change a token or a source's location, so it can't send a saved
token to an address of its choosing. It can still preview and import a saved source that has a
token, by its id: the token only goes to the URL the user set. `import.export` writes a file and
is never available to MCP.

## Things to know

- Unticked changes are dismissed until the spec changes them again.
- Requests are matched by link only. Requests imported before this feature, or by hand, are
  never matched.
- A request restored from the bin comes back without its link.
- SnapRQ doesn't store auth or variables, so a spec's security schemes are not imported.
- A changed body is compared line by line. Above about a million line pairs it is shown as
  replaced whole.
- There is no window-focus check, and no list of sources in Settings yet; the collection menu
  covers the same actions.
