package catalog_test

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"

	"snap-rq/backend/commands"
	"snap-rq/backend/commands/catalog"
	"snap-rq/backend/database"
	"snap-rq/backend/models"
	"snap-rq/backend/secrets"
)

type fx struct {
	t            *testing.T
	db           *sql.DB
	runner       *commands.Runner
	projectID    int64
	collectionID int64
}

func newFx(t *testing.T) *fx {
	t.Helper()
	secrets.SetDefault(secrets.NewVault(secrets.MemoryKeyStore()))
	db, err := database.OpenPath(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	runner := commands.NewRunner(db)
	if err := runner.Register(catalog.All...); err != nil {
		t.Fatal(err)
	}
	f := &fx{t: t, db: db, runner: runner}
	if err := db.QueryRow(`SELECT id, project_id FROM collections ORDER BY id LIMIT 1`).
		Scan(&f.collectionID, &f.projectID); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fx) run(command string, in any, out any) {
	f.t.Helper()
	raw, err := json.Marshal(in)
	if err != nil {
		f.t.Fatal(err)
	}
	result, err := f.runner.Run(command, raw)
	if err != nil {
		f.t.Fatalf("%s: %v", command, err)
	}
	if out != nil {
		b, _ := json.Marshal(result)
		if err := json.Unmarshal(b, out); err != nil {
			f.t.Fatalf("%s result: %v", command, err)
		}
	}
}

func (f *fx) undo(times int) {
	f.t.Helper()
	for i := 0; i < times; i++ {
		res, err := f.runner.Undo()
		if err != nil {
			f.t.Fatalf("undo %d: %v", i+1, err)
		}
		if len(res.Skipped) > 0 {
			f.t.Errorf("undo %d skipped steps: %v", i+1, res.Skipped)
		}
	}
}

func (f *fx) steps() int { return f.runner.Status().UndoSteps }

func (f *fx) count(query string, args ...any) int {
	f.t.Helper()
	var n int
	if err := f.db.QueryRow(query, args...).Scan(&n); err != nil {
		f.t.Fatalf("%s: %v", query, err)
	}
	return n
}

func (f *fx) text(query string, args ...any) string {
	f.t.Helper()
	var s string
	if err := f.db.QueryRow(query, args...).Scan(&s); err != nil {
		f.t.Fatalf("%s: %v", query, err)
	}
	return s
}

// request inserts directly: quick request.create runs would merge into one
// undo step and blur what the test undoes.
func (f *fx) request(name string) int64 {
	f.t.Helper()
	res, err := f.db.Exec(`INSERT INTO http_requests (collection_id, name, url, method, body) VALUES (?, ?, ?, 'GET', '')`,
		f.collectionID, name, "http://"+name)
	if err != nil {
		f.t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

func (f *fx) script(requestID int64, name, content string) models.Script {
	f.t.Helper()
	var s models.Script
	f.run("script.attach", map[string]any{"request_id": requestID, "project_id": f.projectID, "script_name": name}, &s)
	f.run("script.set_content", map[string]any{"id": s.ID, "content": content}, nil)
	return s
}

func (f *fx) favourite(name string, requestIDs ...int64) int64 {
	f.t.Helper()
	var fav struct {
		ID int64 `json:"id"`
	}
	f.run("favourite.create", map[string]any{"project_id": f.projectID, "name": name}, &fav)
	for _, id := range requestIDs {
		f.run("favourite.add_request", map[string]any{"favourite_collection_id": fav.ID, "request_id": id}, nil)
	}
	return fav.ID
}

func (f *fx) cookie(domain, name string) {
	f.t.Helper()
	f.run("cookie.save", map[string]any{"project_id": f.projectID, "domain": domain, "name": name, "value": "v"}, nil)
}

func (f *fx) environment(name string) int64 {
	f.t.Helper()
	var env models.Environment
	f.run("environment.create", map[string]any{"project_id": f.projectID, "name": name}, &env)
	return env.ID
}

// Each case runs one command twice in quick succession on two different
// targets. The runner merges quick repeats on the same rows into one step,
// keeping only the first run's snapshot, so a wrong merge loses the second.
func TestQuickRunsOnDifferentTargetsAreSeparateUndoSteps(t *testing.T) {
	cases := []struct {
		command string
		inputs  func(f *fx) (any, any)
	}{
		{"script.delete", func(f *fx) (any, any) {
			r := f.request("r")
			f.script(r, "a", "A")
			f.script(r, "b", "B")
			return map[string]any{"project_id": f.projectID, "script_name": "a"},
				map[string]any{"project_id": f.projectID, "script_name": "b"}
		}},
		{"script.detach", func(f *fx) (any, any) {
			r := f.request("r")
			f.script(r, "a", "A")
			f.script(r, "b", "B")
			return map[string]any{"request_id": r, "script_name": "a"},
				map[string]any{"request_id": r, "script_name": "b"}
		}},
		{"script.rename", func(f *fx) (any, any) {
			r := f.request("r")
			f.script(r, "a", "A")
			f.script(r, "b", "B")
			return map[string]any{"project_id": f.projectID, "old_name": "a", "new_name": "a2"},
				map[string]any{"project_id": f.projectID, "old_name": "b", "new_name": "b2"}
		}},
		{"script.set_appearance", func(f *fx) (any, any) {
			r := f.request("r")
			a := f.script(r, "a", "A")
			b := f.script(r, "b", "B")
			return map[string]any{"script_id": a.ID, "appearance_type": "color", "appearance_value": "red"},
				map[string]any{"script_id": b.ID, "appearance_type": "color", "appearance_value": "red"}
		}},
		{"script.reorder", func(f *fx) (any, any) {
			r1, r2 := f.request("r1"), f.request("r2")
			for _, name := range []string{"a", "b"} {
				f.script(r1, name, name)
				f.run("script.attach", map[string]any{"request_id": r2, "project_id": f.projectID, "script_name": name}, nil)
			}
			return map[string]any{"project_id": f.projectID, "script_name": "a", "ordered_request_ids": []int64{r2, r1}},
				map[string]any{"project_id": f.projectID, "script_name": "b", "ordered_request_ids": []int64{r2, r1}}
		}},
		{"cookie.clear", func(f *fx) (any, any) {
			f.cookie("a.com", "x")
			f.cookie("b.com", "x")
			return map[string]any{"project_id": f.projectID, "domain": "a.com"},
				map[string]any{"project_id": f.projectID, "domain": "b.com"}
		}},
		{"request.edit_many", func(f *fx) (any, any) {
			a, b := f.request("a"), f.request("b")
			return map[string]any{"changes": []map[string]any{{"id": a, "field": "url", "value": "http://a2"}}},
				map[string]any{"changes": []map[string]any{{"id": b, "field": "url", "value": "http://b2"}}}
		}},
		{"favourite.set_appearance", func(f *fx) (any, any) {
			a, b := f.favourite("fa"), f.favourite("fb")
			return map[string]any{"favourite_collection_id": a, "appearance_type": "color", "appearance_value": "red"},
				map[string]any{"favourite_collection_id": b, "appearance_type": "color", "appearance_value": "red"}
		}},
		{"favourite.remove_requests", func(f *fx) (any, any) {
			r := f.request("r")
			a, b := f.favourite("fa", r), f.favourite("fb", r)
			return map[string]any{"favourite_collection_id": a, "request_ids": []int64{r}},
				map[string]any{"favourite_collection_id": b, "request_ids": []int64{r}}
		}},
		{"favourite.reorder", func(f *fx) (any, any) {
			r1, r2 := f.request("r1"), f.request("r2")
			a, b := f.favourite("fa", r1, r2), f.favourite("fb", r1, r2)
			return map[string]any{"favourite_collection_id": a, "ordered_request_ids": []int64{r2, r1}},
				map[string]any{"favourite_collection_id": b, "ordered_request_ids": []int64{r2, r1}}
		}},
		{"favourite.create", func(f *fx) (any, any) {
			return map[string]any{"project_id": f.projectID, "name": "fa"},
				map[string]any{"project_id": f.projectID, "name": "fb"}
		}},
		{"request.create", func(f *fx) (any, any) {
			return models.HttpRequest{CollectionID: f.collectionID, Name: "a", Method: "GET"},
				models.HttpRequest{CollectionID: f.collectionID, Name: "b", Method: "GET"}
		}},
		{"collection.create", func(f *fx) (any, any) {
			return map[string]any{"project_id": f.projectID, "name": "ca"},
				map[string]any{"project_id": f.projectID, "name": "cb"}
		}},
		{"environment.create", func(f *fx) (any, any) {
			return map[string]any{"project_id": f.projectID, "name": "ea"},
				map[string]any{"project_id": f.projectID, "name": "eb"}
		}},
		{"variable.create", func(f *fx) (any, any) {
			env := f.environment("e")
			return map[string]any{"environment_id": env, "key": "A", "value": "1"},
				map[string]any{"environment_id": env, "key": "B", "value": "2"}
		}},
	}
	for _, c := range cases {
		t.Run(c.command, func(t *testing.T) {
			f := newFx(t)
			first, second := c.inputs(f)
			before := f.steps()
			f.run(c.command, first, nil)
			f.run(c.command, second, nil)
			if got := f.steps() - before; got != 2 {
				t.Errorf("undo steps added = %d, want 2", got)
			}
		})
	}
}

func TestUndoingTwoQuickScriptDeletesBringsBothBack(t *testing.T) {
	f := newFx(t)
	r := f.request("r")
	a := f.script(r, "a", "content of a")
	b := f.script(r, "b", "content of b")

	f.run("script.delete", map[string]any{"project_id": f.projectID, "script_name": "a"}, nil)
	f.run("script.delete", map[string]any{"project_id": f.projectID, "script_name": "b"}, nil)
	f.undo(2)

	for _, s := range []models.Script{a, b} {
		if n := f.count(`SELECT COUNT(*) FROM scripts WHERE id = ? AND content = ?`, s.ID, "content of "+s.Name); n != 1 {
			t.Errorf("script %q is not back with its content", s.Name)
		}
		if n := f.count(`SELECT COUNT(*) FROM request_scripts WHERE script_id = ? AND request_id = ?`, s.ID, r); n != 1 {
			t.Errorf("script %q is not linked to its request again", s.Name)
		}
	}
}

func TestUndoingTwoQuickCookieClearsBringsBothDomainsBack(t *testing.T) {
	f := newFx(t)
	f.cookie("a.com", "x")
	f.cookie("b.com", "y")

	f.run("cookie.clear", map[string]any{"project_id": f.projectID, "domain": "a.com"}, nil)
	f.run("cookie.clear", map[string]any{"project_id": f.projectID, "domain": "b.com"}, nil)
	f.undo(2)

	for _, domain := range []string{"a.com", "b.com"} {
		if n := f.count(`SELECT COUNT(*) FROM cookies WHERE domain = ?`, domain); n != 1 {
			t.Errorf("%s cookies after undo = %d, want 1", domain, n)
		}
	}
}

func TestUndoingTwoQuickEditBatchesRestoresBoth(t *testing.T) {
	f := newFx(t)
	a, b := f.request("a"), f.request("b")

	f.run("request.edit_many", map[string]any{"changes": []map[string]any{{"id": a, "field": "body", "value": "edited a"}}}, nil)
	f.run("request.edit_many", map[string]any{"changes": []map[string]any{{"id": b, "field": "body", "value": "edited b"}}}, nil)
	f.undo(2)

	for _, id := range []int64{a, b} {
		if got := f.text(`SELECT body FROM http_requests WHERE id = ?`, id); got != "" {
			t.Errorf("request %d body after undo = %q, want it empty again", id, got)
		}
	}
}

func TestDeletingForeverOneOfSeveralDeletedRequestsKeepsItGone(t *testing.T) {
	f := newFx(t)
	a, b := f.request("a"), f.request("b")
	f.run("request.delete", map[string]any{"ids": []int64{a, b}}, nil)

	binA := int64(f.count(`SELECT id FROM binned_requests WHERE original_request_id = ?`, a))
	f.run("bin.delete_permanently", map[string]any{"bin_ids": []int64{binA}}, nil)

	if n := f.steps(); n != 0 {
		t.Errorf("undo steps = %d, want the delete's step dropped", n)
	}
	_, _ = f.runner.Undo()
	if n := f.count(`SELECT COUNT(*) FROM http_requests WHERE id IN (?, ?)`, a, b); n != 0 {
		t.Errorf("undo brought %d requests back into the list, want 0", n)
	}
	if n := f.count(`SELECT COUNT(*) FROM binned_requests WHERE original_request_id = ?`, b); n != 1 {
		t.Errorf("request b in the bin = %d, want 1: it can still be restored from there", n)
	}
}

func TestRedoAfterTwoUndosRepeatsTheOlderStepFirst(t *testing.T) {
	f := newFx(t)
	r := f.request("r")
	f.run("request.bulk_set", map[string]any{"ids": []int64{r}, "field": "name", "value": "first"}, nil)
	f.run("request.bulk_set", map[string]any{"ids": []int64{r}, "field": "url", "value": "http://second"}, nil)

	f.undo(2)
	if _, err := f.runner.Redo(); err != nil {
		t.Fatal(err)
	}

	if got := f.text(`SELECT name FROM http_requests WHERE id = ?`, r); got != "first" {
		t.Errorf("name after one redo = %q, want first", got)
	}
	if got := f.text(`SELECT url FROM http_requests WHERE id = ?`, r); got != "http://r" {
		t.Errorf("url after one redo = %q, want it still undone", got)
	}
}

func TestRedoKeepsTheRestOfTheRedoList(t *testing.T) {
	f := newFx(t)
	r := f.request("r")
	f.run("request.bulk_set", map[string]any{"ids": []int64{r}, "field": "name", "value": "renamed"}, nil)
	f.run("request.delete", map[string]any{"ids": []int64{r}}, nil)

	f.undo(2)
	for i := 0; i < 2; i++ {
		if _, err := f.runner.Redo(); err != nil {
			t.Fatalf("redo %d: %v", i+1, err)
		}
	}

	if got := f.text(`SELECT name FROM binned_requests WHERE original_request_id = ?`, r); got != "renamed" {
		t.Errorf("binned name after redo = %q, want renamed", got)
	}
	f.undo(1)
	if got := f.text(`SELECT name FROM http_requests WHERE id = ?`, r); got != "renamed" {
		t.Errorf("name after undoing the redone delete = %q, want renamed", got)
	}
}

func TestHistoryDescribesEachStepAndWhereItHappened(t *testing.T) {
	f := newFx(t)
	collection := f.text(`SELECT name FROM collections WHERE id = ?`, f.collectionID)
	a, b := f.request("login"), f.request("logout")

	f.run("request.bulk_set", map[string]any{"ids": []int64{a}, "field": "url", "value": "http://x"}, nil)
	f.run("request.delete", map[string]any{"ids": []int64{a, b}}, nil)
	f.run("environment.create", map[string]any{"project_id": f.projectID, "name": "staging"}, nil)
	f.undo(1)

	list := f.runner.Steps()
	want := []commands.StepInfo{
		{Command: "request.delete", Summary: "Deleted 2 requests", Place: collection},
		{Command: "request.bulk_set", Summary: "Changed the URL of “login”", Place: collection},
	}
	if len(list.Undo) != len(want) {
		t.Fatalf("undo steps = %+v", list.Undo)
	}
	for i, w := range want {
		got := list.Undo[i]
		if got.Command != w.Command || got.Summary != w.Summary || got.Place != w.Place || got.At == 0 {
			t.Errorf("undo[%d] = %+v, want %+v", i, got, w)
		}
	}
	if len(list.Redo) != 1 || list.Redo[0].Summary != "Created environment “staging”" || list.Redo[0].Place != "Environments" {
		t.Errorf("redo = %+v", list.Redo)
	}
	if got := f.runner.Status().NextUndoLabel; got != "Deleted 2 requests" {
		t.Errorf("next undo label = %q", got)
	}
}
