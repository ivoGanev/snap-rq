package bin

import (
	"database/sql"
	"encoding/json"
	"fmt"

	"snap-rq/backend/backup"
	"snap-rq/backend/commands"
)

// delete_permanently.go — destroy binned requests forever. Not undoable.
// The destroyed requests are also cut out of every request.delete step, so
// no later undo or redo brings them back.

type DeletePermanently struct{ tx *sql.Tx }

func NewDeletePermanently(tx *sql.Tx) commands.Command { return &DeletePermanently{tx: tx} }

func (DeletePermanently) Info() commands.Info {
	return commands.Info{FunctionID: "bin.delete_permanently", Label: "Delete Forever"}
}

func (c DeletePermanently) Run(input json.RawMessage) (any, error) {
	var in struct {
		BinIDs []int64 `json:"bin_ids"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return nil, err
	}
	if len(in.BinIDs) == 0 {
		return nil, nil
	}

	originalIDs := make([]int64, 0, len(in.BinIDs))
	for _, binID := range in.BinIDs {
		var originalID int64
		if err := c.tx.QueryRow(
			`SELECT original_request_id FROM binned_requests WHERE id = ?`, binID,
		).Scan(&originalID); err != nil {
			return nil, fmt.Errorf("loading binned request %d: %w", binID, err)
		}
		originalIDs = append(originalIDs, originalID)
	}

	if err := forgetInUndoLog(c.tx, originalIDs); err != nil {
		return nil, err
	}

	query := `DELETE FROM binned_requests WHERE id IN (` + placeholders(len(in.BinIDs)) + `)`
	args := make([]any, len(in.BinIDs))
	for i, id := range in.BinIDs {
		args[i] = id
	}
	if _, err := c.tx.Exec(query, args...); err != nil {
		return nil, fmt.Errorf("deleting binned requests: %w", err)
	}
	return map[string]any{"deleted": len(in.BinIDs)}, nil
}

// forgetInUndoLog removes the requests from the input and snapshot of every
// request.delete step, and drops a step left with none.
func forgetInUndoLog(tx *sql.Tx, requestIDs []int64) error {
	gone := map[int64]bool{}
	for _, id := range requestIDs {
		gone[id] = true
	}

	type step struct {
		id              int64
		input, snapshot string
	}
	rows, err := tx.Query(`SELECT id, input, snapshot FROM undo_log WHERE command = 'request.delete'`)
	if err != nil {
		return err
	}
	var steps []step
	for rows.Next() {
		var s step
		if err := rows.Scan(&s.id, &s.input, &s.snapshot); err != nil {
			rows.Close()
			return err
		}
		steps = append(steps, s)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	for _, s := range steps {
		var input map[string]json.RawMessage
		var ids []int64
		if err := json.Unmarshal([]byte(s.input), &input); err != nil {
			return fmt.Errorf("reading undo step %d: %w", s.id, err)
		}
		if err := json.Unmarshal(input["ids"], &ids); err != nil {
			return fmt.Errorf("reading undo step %d: %w", s.id, err)
		}
		kept := make([]int64, 0, len(ids))
		for _, id := range ids {
			if !gone[id] {
				kept = append(kept, id)
			}
		}
		if len(kept) == len(ids) {
			continue
		}
		if len(kept) == 0 {
			if _, err := tx.Exec(`DELETE FROM undo_log WHERE id = ?`, s.id); err != nil {
				return err
			}
			continue
		}

		var saved []map[string]json.RawMessage
		if err := json.Unmarshal([]byte(s.snapshot), &saved); err != nil {
			return fmt.Errorf("reading undo step %d: %w", s.id, err)
		}
		keptSaved := make([]map[string]json.RawMessage, 0, len(saved))
		for _, one := range saved {
			var req struct {
				ID int64 `json:"id"`
			}
			if err := json.Unmarshal(one["request"], &req); err != nil {
				return fmt.Errorf("reading undo step %d: %w", s.id, err)
			}
			if !gone[req.ID] {
				keptSaved = append(keptSaved, one)
			}
		}

		input["ids"], _ = json.Marshal(kept)
		newInput, err := json.Marshal(input)
		if err != nil {
			return err
		}
		newSnapshot, err := json.Marshal(keptSaved)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE undo_log SET input = ?, snapshot = ? WHERE id = ?`,
			string(newInput), string(newSnapshot), s.id); err != nil {
			return err
		}
	}
	return nil
}

func placeholders(n int) string {
	out := ""
	for i := 0; i < n; i++ {
		if i > 0 {
			out += ","
		}
		out += "?"
	}
	return out
}

// BackupBefore: deleting forever can't be undone, so it always takes a backup first.
func (c DeletePermanently) BackupBefore(input json.RawMessage) (commands.BackupNeed, bool, error) {
	var in struct {
		BinIDs []int64 `json:"bin_ids"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return commands.BackupNeed{}, false, err
	}
	return commands.BackupNeed{
		Trigger: string(backup.TriggerPermanentDelete),
		Reason:  fmt.Sprintf("before Delete forever %d requests", len(in.BinIDs)),
		Items:   len(in.BinIDs),
	}, len(in.BinIDs) > 0, nil
}
