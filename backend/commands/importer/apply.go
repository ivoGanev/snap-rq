// import.apply, step by step: find or create the source; compare again (the
// project may have changed since the preview); save the source and the
// snapshot, so unticked changes are dismissed until the spec changes them
// again; then for each ticked request, add it (creating its collection if
// needed) or take the changed fields into the user's request. Removed requests
// are never deleted.
//
// A backup is taken first; it can't be undone.

package importer

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"snap-rq/backend/backup"
	"snap-rq/backend/commands"
	"snap-rq/backend/importengine/catalog"
	"snap-rq/backend/importengine/diff"
	"snap-rq/backend/importengine/source"
	"snap-rq/backend/importmap"
	"snap-rq/backend/models"
	"snap-rq/backend/repository"
	"snap-rq/backend/secrets"
)

type Apply struct{ tx *sql.Tx }

func NewApply(tx *sql.Tx) commands.Command { return &Apply{tx: tx} }

func (Apply) Info() commands.Info {
	return commands.Info{FunctionID: "import.apply", Label: "Import"}
}

type applyInput struct {
	ProjectID int64            `json:"project_id"`
	Catalog   *catalog.Catalog `json:"catalog"` // from import.preview
	Format    string           `json:"format"`
	SourceID  int64            `json:"source_id,omitempty"`
	Source    *source.Config   `json:"source,omitempty"`
	// Picks left out adds every new request and changes nothing else.
	Picks    *[]Pick `json:"picks,omitempty"`
	AutoSync *bool   `json:"auto_sync,omitempty"` // left out keeps a saved source's setting
}

// Pick is one request to bring in. For a changed request, Fields narrows
// which fields to take from the source; empty takes every field that differs.
type Pick struct {
	ItemID catalog.ItemID `json:"item_id"`
	Fields []string       `json:"fields,omitempty"`
}

type ApplyResult struct {
	SourceID           int64 `json:"source_id"`
	CollectionsCreated int   `json:"collections_created"`
	RequestsCreated    int   `json:"requests_created"`
	RequestsUpdated    int   `json:"requests_updated"`
}

func (c Apply) Run(raw json.RawMessage) (any, error) {
	var in applyInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	if in.ProjectID == 0 {
		return nil, errors.New("project_id is required")
	}
	if in.Catalog == nil {
		return nil, errors.New("catalog is required: run import.preview first")
	}
	imports := repository.NewImports(c.tx)
	db := store{tx: c.tx}

	cfg, sourceID, err := resolveSource(imports, in.ProjectID, in.Source, in.SourceID)
	if err != nil {
		return nil, err
	}
	// Picks are checked against a comparison made here, so a project that
	// changed since the preview is handled as it is now.
	cmp, err := compare(imports, sourceID, in.Catalog)
	if err != nil {
		return nil, err
	}
	if sourceID, err = db.saveSource(in.ProjectID, sourceID, in.Format, cfg, in.AutoSync, cmp.theirs); err != nil {
		return nil, err
	}

	picks := map[catalog.ItemID][]string{}
	if in.Picks == nil {
		for _, ch := range cmp.changes {
			if ch.Kind == "request" && ch.Status == diff.Added {
				picks[catalog.ItemID(ch.Path[len(ch.Path)-1])] = nil
			}
		}
	} else {
		for _, p := range *in.Picks {
			picks[p.ItemID] = p.Fields
		}
	}

	collections, err := repository.NewImports(c.tx).CollectionIDs(in.ProjectID)
	if err != nil {
		return nil, err
	}
	res := ApplyResult{SourceID: sourceID}
	for _, ch := range cmp.changes {
		if ch.Kind != "request" {
			continue
		}
		id := catalog.ItemID(ch.Path[len(ch.Path)-1])
		fields, picked := picks[id]
		if !picked {
			continue
		}
		switch ch.Status {
		case diff.Added:
			r, folders, ok := cmp.theirs.Find(id)
			if !ok {
				continue
			}
			created, err := db.insert(in.ProjectID, sourceID, collections, folders, r)
			if err != nil {
				return nil, err
			}
			res.RequestsCreated++
			if created {
				res.CollectionsCreated++
			}
		case diff.Changed, diff.Conflict:
			row, ok := cmp.linked[id]
			theirs, _, found := cmp.theirs.Find(id)
			if !ok || !found {
				continue
			}
			if len(fields) == 0 {
				for _, f := range ch.Fields {
					fields = append(fields, f.Field)
				}
			}
			merged := catalog.Take(importmap.FromRequest(row.Request, id), theirs, fields)
			if err := db.update(row.Request.ID, merged); err != nil {
				return nil, err
			}
			res.RequestsUpdated++
		}
	}
	return res, nil
}

// BackupBefore: an import can't be undone and can change many requests.
func (c Apply) BackupBefore(raw json.RawMessage) (commands.BackupNeed, bool, error) {
	var in applyInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return commands.BackupNeed{}, false, err
	}
	title := "a collection"
	if in.Catalog != nil && in.Catalog.Title != "" {
		title = in.Catalog.Title
	}
	return commands.BackupNeed{
		Trigger: string(backup.TriggerOpenAPIImport),
		Reason:  "before Import " + title,
	}, true, nil
}

// store holds the import's writes.
type store struct{ tx *sql.Tx }

