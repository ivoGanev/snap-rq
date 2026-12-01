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

- **The engine is a self-contained library.** `backend/importengine/...` imports only the
  standard library and the parsers it needs (kin-openapi inside the OpenAPI format). It knows
  nothing about the database, commands, the runner, MCP or the UI, so there is no cycle.
- **Entry points call commands; nothing else does.** The frontend runs commands through
  `CommandService`, MCP through its tool catalog. Both go through the runner. No service sits
  above the commands, and background work never runs a command.
- **Commands use libraries for their work:** the engine for sources, formats and diffs,
  `backend/repository` for database reads, and a small `store` for their writes.
- **Read-only commands may read files and URLs.** The runner runs them without the writer lock,
  so a slow download blocks nothing, the same way `request.send` makes HTTP calls today.
- **The sync watcher is background work**, not an entry point: it uses the engine and the
  repository directly and tells the frontend by event.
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
        subgraph entry["Entry points"]
            CS["CommandService<br/>bound to the frontend"]
            M[MCP server tools]
        end

        subgraph app["App"]
            RUN[Command runner]
            C["Commands<br/>import.preview, import.apply,<br/>import.export, import.source.*"]
            W["SyncWatcher<br/>background"]
            REPO["repository<br/>database reads"]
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

    ID -- "command via binding" --> CS
    RD -- "command via binding" --> CS
    SB -- "command via binding" --> CS
    EX -- "command via binding" --> CS
    AI -- "MCP protocol" --> M

    CS --> RUN
    M --> RUN
    RUN --> C

    C --> E
    C --> REPO
    C -- "writes (store)" --> DB
    C -- "export file" --> FS
    REPO --> DB

    W --> E
    W --> REPO
    W -- "event: changes / error" --> SB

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
```

- **The frontend and MCP only run commands**; the frontend also listens for the watcher's
  events. Both reach the commands through the runner, never past it.
- **Commands depend on libraries, never the other way round:** the engine and the repository
  know nothing about commands.
- **The watcher never runs a command.** It reads through the repository, checks with the
  engine, and sends an event; the review the user opens from the badge is a command again.
- **Engine dependencies only point down:** `diff` imports nothing, `catalog` imports `diff`,
  formats import `catalog`, the facade imports formats and `source`.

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

backend/commands/importer/             import.preview, import.apply, import.export, import.source.*; store
backend/repository/imports.go          ImportSources, ImportSource, Snapshot, LinkedCatalog, ProjectCatalog
backend/importsync/                    Watcher: background checks, events
backend/mcp/tools_import.go            the MCP tools: checks, then commands
```

## Class diagrams

### Engine

```mermaid
classDiagram
    direction LR

    class Engine {
        +Formats Registry
        +Read(ctx, Source) Catalog, Warnings, error
        +Write(Catalog, format, version) bytes, Warnings, error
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
        +Write(Catalog, version) bytes, Warnings, error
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
        +Write(Catalog, version) bytes, Warnings, error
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

    class CommandService {
        +Execute(name, input) result
    }
    class MCPTools {
        +previewImport(s, in)
        +importCollection(s, in)
    }
    class Runner {
        +Run(name, input) result
    }
    CommandService --> Runner
    MCPTools --> Runner

    class PreviewCommand {
        +Info() import.preview, ReadOnly
        +Run(input) PreviewResult
    }
    class ApplyCommand {
        +Info() import.apply
        +Run(input) ApplyResult
        +BackupBefore(input) BackupNeed
    }
    class ExportCommand {
        +Info() import.export, ReadOnly
        +Run(input) ExportResult
    }
    class SourceCommands {
        import.source.list
        import.source.update
        import.source.remove
    }
    Runner --> PreviewCommand
    Runner --> ApplyCommand
    Runner --> ExportCommand
    Runner --> SourceCommands

    class store {
        -tx Tx
        +saveSource(projectID, Config) id
        +saveSnapshot(sourceID, Catalog)
        +apply(projectID, sourceID, plan) ApplyResult
    }
    class repository {
        <<package>>
        +ImportSources(q, projectID) SavedSource[]
        +ImportSource(q, id, Secrets) SavedSource
        +Snapshot(q, sourceID) Catalog
        +LinkedCatalog(q, projectID, sourceID) Catalog
        +ProjectCatalog(q, projectID) Catalog
    }
    class Engine {
        +Read(ctx, Source) Catalog, Warnings, error
        +Write(Catalog, format, version) bytes, Warnings, error
    }
    class Watcher {
        -db DB
        -engine Engine
        -emit func
        +Run(ctx)
        -checkOne(ctx, sourceID) Status
    }

    PreviewCommand --> Engine
    PreviewCommand --> repository
    ApplyCommand --> repository
    ApplyCommand --> store
    ExportCommand --> Engine
    ExportCommand --> repository
    SourceCommands --> repository
    SourceCommands --> store
    Watcher --> Engine
    Watcher --> repository
```

