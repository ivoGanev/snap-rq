# Import engine

Planned 2026-12-01 on `rnd/import-engine` (R&D: no tests until the implementation is verified).
Replaces the current OpenAPI import and export, and supersedes the `rnd/openapi-sync` branch.

## Goals

- **Import and export through one engine**, with formats as plug-ins: OpenAPI (Swagger 2.0,
  OpenAPI 3.0 and 3.1) first; Postman, Insomnia, HAR or Bruno later without touching the rest.
- **Sources are generic:** a local file, the spec files at the top level of a folder, or a URL
  (public, or private with one header whose value comes from the secrets vault).
- **Auto sync:** an import can stay linked to its source (off by default). When the source
  changes, the collection shows a badge; the review dialog shows what changed, three ways.
  Nothing is applied without the user.
- **One diff tool** that compares anything, with no dependency on a format.
- **MCP** can preview and import, within the existing risk classes.

## Principles

- **The engine is self-contained.** `backend/importengine/...` imports only the standard
  library and the parsers it needs (kin-openapi inside the OpenAPI format). It knows nothing
  about the database, commands, the runner, MCP or the UI, so there is no cycle.
- **Commands do database work only.** Each runs in a transaction; writes hold the writer lock.
  No network, no file reads or writes, no parsing inside a command.
- **One service does everything else:** reads sources, resolves secrets, runs the engine,
  writes export files. The UI, the MCP tools and the sync watcher all go through it.
- **Formats produce a neutral catalog.** Review, sync, snapshots and links work on the catalog
  and are written once for every format.
- **The diff knows nothing about requests.** It compares trees of nodes with IDs and fields.

## Layers

```mermaid
flowchart TB
    subgraph outside[Outside SnapRQ]
        AI[MCP client]
        FS[(Files and folders)]
        NET[(URLs)]
    end

    subgraph frontend["Frontend: Angular, in the webview"]
        ID["Import dialog<br/>source + Keep in sync"]
        RD[Review dialog]
        SB["Sidebar<br/>badge + context menu"]
        EX[Export dialog]
    end

    subgraph backend["Backend: Go"]
        subgraph app["App: backend/services, backend/commands, backend/mcp"]
            S["ImportService<br/>bound to the frontend"]
            W[SyncWatcher]
            M[MCP server tools]
            RUN[Command runner]
            C["Commands: import.*, export.catalog<br/>database only"]
            DB[(SQLite)]
        end

        subgraph engine["Engine: backend/importengine, no app imports"]
            E[Engine facade]
            SRC["source<br/>Local, Remote"]
            REG[format registry]
            OA["format/openapi<br/>2.0, 3.0, 3.1"]
            PM["format/postman<br/>(later)"]
            CAT["catalog<br/>neutral requests"]
            D["diff<br/>depends on nothing"]
        end
    end

    ID -- "binding call" --> S
    RD -- "binding call" --> S
    SB -- "binding call" --> S
    EX -- "binding call" --> S
    W -- "event: changes / error" --> SB

    AI -- "MCP protocol" --> M
    M --> S
    W --> S

    S --> E
    S -- "runner.Run" --> RUN
    RUN --> C
    C --> DB
    C --> CAT
    C --> D

    E --> SRC
    E --> REG
    REG --> OA
    REG --> PM
    OA --> CAT
    PM --> CAT
    CAT -. "implements Diffable" .-> D
    OA -. "API implements Diffable" .-> D

    SRC -- read --> FS
    SRC -- "HTTP GET" --> NET
    S -- "export file" --> FS
```

- **The frontend only talks to `ImportService`**, through Wails bindings, and only listens for
  the watcher's events. It never runs import commands itself.
- **Only commands touch SQLite**, through the runner. The service, the watcher and the MCP tools
  reach the database through the service and the runner.
- **Only the engine's `source` reads files and URLs**; the service writes export files.
- **Engine dependencies only point down:** `diff` imports nothing, `catalog` imports `diff`,
  formats import `catalog`, the facade imports formats and `source`. The app imports the
  engine, never the other way round.

## Packages

```
backend/importengine/                  Engine facade: Read, Write, Diff
backend/importengine/diff/             Node, Diffable, Two, Three, Lines
backend/importengine/catalog/          Catalog, Folder, Request, ItemID; DiffTree
backend/importengine/source/           Documents, Source, Local, Remote, Config
backend/importengine/format/           Format, Registry, Warning
backend/importengine/format/openapi/   OpenAPI format: Detect, Read, Write
backend/importengine/format/openapi/api/   the API model (internal to OpenAPI); DiffTree
backend/importengine/format/openapi/v2/    Swagger 2.0 decode
backend/importengine/format/openapi/v3/    OpenAPI 3.0 / 3.1 decode and encode
backend/importengine/format/postman/   (later)

backend/commands/importer/             commands: database only
backend/services/importer/             ImportService, SyncWatcher (app side)
```