// saveSource creates or updates the source row and its snapshot. The token
// is stored encrypted, apart from the config.
func (s store) saveSource(projectID, sourceID int64, formatName string, cfg source.Config, autoSync *bool, snapshot *catalog.Catalog) (int64, error) {
	conf, err := json.Marshal(cfg.WithoutToken())
	if err != nil {
		return 0, err
	}
	snap, err := json.Marshal(snapshot)
	if err != nil {
		return 0, err
	}
	now := time.Now().Unix()
	if formatName == "" {
		formatName = "openapi"
	}
	if sourceID == 0 {
		token, err := s.encrypt(cfg)
		if err != nil {
			return 0, err
		}
		auto := autoSync != nil && *autoSync
		res, err := s.tx.Exec(`INSERT INTO import_sources
			(project_id, format, location_key, config, auth_token, auto_sync, snapshot, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			projectID, formatName, cfg.Key(), string(conf), token, auto, string(snap), now, now)
		if err != nil {
			return 0, fmt.Errorf("saving the import source: %w", err)
		}
		return res.LastInsertId()
	}

	if _, err := s.tx.Exec(`UPDATE import_sources SET format = ?, location_key = ?, config = ?, snapshot = ?, updated_at = ? WHERE id = ?`,
		formatName, cfg.Key(), string(conf), string(snap), now, sourceID); err != nil {
		return 0, fmt.Errorf("saving the import source: %w", err)
	}
	if autoSync != nil {
		if _, err := s.tx.Exec(`UPDATE import_sources SET auto_sync = ? WHERE id = ?`, *autoSync, sourceID); err != nil {
			return 0, err
		}
	}
	if cfg.Auth == nil {
		_, err = s.tx.Exec(`UPDATE import_sources SET auth_token = '' WHERE id = ?`, sourceID)
	} else if cfg.Auth.Token != "" {
		token, err := s.encrypt(cfg)
		if err != nil {
			return 0, err
		}
		_, err = s.tx.Exec(`UPDATE import_sources SET auth_token = ? WHERE id = ?`, token, sourceID)
		if err != nil {
			return 0, err
		}
	}
	return sourceID, err
}

func (s store) encrypt(cfg source.Config) (string, error) {
	if cfg.Auth == nil || cfg.Auth.Token == "" {
		return "", nil
	}
	return secrets.Default().Encrypt(s.tx, cfg.Auth.Token)
}

// insert adds a request where the source has it: the first folder is the
// collection (created when the project has none by that name), deeper
// folders a request group. It reports whether it created the collection.
func (s store) insert(projectID, sourceID int64, collections map[string]int64, folders []string, r catalog.Request) (bool, error) {
	name := "Imported"
	if len(folders) > 0 && strings.TrimSpace(folders[0]) != "" {
		name = folders[0]
	}
	created := false
	colID, ok := collections[strings.ToLower(name)]
	if !ok {
		var err error
		if colID, err = s.createCollection(projectID, name); err != nil {
			return false, err
		}
		collections[strings.ToLower(name)] = colID
		created = true
	}
	var groupID any
	if len(folders) > 1 {
		id, err := s.group(colID, strings.Join(folders[1:], " / "))
		if err != nil {
			return false, err
		}
		groupID = id
	}
	var next int
	if err := s.tx.QueryRow(`SELECT COALESCE(MAX(user_sort_order), -1) + 1 FROM http_requests WHERE collection_id = ?`, colID).Scan(&next); err != nil {
		return false, err
	}
	c := importmap.ToColumns(r)
	_, err := s.tx.Exec(`INSERT INTO http_requests
		(collection_id, name, url, method, body, body_type, body_form, request_headers, user_sort_order, group_id, import_source_id, import_item_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		colID, c.Name, c.URL, c.Method, c.Body, c.BodyType, c.BodyForm, c.Headers, next, groupID, sourceID, string(r.ID))
	return created, err
}

func (s store) update(requestID int64, r catalog.Request) error {
	c := importmap.ToColumns(r)
	_, err := s.tx.Exec(`UPDATE http_requests
		SET name = ?, url = ?, method = ?, body = ?, body_type = ?, body_form = ?, request_headers = ?
		WHERE id = ?`,
		c.Name, c.URL, c.Method, c.Body, c.BodyType, c.BodyForm, c.Headers, requestID)
	return err
}

// createCollection mirrors collection.create: a row plus its default appearance.
func (s store) createCollection(projectID int64, name string) (int64, error) {
	res, err := s.tx.Exec(`INSERT INTO collections (project_id, name) VALUES (?, ?)`, projectID, name)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	app := models.DefaultCollectionAppearance()
	_, err = s.tx.Exec(`INSERT INTO collection_appearances (collection_id, appearance_type, appearance_value) VALUES (?, ?, ?)`,
		id, app.AppearanceType, app.AppearanceValue)
	return id, err
}

// group finds or creates a request group by name in a collection.
func (s store) group(collectionID int64, name string) (int64, error) {
	var id int64
	err := s.tx.QueryRow(`SELECT id FROM request_groups WHERE collection_id = ? AND name = ?`, collectionID, name).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	res, err := s.tx.Exec(`INSERT INTO request_groups (collection_id, name, sort_order)
		VALUES (?, ?, (SELECT COALESCE(MAX(sort_order), -1) + 1 FROM request_groups WHERE collection_id = ?))`,
		collectionID, name, collectionID)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}