Arrows point from the user of a type to the type. Nothing points back at the runner or the
commands except the two entry points, and the watcher has no arrow to either.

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
	Write(c *catalog.Catalog, version string) ([]byte, []Warning, error) // ErrUnsupported if read-only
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

func (f Format) Write(c *catalog.Catalog, version string) ([]byte, []format.Warning, error) {
	spec, warnings := fromCatalog(c) // skipped requests: same method and path, or a method OpenAPI can't describe
	data, err := v3.Encode(spec, version)
	return data, warnings, err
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
	ID            OperationID // "GET /users/{id}"
	Method        string
	Path          string
	OperationName string // the spec's operationId
	Summary       string
	Tags          []string
	Parameters    []Parameter
	Body          *Body
	Security      []string
	Servers       []Server // the operation's, its path's, or the spec's: specs merged from a folder keep their own
	Deprecated    bool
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

func (e *Engine) Write(c *catalog.Catalog, formatName, version string) ([]byte, []format.Warning, error) {
	f, ok := e.Formats.Lookup(formatName)
	if !ok {
		return nil, nil, fmt.Errorf("unknown format %q", formatName)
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

## Commands

The commands are the only way in, for the frontend and for MCP. Each one runs in a
transaction: read-only ones without the writer lock, write ones with it.

| Command | Input → output | Kind | Notes |
|---|---|---|---|
| `import.preview` | `project_id` + `source` or `source_id` → `catalog`, `warnings`, `review` | read-only | reads the source (file, folder or URL); three-way review for a saved source |
| `import.apply` | `project_id`, `catalog`, `source_id?`, `source?`, `picks?`, `auto_sync` → counts, `source_id` | write | backup first; not undoable, like today's import |
| `import.export` | `project_id`, `format`, `version`, `file_path` → counts | read-only | writes the file, like `response.save_to_file` |
| `import.source.list` | `project_id` → sources: kind, location (redacted), `has_auth`, `auto_sync`, collections | read-only | |
| `import.source.update` | `source_id`, `auto_sync` and/or location or auth | write | |
| `import.source.remove` | `source_id` → clears links, deletes the source; requests stay | write | |

`import.apply` takes the catalog `import.preview` returned, unchanged: what the user reviewed
is what gets applied, and a URL is read once.

```go
package importer

// One engine for the package; it holds no state besides its formats.
var engine = importengine.New()
```

### `import.preview`

```go
type Preview struct{ tx *sql.Tx }

func NewPreview(tx *sql.Tx) commands.Command { return &Preview{tx: tx} }

// Read-only, so the runner gives it no writer lock: reading a URL here blocks
// no other command, as with request.send.
func (Preview) Info() commands.Info {
	return commands.Info{FunctionID: "import.preview", Label: "Preview import", ReadOnly: true}
}

type previewInput struct {
	ProjectID int64          `json:"project_id"`
	Source    *source.Config `json:"source,omitempty"`    // a new source
	SourceID  int64          `json:"source_id,omitempty"` // or a saved one: three-way review
}

type PreviewResult struct {
	Catalog  *catalog.Catalog `json:"catalog"` // passed back to import.apply as it is
	Warnings []format.Warning `json:"warnings"`
	Review   Review           `json:"review"`
}

func (c Preview) Run(raw json.RawMessage) (any, error) {
	var in previewInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	src, err := openSource(c.tx, in.Source, in.SourceID)
	if err != nil {
		return nil, err
	}
	incoming, warnings, err := engine.Read(context.Background(), src)
	if err != nil {
		return nil, err
	}
	mine, err := repository.LinkedCatalog(c.tx, in.ProjectID, in.SourceID)
	if err != nil {
		return nil, err
	}
	base, err := repository.Snapshot(c.tx, in.SourceID) // empty for a new source
	if err != nil {
		return nil, err
	}
	changes := diff.Three(base.DiffTree(), incoming.DiffTree(), mine.DiffTree())
	return PreviewResult{Catalog: incoming, Warnings: warnings, Review: review(changes)}, nil
}

// openSource turns a new source's config, or a saved source, into an engine
// source. Secrets are resolved here and never leave the command.
func openSource(q repository.Querier, cfg *source.Config, sourceID int64) (source.Source, error) {
	if sourceID != 0 {
		saved, err := repository.ImportSource(q, sourceID, repository.Decrypt)
		if err != nil {
			return nil, err
		}
		return saved.Config.Open(saved.Secret)
	}
	if cfg == nil {
		return nil, errors.New("source or source_id is required")
	}
	return cfg.Open(func(name string) (string, error) { return repository.SecretValue(q, name) })
}
```

### `import.apply`

```go
type Apply struct{ tx *sql.Tx }

func NewApply(tx *sql.Tx) commands.Command { return &Apply{tx: tx} }

func (Apply) Info() commands.Info {
	return commands.Info{FunctionID: "import.apply", Label: "Import"}
}

type applyInput struct {
	ProjectID int64            `json:"project_id"`
	Catalog   *catalog.Catalog `json:"catalog"` // from import.preview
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
	mine, err := repository.LinkedCatalog(c.tx, in.ProjectID, in.SourceID)
	if err != nil {
		return nil, err
	}
	base, err := repository.Snapshot(c.tx, in.SourceID)
	if err != nil {
		return nil, err
	}

	// Picks are checked against a review made here, so a project that
	// changed since the preview is handled as it is now.
	changes := diff.Three(base.DiffTree(), in.Catalog.DiffTree(), mine.DiffTree())
	plan := planFrom(changes, in.Catalog, in.Picks)

	db := store{c.tx}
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

### `import.export`

```go
type Export struct{ tx *sql.Tx }

func NewExport(tx *sql.Tx) commands.Command { return &Export{tx: tx} }

func (Export) Info() commands.Info {
	return commands.Info{FunctionID: "import.export", Label: "Export", ReadOnly: true}
}

type exportInput struct {
	ProjectID int64  `json:"project_id"`
	Format    string `json:"format"`  // "openapi"
	Version   string `json:"version"` // "3.0", "3.1"
	FilePath  string `json:"file_path"`
}

func (c Export) Run(raw json.RawMessage) (any, error) {
	var in exportInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	cat, err := repository.ProjectCatalog(c.tx, in.ProjectID)
	if err != nil {
		return nil, err
	}
	data, warnings, err := engine.Write(cat, in.Format, in.Version)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(in.FilePath, data, 0o644); err != nil {
		return nil, fmt.Errorf("writing the file: %w", err)
	}
	return ExportResult{Requests: cat.Count(), Warnings: warnings}, nil
}
```

### Reads in `repository`

```go
// SavedSource is an import source as stored, with its secret resolved when
// asked for with Decrypt.
type SavedSource struct {
	ID       int64
	Project  int64
	Format   string
	Config   source.Config
	AutoSync bool
	Snapshot *catalog.Catalog
	Secret   func(name string) (string, error)
}

func ImportSources(q Querier, projectID int64) ([]SavedSource, error)
func ImportSource(q Querier, id int64, secrets Secrets) (SavedSource, error)
func Snapshot(q Querier, sourceID int64) (*catalog.Catalog, error)        // empty when sourceID is 0
func LinkedCatalog(q Querier, projectID, sourceID int64) (*catalog.Catalog, error)
func ProjectCatalog(q Querier, projectID int64) (*catalog.Catalog, error)
func SecretValue(q Querier, name string) (string, error)
```

`repository` already reads models for commands (`requests.go`, `environments.go`); these join
them. It imports `catalog` and `source` from the engine, which import nothing from the app.

### Command input and output

```jsonc
// import.preview, new source
{ "project_id": 1, "source": { "kind": "folder", "path": "/specs" } }

// import.preview, saved source
{ "project_id": 1, "source_id": 4 }

// result
{ "catalog": { "title": "Pets API", "folders": [ … ] },
  "warnings": [{ "document": "notes.json", "message": "not an OpenAPI or Swagger document" }],
  "review": { "collections": [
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
        { "item_id": "GET /pets/search", "status": "removed" } ] } ] } }

// import.apply: the catalog from the preview, as it came
{ "project_id": 1, "source_id": 4, "catalog": { … },
  "picks": [ { "item_id": "DELETE /pets/{id}" },
             { "item_id": "POST /pets", "fields": ["body"] } ],
  "auto_sync": true }
→ { "source_id": 4, "collections_created": 0, "requests_created": 1, "requests_updated": 1 }
```

## Sync watcher

Background work, started by `main` like the self-update watcher. It never runs a command:
it reads through the repository, checks with the engine, and tells the frontend by event.
The review the user opens from the badge is `import.preview` with the `source_id`.

```go
package importsync

// Watcher checks auto-sync sources at start-up, on window focus and on a timer.
type Watcher struct {
	db     *sql.DB
	engine *importengine.Engine
	emit   func(Status) // a Wails event: "import:sync"
}

type Status struct {
	SourceID int64  `json:"source_id"`
	Changes  int    `json:"changes"`
	Error    string `json:"error,omitempty"`
}

func (w *Watcher) checkAll(ctx context.Context) {
	sources, err := repository.ImportSources(w.db, 0) // every project, auto_sync on
	if err != nil {
		return
	}
	for _, s := range sources {
		if s.AutoSync && w.due(s) {
			w.emit(w.checkOne(ctx, s.ID))
		}
	}
}

func (w *Watcher) checkOne(ctx context.Context, id int64) Status {
	saved, err := repository.ImportSource(w.db, id, repository.Decrypt)
	if err != nil {
		return Status{SourceID: id, Error: err.Error()}
	}
	src, err := saved.Config.Open(saved.Secret)
	if err != nil {
		return Status{SourceID: id, Error: err.Error()}
	}
	incoming, _, err := w.engine.Read(ctx, src)
	if err != nil {
		return Status{SourceID: id, Error: err.Error()}
	}
	changes := diff.Two(saved.Snapshot.DiffTree(), incoming.DiffTree())
	return Status{SourceID: id, Changes: countChanged(changes)}
}
```

Local sources are due every 30 s, URL sources every 5 min; "Sync now" in the context menu asks
the watcher for one source straight away. Results live in the watcher's memory and are worked
out again after a restart.

## Flows

### Import

```mermaid
sequenceDiagram
    actor U as User
    box Frontend
        participant UI as Import / review dialog
    end
    box Backend
        participant CS as CommandService
        participant RUN as Runner
        participant P as import.preview
        participant A as import.apply
        participant E as Engine
        participant REPO as repository
        participant DB as SQLite
    end
    participant X as File, folder or URL

    U->>UI: choose file, folder or URL, Keep in sync off
    UI->>CS: Execute import.preview via binding
    CS->>RUN: Run
    RUN->>P: Run, read-only transaction, no writer lock
    opt saved source
        P->>REPO: ImportSource with Decrypt
        REPO->>DB: read source and secret
    end
    P->>E: Read(source)
    E->>X: Source.Read
    X-->>E: Documents
    E->>E: Registry: Detect, Format.Read
    E-->>P: Catalog, warnings
    P->>REPO: LinkedCatalog, Snapshot
    REPO->>DB: read
    P->>P: diff.Three
    P-->>CS: catalog, warnings, review
    CS-->>UI: result
    UI->>U: review dialog
    U->>UI: picks
    UI->>CS: Execute import.apply with the catalog and picks via binding
    CS->>RUN: Run
    RUN->>DB: backup
    RUN->>A: Run, write transaction
    A->>REPO: LinkedCatalog, Snapshot
    A->>A: diff.Three, plan from picks
    A->>DB: insert and update requests, links, source, snapshot
    A-->>CS: counts, source_id
    CS-->>UI: result
```

### Sync

```mermaid
sequenceDiagram
    box Backend
        participant W as SyncWatcher
        participant REPO as repository
        participant DB as SQLite
        participant E as Engine
    end
    participant X as File, folder or URL
    box Frontend
        participant SB as Sidebar
    end

    loop start-up, window focus, every 30 s local or 5 min URL
        W->>REPO: ImportSources
        REPO->>DB: read
        W->>REPO: ImportSource with Decrypt
        REPO->>DB: config, secret, snapshot
        W->>E: Read(source)
        E->>X: Source.Read
        X-->>E: Documents
        E-->>W: Catalog
        W->>W: diff.Two(snapshot, catalog)
        alt changes
            W-)SB: event import:sync, K changes
        else error
            W-)SB: event import:sync, error message
        end
    end
    SB->>SB: badge on the source's collections
    Note over SB,W: clicking the badge runs the Import flow with source_id