## Class diagrams

### Engine

```mermaid
classDiagram
    direction LR

    class Engine {
        +Formats Registry
        +Read(ctx, Source) Catalog, Warnings, error
        +Write(Catalog, format, version) bytes, error
        +Diff(before, after Diffable) Changes
    }

    class Source {
        <<interface>>
        +Read(ctx) Documents, error
    }
    class Local {
        +Path string
    }
    class Remote {
        +URL string
        +Header string
        +Value string
        +Client HTTPClient
    }
    class Config {
        +Kind string
        +Path string
        +URL string
        +Auth AuthConfig
        +Open(secret func) Source, error
    }
    Source <|.. Local
    Source <|.. Remote
    Config ..> Source : opens

    class Format {
        <<interface>>
        +Name() string
        +Detect(Documents) bool
        +Read(Documents) Catalog, Warnings, error
        +Write(Catalog, version) bytes, error
    }
    class Registry {
        +Read(Documents) Catalog, Warnings, error
        +Lookup(name) Format
    }
    class OpenAPIFormat
    class PostmanFormat
    Format <|.. OpenAPIFormat
    Format <|.. PostmanFormat
    Registry o-- Format

    Engine --> Registry
    Engine ..> Source
    Engine ..> Diff
    Format ..> Catalog : produces

    class Catalog {
        +Title string
        +Folders Folder[]
        +DiffTree() Node
    }
    class Folder {
        +Name string
        +Folders Folder[]
        +Requests Request[]
    }
    class Request {
        +ID ItemID
        +Name string
        +Method string
        +URL string
        +Headers Header[]
        +Body Body
        +Auth Auth
        +Variables map
    }
    Catalog *-- Folder
    Folder *-- Folder
    Folder *-- Request

    class Diff {
        <<package>>
        +Two(before, after Node) Change[]
        +Three(base, theirs, mine Node) Change[]
        +Lines(before, after string) Line[]
    }
    class Diffable {
        <<interface>>
        +DiffTree() Node
    }
    Diffable <|.. Catalog
```

### Diff

```mermaid
classDiagram
    direction LR
    class Node {
        +ID string
        +Kind string
        +Label string
        +Fields map~string,string~
        +Children Node[]
    }
    class Diffable {
        <<interface>>
        +DiffTree() Node
    }
    class Change {
        +Path string[]
        +Kind string
        +Label string
        +Status Status
        +Fields FieldChange[]
    }
    class FieldChange {
        +Field string
        +Status Status
        +Base string
        +Before string
        +After string
        +Lines Line[]
    }
    class Status {
        <<enumeration>>
        added
        removed
        changed
        conflict
        unchanged
    }
    Node *-- Node : children
    Diffable ..> Node : builds
    Change *-- FieldChange
    Change --> Status
    FieldChange --> Status
```

### OpenAPI format

```mermaid
classDiagram
    direction LR
    class OpenAPIFormat {
        +Detect(Documents) bool
        +Read(Documents) Catalog, Warnings, error
        +Write(Catalog, version) bytes, error
        -decoders VersionDecoder[]
    }
    class VersionDecoder {
        <<interface>>
        +Detect(doc bytes) bool
        +Decode(Documents) API, Warnings, error
    }
    class V2Decoder
    class V3Codec {
        +Encode(API, version) bytes, error
    }
    VersionDecoder <|.. V2Decoder
    VersionDecoder <|.. V3Codec
    OpenAPIFormat o-- VersionDecoder

    class API {
        +Title string
        +Version string
        +Servers Server[]
        +Operations Operation[]
        +Security SecurityScheme[]
        +DiffTree() Node
    }
    class Operation {
        +ID OperationID
        +Method string
        +Path string
        +Summary string
        +Tags string[]
        +Parameters Parameter[]
        +Body Body
        +Security string[]
        +Deprecated bool
    }
    class Parameter {
        +Name string
        +In Location
        +Required bool
        +Example string
    }
    API *-- Operation
    Operation *-- Parameter
    V2Decoder ..> API
    V3Codec ..> API
    OpenAPIFormat ..> API : toCatalog / fromCatalog
```

The `API` model is internal to the OpenAPI format. It also implements `Diffable`, which gives a
spec-to-spec diff ("what changed between these two specs") for free.

### App side

