package requests

import (
	"database/sql"
	"encoding/json"
	"errors"

	"snap-rq/backend/commands"
	"snap-rq/backend/models"
)

// duplicate.go — copy a request together with its script and favourite
// memberships. Undo deletes the copy; cascades remove the copies' links.

type Duplicate struct{ tx *sql.Tx }

func NewDuplicate(tx *sql.Tx) commands.Command { return &Duplicate{tx: tx} }

func (Duplicate) Info() commands.Info {
	return commands.Info{FunctionID: "request.duplicate", Label: "Duplicate Request"}
}

// Snapshot: nothing existed before the copy.
func (Duplicate) Snapshot(_ json.RawMessage) (any, error) { return nil, nil }

func (c Duplicate) Run(input json.RawMessage) (any, error) {
	var in struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return nil, err
	}
	if in.ID == 0 {
		return nil, errors.New("request id is required")
	}

	return duplicateRequest(c.tx, in.ID)
}

// duplicateRequest copies a request with its group, script and favourite
// memberships, to the end of its collection, as "<name> (copy)".
func duplicateRequest(tx *sql.Tx, id int64) (models.HttpRequest, error) {
	original, err := queryRequest(tx, id)
	if err != nil {
		return models.HttpRequest{}, err
	}
	order, err := nextSortOrder(tx, original.CollectionID)
	if err != nil {
		return models.HttpRequest{}, err
	}
	result, err := tx.Exec(`
		INSERT INTO http_requests (collection_id, name, url, method, body, body_type, body_form,
			request_headers, user_sort_order, user_color, group_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, (SELECT group_id FROM http_requests WHERE id = ?))`,
		original.CollectionID, original.Name+" (copy)", original.URL, original.Method,
		original.Body, original.BodyType, original.BodyForm, original.RequestHeaders, order, original.UserColor,
		original.ID,
	)
	if err != nil {
		return models.HttpRequest{}, err
	}
	newID, err := result.LastInsertId()
	if err != nil {
		return models.HttpRequest{}, err
	}

	// copy the script and favourite memberships as new rows
	if _, err := tx.Exec(`
		INSERT INTO request_scripts (request_id, script_id, user_color, run_order, enabled)
		SELECT ?, script_id, user_color, run_order, enabled FROM request_scripts WHERE request_id = ?`, newID, id); err != nil {
		return models.HttpRequest{}, err
	}
	if _, err := tx.Exec(`
		INSERT INTO favourite_items (favourite_collection_id, http_request_id, user_color)
		SELECT favourite_collection_id, ?, user_color FROM favourite_items WHERE http_request_id = ?`,
		newID, id); err != nil {
		return models.HttpRequest{}, err
	}
	return queryRequest(tx, newID)
}

// Undo deletes the copy; cascades remove its copied links.
func (c Duplicate) Undo(_, result json.RawMessage) error {
	var created models.HttpRequest
	if err := json.Unmarshal(result, &created); err != nil {
		return err
	}
	_, err := c.tx.Exec(`DELETE FROM http_requests WHERE id = ?`, created.ID)
	return err
}

func (Duplicate) Changes(_, result json.RawMessage) []commands.RowChange {
	return []commands.RowChange{{Component: "request", IDs: commands.IDsOf(result, "id")}}
}
