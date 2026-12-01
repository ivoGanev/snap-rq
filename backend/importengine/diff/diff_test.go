package diff_test

import (
	"reflect"
	"testing"

	"snap-rq/backend/importengine/diff"
)

// tree is a root with one folder holding the given requests.
func tree(reqs ...diff.Node) diff.Node {
	return diff.Node{ID: "root", Children: []diff.Node{{ID: "folder", Kind: "folder", Children: reqs}}}
}

func req(id string, fields map[string]string) diff.Node {
	return diff.Node{ID: id, Kind: "request", Label: id, Fields: fields}
}

// requests keeps the request-level changes, by ID.
func requests(changes []diff.Change) map[string]diff.Change {
	out := map[string]diff.Change{}
	for _, c := range changes {
		if c.Kind == "request" {
			out[c.Path[len(c.Path)-1]] = c
		}
	}
	return out
}

func TestTwo(t *testing.T) {
	before := tree(req("a", map[string]string{"url": "/a"}), req("gone", map[string]string{"url": "/g"}), req("same", map[string]string{"url": "/s"}))
	after := tree(req("a", map[string]string{"url": "/a2"}), req("new", map[string]string{"url": "/n"}), req("same", map[string]string{"url": "/s"}))
	got := requests(diff.Two(before, after))

	want := map[string]diff.Status{"a": diff.Changed, "gone": diff.Removed, "new": diff.Added, "same": diff.Unchanged}
	for id, status := range want {
		if got[id].Status != status {
			t.Errorf("%s: %s, want %s", id, got[id].Status, status)
		}
	}
	if f := got["a"].Fields; len(f) != 1 || f[0].Field != "url" || f[0].Before != "/a" || f[0].After != "/a2" {
		t.Errorf("a's fields = %+v", f)
	}
	if got["new"].Path[1] != "folder" {
		t.Errorf("path = %v, want root, folder, new", got["new"].Path)
	}
}

// One case per row of the per-field table in docs/import-engine.md: base is
// the last import, theirs the spec now, mine the request in SnapRQ.
func TestThreePerField(t *testing.T) {
	cases := []struct {
		name               string
		base, theirs, mine string
		want               diff.Status
	}{
		{"spec didn't change it, user did", "a", "a", "mine", diff.Unchanged},
		{"spec changed it, user didn't", "a", "b", "a", diff.Changed},
		{"both changed it the same way", "a", "b", "b", diff.Unchanged},
		{"both changed it differently", "a", "b", "mine", diff.Conflict},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := requests(diff.Three(
				tree(req("r", map[string]string{"body": tc.base})),
				tree(req("r", map[string]string{"body": tc.theirs})),
				tree(req("r", map[string]string{"body": tc.mine})),
			))["r"]
			if got.Status != tc.want {
				t.Fatalf("status %s, want %s", got.Status, tc.want)
			}
			if tc.want == diff.Conflict {
				f := got.Fields[0]
				if f.Base != tc.base || f.Before != tc.mine || f.After != tc.theirs {
					t.Errorf("conflict field = %+v; want base, mine as before, theirs as after", f)
				}
			}
		})
	}
}

func TestThreeKeepsTheUsersOtherFields(t *testing.T) {
	base := tree(req("r", map[string]string{"body": "a", "header.x": "1"}))
	theirs := tree(req("r", map[string]string{"body": "b", "header.x": "1"}))
	mine := tree(req("r", map[string]string{"body": "a", "header.x": "mine"}))
	got := requests(diff.Three(base, theirs, mine))["r"]
	if got.Status != diff.Changed || len(got.Fields) != 1 || got.Fields[0].Field != "body" {
		t.Errorf("got %+v; only the body is a change, the user's header is theirs to keep", got)
	}
}

// The per-request cases in docs/import-engine.md.
func TestThreePerRequest(t *testing.T) {
	f := func(v string) map[string]string { return map[string]string{"url": v} }

	t.Run("in the spec, never imported", func(t *testing.T) {
		got := requests(diff.Three(tree(), tree(req("r", f("/r"))), tree()))
		if got["r"].Status != diff.Added {
			t.Errorf("status %s, want added", got["r"].Status)
		}
	})
	t.Run("gone from the spec", func(t *testing.T) {
		got := requests(diff.Three(tree(req("r", f("/r"))), tree(), tree(req("r", f("/r")))))
		if got["r"].Status != diff.Removed {
			t.Errorf("status %s, want removed", got["r"].Status)
		}
	})
	t.Run("deleted by the user, spec unchanged", func(t *testing.T) {
		got := requests(diff.Three(tree(req("r", f("/r"))), tree(req("r", f("/r"))), tree()))
		if _, shown := got["r"]; shown {
			t.Errorf("shown as %s; a deleted request stays deleted", got["r"].Status)
		}
	})
	t.Run("deleted by the user, spec changed it since", func(t *testing.T) {
		got := requests(diff.Three(tree(req("r", f("/r"))), tree(req("r", f("/r2"))), tree()))
		if got["r"].Status != diff.Added {
			t.Errorf("status %s, want added again", got["r"].Status)
		}
	})
	t.Run("made by the user", func(t *testing.T) {
		got := requests(diff.Three(tree(), tree(), tree(req("mine", f("/m")))))
		if _, shown := got["mine"]; shown {
			t.Error("a request that isn't from the spec is shown")
		}
	})
}

func TestTwoRequestsWithTheSameIDAreMatchedInOrder(t *testing.T) {
	before := tree(req("dup", map[string]string{"n": "1"}), req("dup", map[string]string{"n": "2"}))
	after := tree(req("dup", map[string]string{"n": "1"}), req("dup", map[string]string{"n": "3"}))
	var statuses []diff.Status
	for _, c := range diff.Two(before, after) {
		if c.Kind == "request" {
			statuses = append(statuses, c.Status)
		}
	}
	if !reflect.DeepEqual(statuses, []diff.Status{diff.Unchanged, diff.Changed}) {
		t.Errorf("statuses = %v", statuses)
	}
}

func TestLines(t *testing.T) {
	got := diff.Lines("a\nb\nc", "a\nB\nc\nd")
	want := []diff.Line{
		{Kind: diff.Same, Text: "a"},
		{Kind: diff.Del, Text: "b"},
		{Kind: diff.Add, Text: "B"},
		{Kind: diff.Same, Text: "c"},
		{Kind: diff.Add, Text: "d"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Lines = %+v", got)
	}
}

func TestAMultiLineChangeCarriesItsLines(t *testing.T) {
	got := requests(diff.Two(tree(req("r", map[string]string{"body": "a\nb"})), tree(req("r", map[string]string{"body": "a\nc"}))))
	if len(got["r"].Fields[0].Lines) == 0 {
		t.Error("a multi-line field change has no line diff")
	}
}