```mermaid
classDiagram
    direction LR
    class ImportService {
        -engine Engine
        -run RunnerFunc
        -specs PreviewCache
        +Preview(ctx, projectID, SourceInput) PreviewResult
        +Import(projectID, token, picks, autoSync) ImportResult
        +Export(projectID, format, version, path) ExportResult
        -open(SourceInput) Source, sourceID
    }
    class SyncWatcher {
        -svc ImportService
        +Run(ctx)
        -checkOne(ctx, SavedSource)
    }
    class PreviewCommand {
        +Info() import.preview, ReadOnly
        +Run(input) Review
    }
    class ApplyCommand {
        +Info() import.apply
        +Run(input) ApplyResult
        +BackupBefore(input)
    }
    class ExportCatalogCommand {
        +Info() export.catalog, ReadOnly
    }
    class SourceCommands {
        import.source.list
        import.source.get
        import.source.update
        import.source.remove
    }
    class store {
        -tx Tx
        +linked(projectID, sourceID) Catalog
        +snapshot(sourceID) Catalog
        +saveSource(projectID, Config) id
        +saveSnapshot(sourceID, Catalog)
        +apply(projectID, sourceID, plan) ApplyResult
    }
    SyncWatcher --> ImportService
    ImportService ..> PreviewCommand : runner
    ImportService ..> ApplyCommand : runner
    ImportService ..> ExportCatalogCommand : runner
    ImportService ..> SourceCommands : runner
    PreviewCommand --> store
    ApplyCommand --> store
    ExportCatalogCommand --> store
    SourceCommands --> store
```

## Engine code

### Sources

```go
package source

// Documents are files by name: one for a file or URL, several for a folder.
type Documents map[string][]byte

// Source reads documents. It knows nothing about formats, hashes or the database.
type Source interface {
	Read(ctx context.Context) (Documents, error)
}

// Local is a file, or the .yaml, .yml and .json files at the top level of a folder.
type Local struct{ Path string }

// Remote is a document at a URL. Header and Value authenticate a private one,
// such as "Authorization" and "Bearer …"; the caller resolves Value from the vault.
type Remote struct {
	URL    string
	Header string
	Value  string
	Client *http.Client
}

// Config is what a command input or a stored source holds.
type Config struct {
	Kind string      `json:"kind"` // "file" | "folder" | "url"
	Path string      `json:"path,omitempty"`
	URL  string      `json:"url,omitempty"`
	Auth *AuthConfig `json:"auth,omitempty"`
}

// AuthConfig names the secret; the value never appears in a config.
type AuthConfig struct {
	Header string `json:"header"`           // "Authorization", "X-API-Key"
	Scheme string `json:"scheme,omitempty"` // "Bearer"; empty sends the secret alone
	Secret string `json:"secret"`           // the vault item's name
}

func (c Config) Open(secret func(name string) (string, error)) (Source, error)
```

`Remote` refuses responses over 20 MB and has a 30 s timeout. Error messages drop the URL's
query string and user info, since either can hold a token.

### Formats

```go
package format

// Format turns documents of one kind into a catalog, and back where it can.
type Format interface {
	Name() string // "openapi", "postman"
	Detect(docs source.Documents) bool
	Read(docs source.Documents) (*catalog.Catalog, []Warning, error)
	Write(c *catalog.Catalog, version string) ([]byte, error) // ErrUnsupported if read-only
}

// Registry is ordered; the first format whose Detect matches reads.
type Registry []Format

func (r Registry) Read(docs source.Documents) (*catalog.Catalog, []Warning, error)
func (r Registry) Lookup(name string) (Format, bool)

type Warning struct {
	Document string // file name, when it concerns one
	Message  string // "skipped notes.json: not an OpenAPI or Swagger document"
}
```

### Catalog

```go
package catalog // neutral: no OpenAPI, no Postman, no database

type Catalog struct {
	Title   string   `json:"title"`
	Folders []Folder `json:"folders"`
}

type Folder struct {
	Name     string    `json:"name"`
	Folders  []Folder  `json:"folders,omitempty"` // Postman nests; OpenAPI tags give one level
	Requests []Request `json:"requests"`
}

type Request struct {
	ID        ItemID            `json:"id"` // OpenAPI: "GET /users/{id}"; Postman: the item's id
	Name      string            `json:"name"`
	Method    string            `json:"method"`
	URL       string            `json:"url"`
	Headers   []Header          `json:"headers,omitempty"`
	Body      Body              `json:"body"`
	Auth      *Auth             `json:"auth,omitempty"`
	Variables map[string]string `json:"variables,omitempty"`
}

type ItemID string

type Header struct{ Name, Value string }

type Body struct {
	Type   string   `json:"type"` // "none", "json", "text", "form", "multipart"
	Text   string   `json:"text,omitempty"`
	Fields []Header `json:"fields,omitempty"`
}

type Auth struct {
	Type   string `json:"type"` // "bearer", "basic", "apikey"
	In     string `json:"in,omitempty"`
	Name   string `json:"name,omitempty"`
	Value  string `json:"value,omitempty"` // a {{variable}}, never a real token
}
```