```

### Export

```mermaid
sequenceDiagram
    actor U as User
    box Frontend
        participant UI as Export dialog
    end
    box Backend
        participant CS as CommandService
        participant RUN as Runner
        participant X as import.export
        participant REPO as repository
        participant DB as SQLite
        participant E as Engine
    end
    participant F as File

    U->>UI: format, version, file
    UI->>CS: Execute import.export via binding
    CS->>RUN: Run
    RUN->>X: Run, read-only transaction
    X->>REPO: ProjectCatalog
    REPO->>DB: read requests
    X->>E: Write(catalog, format, version)
    E-->>X: bytes
    X->>F: write file
    X-->>CS: counts
    CS-->>UI: result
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
        PRE["runner: import.preview"]
        A{which tool?}
        APL["runner: import.apply<br/>with the previewed catalog"]
        N[refused]
        N2["refused: use the _url tool"]
        N3["refused: auth is set in SnapRQ only"]
        RES[review returned to the client]
    end

    subgraph frontend["Frontend: Angular"]
        APP["approval prompt<br/>(content class)"]
    end

    T --> P
    P -- no --> N
    P -- yes --> K
    K -- "url, from preview_import or import_collection" --> N2
    K -- "auth given" --> N3
    K -- "file, folder, saved source_id" --> PRE
    K -- "url via a _url tool" --> PRE
    PRE --> A
    A -- "preview tool" --> RES
    A -- "import tool" --> APP
    APP -- approved --> APL
    APP -- declined --> N
