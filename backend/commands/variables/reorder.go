package variables

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"snap-rq/backend/commands"
)

// reorder.go — save the order the user dragged an environment's variables
// into, as one bulk statement. Undo puts the old order back the same way.

type Reorder struct{ tx *sql.Tx }

func NewReorder(tx *sql.Tx) commands.Command { return &Reorder{tx: tx} }

func (Reorder) Info() commands.Info {
	return commands.Info{FunctionID: "variable.reorder", Label: "Reorder Variables"}
}

type reorderInput struct {
	EnvironmentID int64   `json:"environment_id"`
	OrderedIDs    []int64 `json:"ordered_ids"`
}

type sortOrder struct {
	ID            int64 `json:"id"`
	UserSortOrder int64 `json:"user_sort_order"`
}

func (c Reorder) Snapshot(input json.RawMessage) (any, error) {
	var in reorderInput
	if err := json.Unmarshal(input, &in); err != nil {
		return nil, err
	}
	rows, err := c.tx.Query(
		`SELECT id, user_sort_order FROM environment_variables WHERE environment_id = ?`, in.EnvironmentID)
	if err != nil {
		return nil, fmt.Errorf("loading the current order: %w", err)
	}
	defer rows.Close()
	var saved []sortOrder
	for rows.Next() {
		var o sortOrder
		if err := rows.Scan(&o.ID, &o.UserSortOrder); err != nil {
			return nil, err
		}
		saved = append(saved, o)
	}
	return saved, rows.Err()
}

func (c Reorder) Run(input json.RawMessage) (any, error) {
	var in reorderInput
	if err := json.Unmarshal(input, &in); err != nil {
		return nil, err
	}
	orders := make([]sortOrder, len(in.OrderedIDs))
	for i, id := range in.OrderedIDs {
		orders[i] = sortOrder{ID: id, UserSortOrder: int64(i)}
	}
	return nil, c.set(orders)
}

func (c Reorder) Undo(snapshot, _ json.RawMessage) error {
	var saved []sortOrder
	if err := json.Unmarshal(snapshot, &saved); err != nil {
		return err
	}
	return c.set(saved)
}

func (c Reorder) set(orders []sortOrder) error {
	if len(orders) == 0 {
		return nil
	}
	query := `UPDATE environment_variables SET user_sort_order = CASE id`
	args := make([]any, 0, len(orders)*3)
	for _, o := range orders {
		query += " WHEN ? THEN ?"
		args = append(args, o.ID, o.UserSortOrder)
	}
	query += " END WHERE id IN (?" + strings.Repeat(", ?", len(orders)-1) + ")"
	for _, o := range orders {
		args = append(args, o.ID)
	}
	_, err := c.tx.Exec(query, args...)
	return err
}

func (Reorder) Changes(_, _ json.RawMessage) []commands.RowChange {
	return []commands.RowChange{{Component: "variable"}}
}