### Diff

```go
package diff // imports nothing from the engine

// Node is anything that can be compared: a folder, a request, an operation.
type Node struct {
	ID       string            // stable identity among its siblings
	Kind     string            // "folder", "request", "operation"; for display only
	Label    string            // "Create user"
	Fields   map[string]string // flattened values: "method", "header.authorization", "body"
	Children []Node
}

// Diffable is implemented by any model that wants to be compared.
type Diffable interface {
	DiffTree() Node
}

type Status string // added | removed | changed | conflict | unchanged

type Change struct {
	Path   []string // node IDs from the root down to this node
	Kind   string
	Label  string
	Status Status
	Fields []FieldChange
}

type FieldChange struct {
	Field  string
	Status Status // per field: a conflict is one field changed on both sides
	Base   string // three-way only
	Before string
	After  string
	Lines  []Line // line diff, for multi-line values like bodies
}

// Two compares two versions.
func Two(before, after Node) []Change

// Three compares base with theirs and with mine. A field conflicts only when
// both sides changed it, to different values.
func Three(base, theirs, mine Node) []Change

// Lines is the line diff of two texts.
func Lines(before, after string) []Line
```

Matching is by `ID` at each level, never by position or name. Nested values are flattened by
the model into keys (`header.authorization`); repeated names get an index (`header.accept#2`).

How a model makes itself comparable:

```go
func (c *Catalog) DiffTree() diff.Node {
	root := diff.Node{ID: "root", Kind: "catalog", Label: c.Title}
	for _, f := range c.Folders {
		root.Children = append(root.Children, f.node())
	}
	return root
}

func (r Request) node() diff.Node {
	fields := map[string]string{"method": r.Method, "url": r.URL, "body": r.Body.Text}
	for name, value := range indexed(r.Headers) {
		fields["header."+name] = value
	}
	return diff.Node{ID: string(r.ID), Kind: "request", Label: r.Name, Fields: fields}
}
```

Using it:

```go
diff.Two(oldSpec.DiffTree(), newSpec.DiffTree())                          // spec vs spec
diff.Three(snapshot.DiffTree(), incoming.DiffTree(), project.DiffTree())  // sync review
```

### Three-way, per field

```mermaid
flowchart TD
    A[Field in base, theirs and mine] --> B{theirs = base?}
    B -- yes --> U[unchanged: keep mine]
    B -- no --> C{mine = base?}
    C -- yes --> UP["changed: take theirs (ticked)"]
    C -- no --> D{mine = theirs?}
    D -- yes --> U2[unchanged: both made the same change]
    D -- no --> X["conflict: show both (unticked)"]
```

At node level: in theirs but not in base → **added**; in base but not in theirs → **removed**
(information only, never deleted); a node with only unchanged fields → **unchanged**.

### OpenAPI format

```go
package openapi

// Format reads Swagger 2.0 and OpenAPI 3.0 / 3.1, and writes OpenAPI 3.0 / 3.1.
type Format struct {
	decoders []VersionDecoder // v3 first, then v2
}

func (Format) Name() string { return "openapi" }

func (f Format) Read(docs source.Documents) (*catalog.Catalog, []format.Warning, error) {
	spec, warnings, err := f.decode(docs) // picks the decoder by the top-level swagger/openapi field
	if err != nil {
		return nil, warnings, err
	}
	return toCatalog(spec), warnings, nil
}

func (f Format) Write(c *catalog.Catalog, version string) ([]byte, error) {
	return v3.Encode(fromCatalog(c), version)
}
```

- **Version detection** reads only the top-level `swagger: "2.0"` or `openapi: "3.x"` field.
- **2.0** decodes straight into the `API` model: `host` + `basePath` + `schemes` become servers,
  `in: body` becomes the body, `in: formData` becomes form fields.
- **3.0 / 3.1** decode with the kin-openapi loader; external `$ref`s stay off.
- **Several documents** (a folder) are merged; files that aren't specs are skipped with a warning.
- **`toCatalog`** holds the operation → request choices: one folder per first tag (or the spec
  title), URL = first server + path with `{id}` → `{{id}}`, query and header parameters as
  `{{name}}`, body from the example (or `{}` for JSON, field names for forms), name from the
  summary, then operationId, then `METHOD /path`. `ItemID` is `METHOD /normalised/path`.

The `API` model:

```go
package api

type API struct {
	Title      string
	Version    string
	Servers    []Server
	Operations []Operation
	Security   []SecurityScheme
}

type Operation struct {
	ID         OperationID // "GET /users/{id}"
	Method     string
	Path       string
	Summary    string
	Tags       []string
	Parameters []Parameter
	Body       *Body
	Security   []string
	Deprecated bool
}

type OperationID string

type Parameter struct {
	Name     string
	In       Location // path | query | header | cookie
	Required bool
	Example  string
}

type Body struct {
	MediaType string
	Example   string
	Fields    []string
}

type Server struct {
	URL       string
	Variables map[string]string
}

type SecurityScheme struct {
	Name, Type, In, ParamName, Scheme string
}
```

### Engine facade

```go
package importengine

type Engine struct {
	Formats format.Registry
}

func New() *Engine // registry: openapi (and later postman)

func (e *Engine) Read(ctx context.Context, src source.Source) (*catalog.Catalog, []format.Warning, error) {
	docs, err := src.Read(ctx)
	if err != nil {
		return nil, nil, err
	}
	return e.Formats.Read(docs)
}

func (e *Engine) Write(c *catalog.Catalog, formatName, version string) ([]byte, error) {
	f, ok := e.Formats.Lookup(formatName)
	if !ok {
		return nil, fmt.Errorf("unknown format %q", formatName)
	}
	return f.Write(c, version)
}
```

## Mapping a catalog to SnapRQ

| Catalog | SnapRQ |
|---|---|
| top-level `Folder` | collection |
| nested `Folder` | request group in that collection; deeper levels are flattened into the group name (`Admin / Users`) |
| `Request` | request; `Headers` as header lines, `Body` as body type + body / form |
| `Request.ID` | `http_requests.import_item_id` |
| the source | `http_requests.import_source_id` |
| `Auth` | a header with a `{{variable}}` value; never a real token |

## Commands: database only

| Command | Input → output | Read-only | Backup |
|---|---|---|---|
| `import.preview` | `project_id`, `catalog`, `source_id?` → review (`[]diff.Change` grouped by collection) | yes | no |
| `import.apply` | `project_id`, `catalog`, `source_id?`, `source?`, `picks?`, `auto_sync` → counts, `source_id` | no | yes |
| `export.catalog` | `project_id` → the project's requests as a `Catalog` | yes | no |
| `import.source.list` | `project_id` → sources: kind, location (redacted), `has_auth`, `auto_sync`, collections | yes | no |
| `import.source.get` | `source_id` → config, snapshot, resolved auth value (**service only, never MCP**) | yes | no |
| `import.source.update` | `source_id`, `auto_sync` and/or location or auth | no | no |
| `import.source.remove` | `source_id` → clears links, deletes the source; requests stay | no | no |

```go
// Preview compares a catalog with the project. Read-only.
type Preview struct{ tx *sql.Tx }

func NewPreview(tx *sql.Tx) commands.Command { return &Preview{tx: tx} }

func (Preview) Info() commands.Info {
	return commands.Info{FunctionID: "import.preview", Label: "Preview import", ReadOnly: true}
}

type previewInput struct {
	ProjectID int64            `json:"project_id"`
	Catalog   *catalog.Catalog `json:"catalog"`             // read by the service
	SourceID  int64            `json:"source_id,omitempty"` // saved source: three-way review
}

func (c Preview) Run(raw json.RawMessage) (any, error) {
	var in previewInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	db := store{c.tx}
	mine, err := db.linked(in.ProjectID, in.SourceID)
	if err != nil {
		return nil, err
	}
	base, err := db.snapshot(in.SourceID) // empty for a new source
	if err != nil {
		return nil, err
	}
	return review(diff.Three(base.DiffTree(), in.Catalog.DiffTree(), mine.DiffTree())), nil
}
```

