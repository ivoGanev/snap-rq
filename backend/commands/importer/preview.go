// import.preview reads the source (a file, folder or URL), turns it into
// requests with the engine, and compares them with the last import and with
// the user's linked requests. It returns the requests it read, which
// import.apply gets back unchanged, and the review. It changes nothing.
//
// It is read-only, so the runner gives it no writer lock while it downloads. A
// path or URL imported from before is matched to that saved source.

package importer

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"snap-rq/backend/commands"
	"snap-rq/backend/importengine/catalog"
	"snap-rq/backend/importengine/format"
	"snap-rq/backend/importengine/source"
	"snap-rq/backend/repository"
)

type Preview struct{ tx *sql.Tx }

func NewPreview(tx *sql.Tx) commands.Command { return &Preview{tx: tx} }

// Read-only, so the runner gives it no writer lock: reading a URL here blocks
// no other command, as with request.send.
func (Preview) Info() commands.Info {
	return commands.Info{FunctionID: "import.preview", Label: "Preview import", ReadOnly: true}
}

type previewInput struct {
	ProjectID int64          `json:"project_id"`
	Source    *source.Config `json:"source,omitempty"`    // a new source, or one read again
	SourceID  int64          `json:"source_id,omitempty"` // a saved source
}

type PreviewResult struct {
	Catalog  *catalog.Catalog `json:"catalog"` // passed back to import.apply as it is
	Format   string           `json:"format"`
	Warnings []format.Warning `json:"warnings"`
	Review   Review           `json:"review"`
}

func (c Preview) Run(raw json.RawMessage) (any, error) {
	var in previewInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	if in.ProjectID == 0 {
		return nil, errors.New("project_id is required")
	}
	imports := repository.NewImports(c.tx)
	cfg, sourceID, err := resolveSource(imports, in.ProjectID, in.Source, in.SourceID)
	if err != nil {
		return nil, err
	}
	src, err := cfg.Open()
	if err != nil {
		return nil, err
	}
	docs, err := src.Read(context.Background())
	if err != nil {
		return nil, err
	}
	incoming, warnings, err := engine.Formats.Read(docs)
	if err != nil {
		return nil, err
	}
	cmp, err := compare(imports, sourceID, incoming)
	if err != nil {
		return nil, err
	}
	names, err := imports.CollectionIDs(in.ProjectID)
	if err != nil {
		return nil, err
	}
	exists := map[string]bool{}
	for name := range names {
		exists[name] = true
	}
	if warnings == nil {
		warnings = []format.Warning{}
	}
	return PreviewResult{
		Catalog:  incoming,
		Format:   formatOf(docs),
		Warnings: warnings,
		Review:   cmp.review(sourceID, exists),
	}, nil
}

// resolveSource finds what to read: a saved source by id, or a config. A
// config that reads the same place as a saved source is that source, so
// importing from it again reviews against what was imported before. A token
// given with the config wins over the saved one.
func resolveSource(imports repository.Imports, projectID int64, cfg *source.Config, sourceID int64) (source.Config, int64, error) {
	if sourceID == 0 && cfg != nil {
		id, err := imports.SourceAt(projectID, cfg.Key())
		if err != nil {
			return source.Config{}, 0, err
		}
		sourceID = id
	}
	if sourceID == 0 {
		if cfg == nil {
			return source.Config{}, 0, errors.New("source or source_id is required")
		}
		return *cfg, 0, nil
	}
	saved, err := imports.Source(sourceID, repository.Decrypt)
	if err != nil {
		return source.Config{}, 0, err
	}
	if saved.ProjectID != projectID {
		return source.Config{}, 0, errors.New("the import source belongs to another project")
	}
	if cfg != nil && cfg.Auth != nil && cfg.Auth.Token != "" {
		return *cfg, sourceID, nil
	}
	return saved.Config, sourceID, nil
}

func formatOf(docs source.Documents) string {
	for _, f := range engine.Formats {
		if f.Detect(docs) {
			return f.Name()
		}
	}
	return ""
}
