package importer

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"

	"snap-rq/backend/commands"
	"snap-rq/backend/importengine/catalog"
	"snap-rq/backend/importengine/format"
	"snap-rq/backend/importmap"
	"snap-rq/backend/repository"
)

type Export struct{ tx *sql.Tx }

func NewExport(tx *sql.Tx) commands.Command { return &Export{tx: tx} }

func (Export) Info() commands.Info {
	return commands.Info{FunctionID: "import.export", Label: "Export", ReadOnly: true}
}

type exportInput struct {
	ProjectID int64  `json:"project_id"`
	Format    string `json:"format"`  // "openapi" when left out
	Version   string `json:"version"` // "3.0" or "3.1"
	FilePath  string `json:"file_path"`
	Title     string `json:"title"`
}

type ExportResult struct {
	RequestsExported int              `json:"requests_exported"`
	Warnings         []format.Warning `json:"warnings"`
}

func (c Export) Run(raw json.RawMessage) (any, error) {
	var in exportInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	if in.ProjectID == 0 {
		return nil, errors.New("project_id is required")
	}
	if in.FilePath == "" {
		return nil, errors.New("file_path is required")
	}
	if in.Format == "" {
		in.Format = "openapi"
	}
	cat, err := projectCatalog(repository.NewImports(c.tx), in.ProjectID, in.Title)
	if err != nil {
		return nil, err
	}
	data, warnings, err := engine.Write(cat, in.Format, in.Version)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(in.FilePath, append(data, '\n'), 0o644); err != nil {
		return nil, fmt.Errorf("writing the file: %w", err)
	}
	if warnings == nil {
		warnings = []format.Warning{}
	}
	return ExportResult{RequestsExported: cat.Count() - len(warnings), Warnings: warnings}, nil
}

// projectCatalog is the project as a catalog: a folder per collection, a
// subfolder per request group.
func projectCatalog(imports repository.Imports, projectID int64, title string) (*catalog.Catalog, error) {
	rows, err := imports.ProjectRequests(projectID)
	if err != nil {
		return nil, err
	}
	c := &catalog.Catalog{Title: title}
	for _, row := range rows {
		id := row.ItemID
		if id == "" {
			id = catalog.ItemID("request:" + strconv.FormatInt(row.Request.ID, 10))
		}
		path := []string{row.CollectionName}
		if row.GroupName != "" {
			path = append(path, row.GroupName)
		}
		f := folderAt(&c.Folders, path)
		f.Requests = append(f.Requests, importmap.FromRequest(row.Request, id))
	}
	return c, nil
}