```go
// Apply writes the picked items as requests and, with auto sync, saves the
// source, the snapshot and the links.
type Apply struct{ tx *sql.Tx }

func NewApply(tx *sql.Tx) commands.Command { return &Apply{tx: tx} }

func (Apply) Info() commands.Info {
	return commands.Info{FunctionID: "import.apply", Label: "Import"}
}

type applyInput struct {
	ProjectID int64            `json:"project_id"`
	Catalog   *catalog.Catalog `json:"catalog"`
	SourceID  int64            `json:"source_id,omitempty"`
	Source    *source.Config   `json:"source,omitempty"` // saved when AutoSync
	Picks     []Pick           `json:"picks,omitempty"`  // omitted: add every new item
	AutoSync  bool             `json:"auto_sync"`
}

type Pick struct {
	ItemID catalog.ItemID `json:"item_id"`
	Fields []string       `json:"fields,omitempty"` // for changes: which fields to take; empty = all non-conflicting
}

func (c Apply) Run(raw json.RawMessage) (any, error) {
	var in applyInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	db := store{c.tx}
	mine, err := db.linked(in.ProjectID, in.SourceID)
	if err != nil {
		return nil, err
	}
	base, err := db.snapshot(in.SourceID)
	if err != nil {
		return nil, err
	}

	// Picks are checked against a review made here, so a project that
	// changed since the preview is handled as it is now.
	changes := diff.Three(base.DiffTree(), in.Catalog.DiffTree(), mine.DiffTree())
	plan := planFrom(changes, in.Catalog, in.Picks)

	sourceID := in.SourceID
	if in.AutoSync && sourceID == 0 {
		if sourceID, err = db.saveSource(in.ProjectID, *in.Source); err != nil {
			return nil, err
		}
	}
	res, err := db.apply(in.ProjectID, sourceID, plan) // inserts, updates, links
	if err != nil {
		return nil, err
	}
	if sourceID != 0 {
		if err := db.saveSnapshot(sourceID, in.Catalog); err != nil {
			return nil, err
		}
	}
	res.SourceID = sourceID
	return res, nil
}

// BackupBefore: an import can't be undone and can change many requests.
func (c Apply) BackupBefore(raw json.RawMessage) (commands.BackupNeed, bool, error) {
	var in applyInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return commands.BackupNeed{}, false, err
	}
	return commands.BackupNeed{
		Trigger: string(backup.TriggerOpenAPIImport),
		Reason:  fmt.Sprintf("before Import %s", in.Catalog.Title),
	}, true, nil
}
```

`store` is a small type in the commands package that holds the SQL, so each `Run` reads as steps.

### Command input and output

```jsonc
// import.preview (built by the service from what the user chose)
{ "project_id": 1, "source_id": 4, "catalog": { "title": "Pets API", "folders": [ … ] } }

// review
{ "collections": [
    { "name": "pets", "exists": true,
      "items": [
        { "item_id": "GET /pets", "status": "unchanged" },
        { "item_id": "POST /pets", "status": "changed",
          "fields": [{ "field": "body", "status": "changed", "before": "{…}", "after": "{…}",
                       "lines": [ … ] }] },
        { "item_id": "PUT /pets/{id}", "status": "conflict",
          "fields": [{ "field": "header.x-tenant", "status": "conflict",
                       "base": "{{tenant}}", "before": "acme", "after": "{{tenantId}}" }] },
        { "item_id": "DELETE /pets/{id}", "status": "added" },
        { "item_id": "GET /pets/search", "status": "removed" } ] } ] }

// import.apply
{ "project_id": 1, "source_id": 4, "catalog": { … },
  "picks": [ { "item_id": "DELETE /pets/{id}" },
             { "item_id": "POST /pets", "fields": ["body"] } ],
  "auto_sync": true }
→ { "source_id": 4, "collections_created": 0, "requests_created": 1, "requests_updated": 1 }
```

## The service

```go
type ImportService struct {
	engine *importengine.Engine
	run    func(name string, input, out any) error // runner.Run wrapper
	specs  previewCache                            // previewed catalogs by token, for a few minutes
}

// Preview reads and decodes the source outside any transaction, then reviews it.
func (s *ImportService) Preview(ctx context.Context, projectID int64, src SourceInput) (PreviewResult, error) {
	source, sourceID, err := s.open(src) // a saved source's auth comes from import.source.get
	if err != nil {
		return PreviewResult{}, err
	}
	cat, warnings, err := s.engine.Read(ctx, source)
	if err != nil {
		return PreviewResult{}, err
	}
	var rev Review
	if err := s.run("import.preview", previewInput{projectID, cat, sourceID}, &rev); err != nil {
		return PreviewResult{}, err
	}
	return PreviewResult{Token: s.specs.put(cat, src), Warnings: warnings, Review: rev}, nil
}

// Import applies the picks to the exact catalog that was previewed.
func (s *ImportService) Import(projectID int64, token string, picks []Pick, autoSync bool) (ApplyResult, error) {
	cat, src, ok := s.specs.take(token)
	if !ok {
		return ApplyResult{}, errors.New("the preview has expired; open it again")
	}
	var res ApplyResult
	err := s.run("import.apply", applyInput{
		ProjectID: projectID, Catalog: cat, SourceID: src.ID, Source: src.Config,
		Picks: picks, AutoSync: autoSync,
	}, &res)
	return res, err
}

// Export reads the requests by command; encoding and the file write stay out of the database.
func (s *ImportService) Export(projectID int64, formatName, version, path string) (ExportResult, error) {
	var cat catalog.Catalog
	if err := s.run("export.catalog", map[string]int64{"project_id": projectID}, &cat); err != nil {
		return ExportResult{}, err
	}
	data, err := s.engine.Write(&cat, formatName, version)
	if err != nil {
		return ExportResult{}, err
	}
	return ExportResult{Requests: cat.Count()}, os.WriteFile(path, data, 0o644)
}
```

