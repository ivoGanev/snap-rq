// The saved-source commands: list (tokens are never returned), turn
// keep-in-sync on or off, and unlink (the requests stay; their links are
// cleared, so a later import from that place adds them as new).

package importer

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"snap-rq/backend/commands"
	"snap-rq/backend/repository"
)

// SourceInfo is a saved source as the UI and MCP see it: no token, and a URL
// without its query or user info.
type SourceInfo struct {
	ID            int64   `json:"id"`
	Format        string  `json:"format"`
	Kind          string  `json:"kind"`
	Location      string  `json:"location"`
	HasAuth       bool    `json:"has_auth"`
	AutoSync      bool    `json:"auto_sync"`
	CollectionIDs []int64 `json:"collection_ids"`
	UpdatedAt     int64   `json:"updated_at"`
}

type ListSources struct{ tx *sql.Tx }

func NewListSources(tx *sql.Tx) commands.Command { return &ListSources{tx: tx} }

func (ListSources) Info() commands.Info {
	return commands.Info{FunctionID: "import.source.list", Label: "List import sources", ReadOnly: true}
}

func (c ListSources) Run(raw json.RawMessage) (any, error) {
	var in struct {
		ProjectID int64 `json:"project_id"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	if in.ProjectID == 0 {
		return nil, errors.New("project_id is required")
	}
	imports := repository.NewImports(c.tx)
	sources, err := imports.Sources(in.ProjectID)
	if err != nil {
		return nil, err
	}
	out := make([]SourceInfo, 0, len(sources))
	for _, s := range sources {
		cols, err := imports.SourceCollections(s.ID)
		if err != nil {
			return nil, err
		}
		if cols == nil {
			cols = []int64{}
		}
		out = append(out, SourceInfo{
			ID: s.ID, Format: s.Format, Kind: s.Config.Kind, Location: s.Config.Location(),
			HasAuth: s.HasAuth, AutoSync: s.AutoSync, CollectionIDs: cols, UpdatedAt: s.UpdatedAt,
		})
	}
	return out, nil
}

// UpdateSource turns syncing on or off.
type UpdateSource struct{ tx *sql.Tx }

func NewUpdateSource(tx *sql.Tx) commands.Command { return &UpdateSource{tx: tx} }

func (UpdateSource) Info() commands.Info {
	return commands.Info{FunctionID: "import.source.update", Label: "Change import sync"}
}

func (c UpdateSource) Run(raw json.RawMessage) (any, error) {
	var in struct {
		SourceID int64 `json:"source_id"`
		AutoSync *bool `json:"auto_sync"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	if in.SourceID == 0 || in.AutoSync == nil {
		return nil, errors.New("source_id and auto_sync are required")
	}
	res, err := c.tx.Exec(`UPDATE import_sources SET auto_sync = ?, updated_at = ? WHERE id = ?`,
		*in.AutoSync, time.Now().Unix(), in.SourceID)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, errors.New("import source not found")
	}
	return map[string]any{"source_id": in.SourceID, "auto_sync": *in.AutoSync}, nil
}

// RemoveSource forgets a source: its requests stay, unlinked.
type RemoveSource struct{ tx *sql.Tx }

func NewRemoveSource(tx *sql.Tx) commands.Command { return &RemoveSource{tx: tx} }

func (RemoveSource) Info() commands.Info {
	return commands.Info{FunctionID: "import.source.remove", Label: "Unlink import source"}
}

func (c RemoveSource) Run(raw json.RawMessage) (any, error) {
	var in struct {
		SourceID int64 `json:"source_id"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	if in.SourceID == 0 {
		return nil, errors.New("source_id is required")
	}
	if _, err := c.tx.Exec(`UPDATE http_requests SET import_source_id = NULL, import_item_id = NULL WHERE import_source_id = ?`, in.SourceID); err != nil {
		return nil, err
	}
	if _, err := c.tx.Exec(`DELETE FROM import_sources WHERE id = ?`, in.SourceID); err != nil {
		return nil, err
	}
	return map[string]any{"source_id": in.SourceID}, nil
}
