package requests_test

import (
	"database/sql"
	"testing"

	"snap-rq/backend/models"
)

func (h *harness) exists(requestID int64) bool {
	h.t.Helper()
	var n int
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM http_requests WHERE id = ?`, requestID).Scan(&n); err != nil {
		h.t.Fatal(err)
	}
	return n == 1
}

func TestDuplicateManyCopiesEachRequestAndOneUndoRemovesThemAll(t *testing.T) {
	h := newHarness(t)
	a := h.create(models.HttpRequest{Name: "a", Method: "GET", URL: "https://example.com/a"})
	b := h.create(models.HttpRequest{Name: "b", Method: "POST", URL: "https://example.com/b"})
	h.attach(a, "auth", "")
	var group models.RequestGroup
	h.run("group.create", map[string]any{"collection_id": h.collectionID, "name": "Pair", "request_ids": []int64{a, b}}, &group)

	var copies []models.HttpRequest
	h.run("request.duplicate_many", map[string]any{"ids": []int64{a, b}}, &copies)

	if len(copies) != 2 || copies[0].Name != "a (copy)" || copies[1].Name != "b (copy)" {
		t.Fatalf("copies = %+v, want a (copy) and b (copy)", copies)
	}
	for _, c := range copies {
		var g sql.NullInt64
		if err := h.db.QueryRow(`SELECT group_id FROM http_requests WHERE id = ?`, c.ID).Scan(&g); err != nil {
			t.Fatal(err)
		}
		if g.Int64 != group.ID {
			t.Errorf("copy %q is in group %d, want the original's %d", c.Name, g.Int64, group.ID)
		}
	}
	var scripts int
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM request_scripts WHERE request_id = ?`, copies[0].ID).Scan(&scripts); err != nil {
		t.Fatal(err)
	}
	if scripts != 1 {
		t.Errorf("the copy of a has %d scripts, want the original's 1", scripts)
	}

	h.undo()
	for _, c := range copies {
		if h.exists(c.ID) {
			t.Errorf("undo left copy %q", c.Name)
		}
	}
	if !h.exists(a) || !h.exists(b) {
		t.Error("undo removed an original")
	}
}

func TestQuickBatchesStaySeparateUndoSteps(t *testing.T) {
	h := newHarness(t)
	a := h.create(models.HttpRequest{Name: "a", Method: "GET", URL: "https://example.com/a"})

	// Two duplicates of the same selection, well inside the window where repeats merge.
	var first, second []models.HttpRequest
	h.run("request.duplicate_many", map[string]any{"ids": []int64{a}}, &first)
	h.run("request.duplicate_many", map[string]any{"ids": []int64{a}}, &second)
	h.undo()
	if h.exists(second[0].ID) || !h.exists(first[0].ID) {
		t.Error("one undo did not remove exactly the second batch of copies")
	}

	var made, again []models.HttpRequest
	batch := map[string]any{"requests": []map[string]any{{"collection_id": h.collectionID, "name": "n", "method": "GET"}}}
	h.run("request.create_many", batch, &made)
	h.run("request.create_many", batch, &again)
	h.undo()
	if h.exists(again[0].ID) || !h.exists(made[0].ID) {
		t.Error("one undo did not remove exactly the second created batch")
	}
	h.undo()
	if h.exists(made[0].ID) {
		t.Error("the first created batch could not be undone")
	}
}