## Flows

### Import

```mermaid
sequenceDiagram
    actor U as User
    box Frontend
        participant UI as Import / review dialog
    end
    box Backend
        participant S as ImportService
        participant E as Engine
        participant R as Runner + commands
        participant DB as SQLite
    end
    participant X as File, folder or URL

    U->>UI: choose file, folder or URL, Keep in sync off
    UI->>S: Preview(project, source) via binding
    opt saved source with auth
        S->>R: import.source.get
        R->>DB: read source
        R-->>S: config, resolved header value
    end
    S->>E: Read(source)
    E->>X: Source.Read
    X-->>E: Documents
    E->>E: Registry: Detect → Format.Read → Catalog
    E-->>S: Catalog, warnings
    S->>R: import.preview(project, catalog, source_id)
    R->>DB: linked requests, snapshot
    R-->>S: review (diff.Three)
    S-->>UI: token, warnings, review
    UI->>U: review dialog
    U->>UI: picks
    UI->>S: Import(token, picks, autoSync) via binding
    S->>R: import.apply(catalog, picks, auto_sync)
    R->>DB: backup, insert/update, links, source + snapshot
    R-->>S: counts, source_id
    S-->>UI: result
```

### Sync

```mermaid
sequenceDiagram
    box Backend
        participant W as SyncWatcher
        participant S as ImportService
        participant E as Engine
        participant R as Runner + commands
        participant DB as SQLite
    end
    participant X as File, folder or URL
    box Frontend
        participant SB as Sidebar
    end

    loop start-up, window focus, every 30 s (local) / 5 min (URL)
        W->>R: import.source.list (auto_sync on)
        R->>DB: read sources
        R-->>W: sources
        W->>S: check(source)
        S->>R: import.source.get
        R->>DB: config, snapshot
        R-->>S: config, resolved auth, snapshot
        S->>E: Read(source)
        E->>X: Source.Read
        X-->>E: Documents
        E-->>S: Catalog
        S->>E: Diff(snapshot, catalog)
        E-->>S: changes
        S-->>W: changes or error
        alt changes
            W-)SB: event: source N has K changes
        else error
            W-)SB: event: source N failed (message)
        end
    end
    SB->>SB: badge on the source's collections
    Note over SB,S: clicking the badge opens the review: the Import flow with source_id
```

### Export

```mermaid
sequenceDiagram
    actor U as User
    box Frontend
        participant UI as Export dialog
    end
    box Backend
        participant S as ImportService
        participant R as Runner + commands
        participant DB as SQLite
        participant E as Engine
    end
    participant F as File

    U->>UI: format, version, file
    UI->>S: Export(project, format, version, path) via binding
    S->>R: export.catalog(project)
    R->>DB: read requests
    R-->>S: Catalog
    S->>E: Write(catalog, format, version)
    E-->>S: bytes
    S->>F: write file
    S-->>UI: counts
```

### MCP

```mermaid
flowchart LR
    subgraph outside[Outside SnapRQ]
        T[MCP client: tool call]
    end

    subgraph backend["Backend: Go"]
        P{tool enabled?}
        K{source}
        S[ImportService.Preview]
        A{which tool?}
        I[ImportService.Import]
        N[refused]
        N2["refused: use the _url tool"]
        N3["refused: auth is set in SnapRQ only"]
    end

    subgraph frontend["Frontend: Angular"]
        APP["approval prompt<br/>(content class)"]
    end

    T --> P
    P -- no --> N
    P -- yes --> K
    K -- "url, from preview_import / import_collection" --> N2
    K -- "auth given" --> N3
    K -- "file, folder, saved source_id" --> S
    K -- "url via a _url tool" --> S
    S --> A
    A -- "preview tool" --> RES[review returned to the client]
    A -- "import tool" --> APP
    APP -- approved --> I
    APP -- declined --> N
```

## MCP

Today read, organize and content tools are on by default (content tools ask the user on every
call); external, sensitive and destructive tools are off.

| MCP tool | Through | Risk | Default | Can do |
|---|---|---|---|---|
| `list_import_sources` | `import.source.list` | read | on | see saved sources and whether they auto-sync |
| `preview_import` | `ImportService.Preview` | read | on | preview a local file or folder, or a saved source by `source_id` |
| `import_collection` | `ImportService.Preview` + `Import` | content (asks each call) | on | import from a file, folder or saved source; set `auto_sync` |
| `set_import_auto_sync` | `import.source.update` (only `auto_sync`) | organize | on | turn syncing on or off |
| `unlink_import_source` | `import.source.remove` | organize | on | stop syncing; requests stay |
| `preview_import_url`, `import_collection_url` | the same, URL without auth | external | off | fetch a public document from a URL the client gives |