```

## MCP

Today read, organize and content tools are on by default (content tools ask the user on every
call); external, sensitive and destructive tools are off.

| MCP tool | Commands | Risk | Default | Can do |
|---|---|---|---|---|
| `list_import_sources` | `import.source.list` | read | on | see saved sources and whether they auto-sync |
| `preview_import` | `import.preview` | read | on | preview a local file or folder, or a saved source by `source_id` |
| `import_collection` | `import.preview`, then `import.apply` | content (asks each call) | on | import from a file, folder or saved source; set `auto_sync` |
| `set_import_auto_sync` | `import.source.update` (only `auto_sync`) | organize | on | turn syncing on or off |
| `unlink_import_source` | `import.source.remove` | organize | on | stop syncing; requests stay |
| `preview_import_url`, `import_collection_url` | the same, URL without auth | external | off | fetch a public document from a URL the client gives |

Never available to MCP:

- **attaching or changing auth on a source** — a client could point a source at its own server
  and receive a vault token. Saved sources with auth can still be previewed and imported by
  `source_id`: the token only goes to the URL the user set;
- **changing a saved source's location**;
- **`import.export`**, which writes a file (added to `NeverExposed`).

`import_collection` replaces `import_openapi` and moves from organize to content: with picks it
can overwrite what existing requests send. `preview_import` on a file that isn't a supported
format returns an error without the file's contents. Request values in results go through MCP's
existing secret masking.

The tools follow the existing custom-tool shape: check the input, then run commands.

```go
func importCollection(s *Server, in importCollectionInput) (any, error) {
	if in.Source != nil && in.Source.Kind == "url" {
		return nil, errors.New("URLs need the import_collection_url tool")
	}
	if in.Source != nil && in.Source.Auth != nil {
		return nil, errors.New("authentication can only be set in SnapRQ")
	}
	out, err := s.run("import.preview", previewInput{
		ProjectID: in.ProjectID, Source: in.Source, SourceID: in.SourceID,
	})
	if err != nil {
		return nil, err
	}
	prev := out.(importer.PreviewResult)
	return s.run("import.apply", applyInput{
		ProjectID: in.ProjectID, Catalog: prev.Catalog, SourceID: in.SourceID,
		Source: in.Source, Picks: in.Picks, AutoSync: in.AutoSync,
	})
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

## UI

- **Import dialog:** source choice at the top — file, folder or URL (with an optional header
  and a secret from the vault) — and **Keep in sync**, off by default. Then the review.
- **Review dialog:** renders `diff.Change`s generically: path and label per item, a row per
  field, `Lines` in the existing line diff. Statuses: added (ticked), changed (ticked),
  conflict (unticked, base / mine / theirs shown), removed (information only), unchanged
  (folded). It keeps the previewed catalog and sends it back with the picks.
- **Sidebar:** a synced collection shows a sync icon; a badge with the number of changes when
  the watcher reports them; a warning icon with the error as tooltip when a check fails.
- **Collection context menu:** Review changes, Sync now, Sync settings…, Stop syncing.
- **Settings:** an Import sources section listing each source, its last check and error.
- **Export:** format and version choice (OpenAPI 3.0 or 3.1).

## Security

- A source config never holds a secret's value, only its name. `import.preview` and the
  watcher resolve it just before reading; it is never logged or returned.
- Only the user can attach auth to a source (UI). MCP can't set or change auth or a location.
- External `$ref`s stay off: a document must not make the app read other files or URLs.
- `Remote` has a size limit and timeout; errors redact query strings and user info.
- Go's HTTP client drops the `Authorization` header on redirects to another host.

## Steps

1. **Engine:** `diff`, `catalog`, `source`, `format` with the OpenAPI format (2.0, 3.0, 3.1
   decode; 3.0 / 3.1 encode), the facade. Self-contained; built and vetted.
2. **Commands and UI:** `import.preview`, `import.apply`, `import.export`, the repository
   reads, the import dialog on top of them, export through the engine. The old
   `backend/commands/openapi` and its tests are deleted.
3. **Sync:** `import_sources`, request links, `auto_sync` on import, `import.source.*`, the
   watcher, the badge, the three-way review, the context menu and the Settings section.
4. **MCP:** the tools above; `import_openapi` replaced by `import_collection`.
5. **Postman** (later): `format/postman` and its registration.

## As built

Decisions made while implementing, where they differ from or add to the plan above:

- **The token is stored with its source**, encrypted by the vault in `import_sources.auth_token`,
  not looked up by a vault item's name. `AuthConfig` is header, scheme and token; the token is
  only ever in memory (`Config.WithoutToken` is what the config column holds) and never returned.
- **Every import saves its source.** `auto_sync` only decides whether the watcher checks it.
  Importing again from the same place (`Config.Key`: the path or URL) finds that source, so the
  review is three-way and linked requests are updated rather than duplicated.
- **Requests are matched by link only** (`import_source_id`, `import_item_id`). Requests imported
  before this change are not adopted.
- **Unticked changes are dismissed:** applying saves what was reviewed as the snapshot, so a
  change left unticked shows again only when the source changes it again.
- **Catalogs are compared as SnapRQ stores them.** `backend/importmap` maps catalog ⇄ request
  columns; incoming catalogs go through it before diffing (SnapRQ has one form type and no
  "no body" type), and auth and variables, which requests don't store, are dropped.
- **The watcher** ticks every 10 s and checks local sources every 30 s and URL sources every
  5 min. "Check source now" and a finished import call `importsync.Service.CheckNow`, the
  window's one binding to it. There is no window-focus trigger yet.
- **Not built:** the Settings list of sources (the collection context menu covers review, check,
  keep in sync and unlink), Postman.

## Open questions

- **External `$ref`s** inside the source's own folder or URL directory.
- **Security schemes → auth.** The model carries them; whether import turns them into headers
  with `{{variables}}`.
- **Server variables** (`{env}` in a server URL) → environment variables?
