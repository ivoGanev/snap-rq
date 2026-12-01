// Reads for imports: saved sources (the token is opened only when asked for
// with Decrypt), the requests linked to a source, and a project's requests
// with their collection and group, for export.

package repository

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"snap-rq/backend/importengine/catalog"
	"snap-rq/backend/importengine/source"
	"snap-rq/backend/models"
	"snap-rq/backend/secrets"
)

// ImportSource is a saved import source. Config.Auth.Token is filled only
// when loaded with Decrypt.
type ImportSource struct {
	ID        int64
	ProjectID int64
	Format    string
	Config    source.Config
	HasAuth   bool
	AutoSync  bool
	Snapshot  *catalog.Catalog // never nil; empty before the first import
	UpdatedAt int64
}

// ImportedRequest is a project request with the collection, group and
// import link it has.
type ImportedRequest struct {
	Request        models.HttpRequest
	CollectionName string
	GroupName      string
	SourceID       int64
	ItemID         catalog.ItemID
}

type Imports struct{ q Querier }

func NewImports(q Querier) Imports { return Imports{q: q} }

const importSourceColumns = `id, project_id, format, config, auth_token, auto_sync, snapshot, updated_at`

// Sources lists a project's sources; projectID 0 lists every project's.
func (r Imports) Sources(projectID int64) ([]ImportSource, error) {
	query := `SELECT ` + importSourceColumns + ` FROM import_sources`
	var args []any
	if projectID != 0 {
		query += ` WHERE project_id = ?`
		args = append(args, projectID)
	}
	rows, err := r.q.Query(query+` ORDER BY id`, args...)
	if err != nil {
		return nil, fmt.Errorf("loading import sources: %w", err)
	}
	defer rows.Close()
	var out []ImportSource
	for rows.Next() {
		s, _, err := scanImportSource(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// Source loads one source. With Decrypt its auth token is opened.
func (r Imports) Source(id int64, sec Secrets) (ImportSource, error) {
	row := r.q.QueryRow(`SELECT `+importSourceColumns+` FROM import_sources WHERE id = ?`, id)
	s, token, err := scanImportSource(row)
	if errors.Is(err, sql.ErrNoRows) {
		return ImportSource{}, fmt.Errorf("import source %d not found", id)
	}
	if err != nil {
		return ImportSource{}, err
	}
	if sec == Decrypt && token != "" && s.Config.Auth != nil {
		plain, err := secrets.Default().Decrypt(r.q, token)
		if err != nil {
			return ImportSource{}, fmt.Errorf("opening the source's token: %w", err)
		}
		s.Config.Auth.Token = plain
	}
	return s, nil
}

// SourceAt finds a project's source reading the same place, or 0.
func (r Imports) SourceAt(projectID int64, key string) (int64, error) {
	var id int64
	err := r.q.QueryRow(`SELECT id FROM import_sources WHERE project_id = ? AND location_key = ?`, projectID, key).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

type scanner interface{ Scan(dest ...any) error }

func scanImportSource(row scanner) (ImportSource, string, error) {
	var s ImportSource
	var config, token, snapshot string
	if err := row.Scan(&s.ID, &s.ProjectID, &s.Format, &config, &token, &s.AutoSync, &snapshot, &s.UpdatedAt); err != nil {
		return ImportSource{}, "", err
	}
	if err := json.Unmarshal([]byte(config), &s.Config); err != nil {
		return ImportSource{}, "", fmt.Errorf("reading import source %d: %w", s.ID, err)
	}
	s.HasAuth = token != ""
	s.Snapshot = &catalog.Catalog{}
	if snapshot != "" {
		if err := json.Unmarshal([]byte(snapshot), s.Snapshot); err != nil {
			return ImportSource{}, "", fmt.Errorf("reading import source %d's snapshot: %w", s.ID, err)
		}
	}
	return s, token, nil
}

// LinkedRequests are the requests imported from a source.
func (r Imports) LinkedRequests(sourceID int64) ([]ImportedRequest, error) {
	if sourceID == 0 {
		return nil, nil
	}
	return r.requests(`hr.import_source_id = ?`, sourceID)
}

// ProjectRequests are every request in a project, in collection and user order.
func (r Imports) ProjectRequests(projectID int64) ([]ImportedRequest, error) {
	return r.requests(`c.project_id = ?`, projectID)
}

// CollectionIDs maps a project's lower-cased collection names to their ids.
func (r Imports) CollectionIDs(projectID int64) (map[string]int64, error) {
	rows, err := r.q.Query(`SELECT id, name FROM collections WHERE project_id = ? ORDER BY id`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		key := strings.ToLower(name)
		if _, taken := out[key]; !taken {
			out[key] = id
		}
	}
	return out, rows.Err()
}

// SourceCollections are the collections holding a source's requests.
func (r Imports) SourceCollections(sourceID int64) ([]int64, error) {
	rows, err := r.q.Query(`SELECT DISTINCT collection_id FROM http_requests WHERE import_source_id = ? ORDER BY collection_id`, sourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (r Imports) requests(where string, arg int64) ([]ImportedRequest, error) {
	rows, err := r.q.Query(`SELECT hr.id, hr.collection_id, c.project_id, hr.name, hr.url, hr.method,
		COALESCE(hr.body, ''), hr.body_type, COALESCE(hr.body_form, ''), COALESCE(hr.request_headers, ''),
		c.name, COALESCE(g.name, ''), COALESCE(hr.import_source_id, 0), COALESCE(hr.import_item_id, '')
		FROM http_requests hr
		JOIN collections c ON c.id = hr.collection_id
		LEFT JOIN request_groups g ON g.id = hr.group_id
		WHERE `+where+`
		ORDER BY c.id, hr.user_sort_order, hr.id`, arg)
	if err != nil {
		return nil, fmt.Errorf("loading requests: %w", err)
	}
	defer rows.Close()
	var out []ImportedRequest
	for rows.Next() {
		var ir ImportedRequest
		req := &ir.Request
		var itemID string
		if err := rows.Scan(&req.ID, &req.CollectionID, &req.ProjectID, &req.Name, &req.URL, &req.Method,
			&req.Body, &req.BodyType, &req.BodyForm, &req.RequestHeaders,
			&ir.CollectionName, &ir.GroupName, &ir.SourceID, &itemID); err != nil {
			return nil, err
		}
		ir.ItemID = catalog.ItemID(itemID)
		out = append(out, ir)
	}
	return out, rows.Err()
}