Never available to MCP:

- **attaching or changing auth on a source** — a client could point a source at its own server
  and receive a vault token. Saved sources with auth can still be previewed and imported by
  `source_id`: the token only goes to the URL the user set;
- **changing a saved source's location**;
- **export**, which writes a file.

`import_collection` replaces `import_openapi` and moves from organize to content: with picks it
can overwrite what existing requests send. `preview_import` on a file that isn't a supported
format returns an error without the file's contents. Request values in results go through MCP's
existing secret masking.

```go
func importCollection(svc *ImportService) toolHandler {
	return func(ctx context.Context, in importCollectionInput) (any, error) {
		if in.Source.Kind == "url" {
			return nil, errors.New("URLs need the import_collection_url tool")
		}
		if in.Source.Auth != nil {
			return nil, errors.New("authentication can only be set in SnapRQ")
		}
		prev, err := svc.Preview(ctx, in.ProjectID, in.Source)
		if err != nil {
			return nil, err
		}
		return svc.Import(in.ProjectID, prev.Token, in.Picks, in.AutoSync)
	}
}
```

## Storage

```sql
CREATE TABLE import_sources (
    id          INTEGER PRIMARY KEY,
    project_id  INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    format      TEXT    NOT NULL,           -- "openapi"
    config      TEXT    NOT NULL,           -- source.Config as JSON (secret name only)
    auto_sync   INTEGER NOT NULL DEFAULT 0,
    snapshot    TEXT,                       -- the last applied Catalog as JSON
    created_at  TEXT    NOT NULL,
    updated_at  TEXT    NOT NULL
);

ALTER TABLE http_requests ADD COLUMN import_source_id INTEGER REFERENCES import_sources(id) ON DELETE SET NULL;
ALTER TABLE http_requests ADD COLUMN import_item_id   TEXT;
```

Check results (changes waiting, last error, last checked) live in the watcher's memory and are
worked out again after a restart.

## UI

- **Import dialog:** source choice at the top — file, folder or URL (with an optional header
  and a secret from the vault) — and **Keep in sync**, off by default. Then the review.
- **Review dialog:** renders `diff.Change`s generically: path and label per item, a row per
  field, `Lines` in the existing line diff. Statuses: added (ticked), changed (ticked),
  conflict (unticked, base / mine / theirs shown), removed (information only), unchanged
  (folded).
- **Sidebar:** a synced collection shows a sync icon; a badge with the number of changes when
  the source changed; a warning icon with the error as tooltip when a check fails.
- **Collection context menu:** Review changes, Sync now, Sync settings…, Stop syncing.
- **Settings:** an Import sources section listing each source, its last check and error.
- **Export:** format and version choice (OpenAPI 3.0 or 3.1).

## Security

- A source config never holds a secret's value, only its name; the value is resolved by the
  service just before reading and is never logged or returned.
- Only the user can attach auth to a source (UI). MCP can't set or change auth or a location.
- External `$ref`s stay off: a document must not make the app read other files or URLs.
- `Remote` has a size limit and timeout; errors redact query strings and user info.
- Go's HTTP client drops the `Authorization` header on redirects to another host.

## Steps

1. **Engine:** `diff`, `catalog`, `source`, `format` with the OpenAPI format (2.0, 3.0, 3.1
   decode; 3.0 / 3.1 encode), the facade. Self-contained; built and vetted.
2. **Commands, service, UI:** `import.preview`, `import.apply`, `export.catalog`,
   `ImportService`, the import dialog on top of them, export through the engine. The old
   `backend/commands/openapi` and its tests are deleted.
3. **Sync:** `import_sources`, request links, `auto_sync` on import, `import.source.*`, the
   watcher, the badge, the three-way review, the context menu and the Settings section.
4. **MCP:** the tools above; `import_openapi` replaced by `import_collection`.
5. **Postman** (later): `format/postman` and its registration.

## Open questions

- **Adopting existing requests on a first import.** A project may already hold requests for the
  same endpoints, with no links. Options: always add new ones; or let a format offer a matcher
  (OpenAPI: method + path) that links existing requests before the review.
- **External `$ref`s** inside the source's own folder or URL directory.
- **Security schemes → auth.** The model carries them; whether import turns them into headers
  with `{{variables}}`.
- **Server variables** (`{env}` in a server URL) → environment variables?
- **`response.save_to_file`** still writes a file from inside a command; leave it or move it to
  a service like export.
