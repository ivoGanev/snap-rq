package mcp

import (
	"errors"
	"fmt"
	"os"

	"snap-rq/backend/commands/importer"
	"snap-rq/backend/importengine/source"
)

type importPickInput struct {
	ItemID string   `json:"item_id" jsonschema:"the item_id of a request in the preview's review"`
	Fields []string `json:"fields,omitempty" jsonschema:"for a changed request, the fields to take; empty takes every field that differs"`
}

type previewImportInput struct {
	ProjectID int64  `json:"project_id" jsonschema:"id of the project to import into"`
	Path      string `json:"path,omitempty" jsonschema:"absolute path to a spec file, or a folder whose top-level .yaml, .yml and .json files are read"`
	SourceID  int64  `json:"source_id,omitempty" jsonschema:"a saved import source (from list_import_sources) instead of a path"`
}

type importCollectionInput struct {
	ProjectID int64              `json:"project_id" jsonschema:"id of the project to import into"`
	Path      string             `json:"path,omitempty" jsonschema:"absolute path to a spec file, or a folder whose top-level .yaml, .yml and .json files are read"`
	SourceID  int64              `json:"source_id,omitempty" jsonschema:"a saved import source (from list_import_sources) instead of a path"`
	Picks     *[]importPickInput `json:"picks,omitempty" jsonschema:"requests to bring in, by item_id from preview_import; left out adds every new request and changes nothing else"`
	AutoSync  *bool              `json:"auto_sync,omitempty" jsonschema:"keep checking the source for changes; left out keeps a saved source's setting (off for a new one)"`
}

type previewImportURLInput struct {
	ProjectID int64  `json:"project_id" jsonschema:"id of the project to import into"`
	URL       string `json:"url" jsonschema:"http or https address of a public spec"`
}

type importCollectionURLInput struct {
	ProjectID int64              `json:"project_id" jsonschema:"id of the project to import into"`
	URL       string             `json:"url" jsonschema:"http or https address of a public spec"`
	Picks     *[]importPickInput `json:"picks,omitempty" jsonschema:"requests to bring in, by item_id from preview_import_url; left out adds every new request"`
	AutoSync  *bool              `json:"auto_sync,omitempty" jsonschema:"keep checking the URL for changes"`
}

type sourceIDInput struct {
	SourceID int64 `json:"source_id" jsonschema:"id of the import source"`
}

type autoSyncInput struct {
	SourceID int64 `json:"source_id" jsonschema:"id of the import source"`
	AutoSync *bool `json:"auto_sync" jsonschema:"true to keep checking the source for changes"`
}

func init() {
	bindings = append(bindings,
		binding{"list_import_sources", addTool[projectInput]},
		binding{"preview_import", customTool(previewImport)},
		binding{"import_collection", customTool(importCollection)},
		binding{"set_import_auto_sync", addTool[autoSyncInput]},
		binding{"unlink_import_source", addTool[sourceIDInput]},
		binding{"preview_import_url", customTool(previewImportURL)},
		binding{"import_collection_url", customTool(importCollectionURL)},
	)
}

// localSource is a path as a source config. A client can't give auth or a
// URL here: those have their own tools, or are set in SnapRQ.
func localSource(path string) (*source.Config, error) {
	if path == "" {
		return nil, nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("%s can't be read", path)
	}
	kind := "file"
	if info.IsDir() {
		kind = "folder"
	}
	return &source.Config{Kind: kind, Path: path}, nil
}

func urlSource(raw string) *source.Config {
	return &source.Config{Kind: "url", URL: raw}
}

// mcpPreview is a preview without the catalog, which only import_collection
// needs and a client has no use for.
type mcpPreview struct {
	SourceID int64           `json:"source_id"`
	Format   string          `json:"format"`
	Warnings any             `json:"warnings"`
	Review   importer.Review `json:"review"`
}

func (s *Server) preview(projectID, sourceID int64, cfg *source.Config) (importer.PreviewResult, error) {
	if cfg == nil && sourceID == 0 {
		return importer.PreviewResult{}, errors.New("path or source_id is required")
	}
	out, err := s.run("import.preview", map[string]any{"project_id": projectID, "source_id": sourceID, "source": cfg})
	if err != nil {
		return importer.PreviewResult{}, err
	}
	prev, ok := out.(importer.PreviewResult)
	if !ok {
		return importer.PreviewResult{}, errors.New("unexpected preview result")
	}
	return prev, nil
}

func (s *Server) apply(projectID, sourceID int64, cfg *source.Config, prev importer.PreviewResult, picks *[]importPickInput, autoSync *bool) (any, error) {
	if sourceID == 0 {
		sourceID = prev.Review.SourceID
	}
	return s.run("import.apply", map[string]any{
		"project_id": projectID,
		"catalog":    prev.Catalog,
		"format":     prev.Format,
		"source_id":  sourceID,
		"source":     cfg,
		"picks":      picks,
		"auto_sync":  autoSync,
	})
}

func toMCPPreview(prev importer.PreviewResult) mcpPreview {
	return mcpPreview{SourceID: prev.Review.SourceID, Format: prev.Format, Warnings: prev.Warnings, Review: prev.Review}
}

func previewImport(s *Server, in previewImportInput) (any, error) {
	cfg, err := localSource(in.Path)
	if err != nil {
		return nil, err
	}
	prev, err := s.preview(in.ProjectID, in.SourceID, cfg)
	if err != nil {
		return nil, err
	}
	return toMCPPreview(prev), nil
}

func importCollection(s *Server, in importCollectionInput) (any, error) {
	cfg, err := localSource(in.Path)
	if err != nil {
		return nil, err
	}
	prev, err := s.preview(in.ProjectID, in.SourceID, cfg)
	if err != nil {
		return nil, err
	}
	return s.apply(in.ProjectID, in.SourceID, cfg, prev, in.Picks, in.AutoSync)
}

func previewImportURL(s *Server, in previewImportURLInput) (any, error) {
	prev, err := s.preview(in.ProjectID, 0, urlSource(in.URL))
	if err != nil {
		return nil, err
	}
	return toMCPPreview(prev), nil
}

func importCollectionURL(s *Server, in importCollectionURLInput) (any, error) {
	cfg := urlSource(in.URL)
	prev, err := s.preview(in.ProjectID, 0, cfg)
	if err != nil {
		return nil, err
	}
	return s.apply(in.ProjectID, 0, cfg, prev, in.Picks, in.AutoSync)
}
