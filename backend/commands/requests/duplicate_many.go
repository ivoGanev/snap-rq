package requests

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"snap-rq/backend/commands"
	"snap-rq/backend/models"
)

// duplicate_many.go — copy several requests in one step, each as a single
// duplicate would. One undo deletes every copy; cascades remove their links.

type DuplicateMany struct{ tx *sql.Tx }

func NewDuplicateMany(tx *sql.Tx) commands.Command { return &DuplicateMany{tx: tx} }

func (DuplicateMany) Info() commands.Info {
	// Distinct: merged quick repeats would keep only the newest copies to undo.
	return commands.Info{FunctionID: "request.duplicate_many", Label: "Duplicate Requests", Distinct: true}
}

func (DuplicateMany) Snapshot(_ json.RawMessage) (any, error) { return nil, nil }

func (c DuplicateMany) Run(input json.RawMessage) (any, error) {
	var in struct {
		IDs []int64 `json:"ids"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return nil, err
	}
	if len(in.IDs) == 0 {
		return nil, errors.New("ids must not be empty")
	}
	copies := make([]models.HttpRequest, 0, len(in.IDs))
	for _, id := range in.IDs {
		copied, err := duplicateRequest(c.tx, id)
		if err != nil {
			return nil, err
		}
		copies = append(copies, copied)
	}
	return copies, nil
}

func (c DuplicateMany) Undo(_, result json.RawMessage) error {
	var copies []models.HttpRequest
	if err := json.Unmarshal(result, &copies); err != nil {
		return err
	}
	if len(copies) == 0 {
		return nil
	}
	args := make([]any, len(copies))
	for i, r := range copies {
		args[i] = r.ID
	}
	_, err := c.tx.Exec(`DELETE FROM http_requests WHERE id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(args)), ",")+`)`, args...)
	return err
}

func (DuplicateMany) Changes(_, result json.RawMessage) []commands.RowChange {
	return []commands.RowChange{{Component: "request", IDs: commands.IDsOf(result, "id")}}
}
