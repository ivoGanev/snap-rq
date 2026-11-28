package groups

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"snap-rq/backend/commands"
	"snap-rq/backend/models"
)

// move_to_collection.go — move groups (whole, with their requests) and
// loose requests to another collection in one step, to the end of it in the
// order given. A request leaving a group that stays behind drops out of it,
// and a group left empty is deleted. Undo puts every row back where it was.

type MoveToCollection struct{ tx *sql.Tx }

func NewMoveToCollection(tx *sql.Tx) commands.Command { return &MoveToCollection{tx: tx} }

func (MoveToCollection) Info() commands.Info {
	return commands.Info{FunctionID: "group.move_to_collection", Label: "Move to Collection", Distinct: true}
}

type moveInput struct {
	CollectionID int64   `json:"collection_id"`
	GroupIDs     []int64 `json:"group_ids"`
	RequestIDs   []int64 `json:"request_ids"`
}

// movedRequest is a request's place before the move.
type movedRequest struct {
	ID           int64  `json:"id"`
	CollectionID int64  `json:"collection_id"`
	GroupID      *int64 `json:"group_id"`
	SortOrder    int    `json:"user_sort_order"`
}

type moveSnapshot struct {
	Groups   []models.RequestGroup `json:"groups"`
	Requests []movedRequest        `json:"requests"`
}

type moveResult struct {
	RequestIDs      []int64               `json:"request_ids"`
	GroupIDs        []int64               `json:"group_ids"`
	RemovedGroups   []models.RequestGroup `json:"removed_groups"`
	RemovedGroupIDs []int64               `json:"removed_group_ids"`
}

// read is every row the move can touch: the groups, their requests and the
// loose requests, as they are now.
func (c MoveToCollection) read(in moveInput) (moveSnapshot, error) {
	var snap moveSnapshot
	for _, id := range in.GroupIDs {
		g, err := queryGroup(c.tx, id)
		if err != nil {
			return snap, err
		}
		snap.Groups = append(snap.Groups, g)
	}
	where := `id IN (` + placeholders(len(in.RequestIDs)) + `)`
	args := int64Args(in.RequestIDs)
	if len(in.RequestIDs) == 0 {
		where = `0`
	}
	if len(in.GroupIDs) > 0 {
		where += ` OR group_id IN (` + placeholders(len(in.GroupIDs)) + `)`
		args = append(args, int64Args(in.GroupIDs)...)
	}
	rows, err := c.tx.Query(`SELECT id, collection_id, group_id, user_sort_order FROM http_requests WHERE `+where, args...)
	if err != nil {
		return snap, fmt.Errorf("reading the requests to move: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var r movedRequest
		if err := rows.Scan(&r.ID, &r.CollectionID, &r.GroupID, &r.SortOrder); err != nil {
			return snap, err
		}
		snap.Requests = append(snap.Requests, r)
	}
	return snap, rows.Err()
}

func (c MoveToCollection) Snapshot(input json.RawMessage) (any, error) {
	var in moveInput
	if err := json.Unmarshal(input, &in); err != nil {
		return nil, err
	}
	return c.read(in)
}

func (c MoveToCollection) Run(input json.RawMessage) (any, error) {
	var in moveInput
	if err := json.Unmarshal(input, &in); err != nil {
		return nil, err
	}
	if in.CollectionID == 0 {
		return nil, errors.New("collection id is required")
	}
	before, err := c.read(in)
	if err != nil {
		return nil, err
	}

	var next int
	if err := c.tx.QueryRow(`SELECT COALESCE(MAX(o), -1) + 1 FROM (
		SELECT MAX(user_sort_order) AS o FROM http_requests WHERE collection_id = ?
		UNION ALL SELECT MAX(sort_order) FROM request_groups WHERE collection_id = ?)`,
		in.CollectionID, in.CollectionID).Scan(&next); err != nil {
		return nil, err
	}

	result := moveResult{RequestIDs: []int64{}, GroupIDs: []int64{}}
	moving := map[int64]bool{}
	for _, g := range before.Groups {
		if g.CollectionID == in.CollectionID {
			continue
		}
		moving[g.ID] = true
		if _, err := c.tx.Exec(`UPDATE request_groups SET collection_id = ?, sort_order = ? WHERE id = ?`,
			in.CollectionID, next, g.ID); err != nil {
			return nil, err
		}
		next++
		result.GroupIDs = append(result.GroupIDs, g.ID)
	}

	byID := map[int64]movedRequest{}
	for _, r := range before.Requests {
		byID[r.ID] = r
	}
	var members, loose []int64
	var left []membership
	for _, r := range before.Requests {
		if r.GroupID != nil && moving[*r.GroupID] {
			members = append(members, r.ID)
		}
	}
	for _, id := range in.RequestIDs {
		r, ok := byID[id]
		if !ok || (r.GroupID != nil && moving[*r.GroupID]) || r.CollectionID == in.CollectionID {
			continue
		}
		loose = append(loose, id)
		if r.GroupID != nil {
			left = append(left, membership{ID: id, GroupID: r.GroupID})
		}
	}

	for _, chunk := range chunks(members) {
		args := append([]any{in.CollectionID}, int64Args(chunk)...)
		if _, err := c.tx.Exec(`UPDATE http_requests SET collection_id = ? WHERE id IN (`+placeholders(len(chunk))+`)`,
			args...); err != nil {
			return nil, err
		}
	}
	for _, id := range loose {
		if _, err := c.tx.Exec(`UPDATE http_requests SET collection_id = ?, group_id = NULL, user_sort_order = ? WHERE id = ?`,
			in.CollectionID, next, id); err != nil {
			return nil, err
		}
		next++
	}

	removed, err := dropEmptied(c.tx, left)
	if err != nil {
		return nil, err
	}
	result.RequestIDs = append(append(result.RequestIDs, members...), loose...)
	result.RemovedGroups = removed
	result.RemovedGroupIDs = groupIDs(removed)
	return result, nil
}

func (c MoveToCollection) Undo(snapshot, result json.RawMessage) error {
	var before moveSnapshot
	if err := json.Unmarshal(snapshot, &before); err != nil {
		return err
	}
	var done moveResult
	if err := json.Unmarshal(result, &done); err != nil {
		return err
	}
	if err := reinsertGroups(c.tx, done.RemovedGroups); err != nil {
		return err
	}
	for _, g := range before.Groups {
		if _, err := c.tx.Exec(`UPDATE request_groups SET collection_id = ?, sort_order = ? WHERE id = ?`,
			g.CollectionID, g.SortOrder, g.ID); err != nil {
			return err
		}
	}
	moved := map[int64]bool{}
	for _, id := range done.RequestIDs {
		moved[id] = true
	}
	for _, r := range before.Requests {
		if !moved[r.ID] {
			continue
		}
		if _, err := c.tx.Exec(`UPDATE http_requests SET collection_id = ?, group_id = ?, user_sort_order = ? WHERE id = ?`,
			r.CollectionID, r.GroupID, r.SortOrder, r.ID); err != nil {
			return err
		}
	}
	return nil
}

func (MoveToCollection) Changes(_, result json.RawMessage) []commands.RowChange {
	return []commands.RowChange{
		{Component: "request", IDs: commands.IDsOf(result, "request_ids")},
		{Component: "group", IDs: commands.IDsOf(result, "group_ids", "removed_group_ids")},
	}
}
