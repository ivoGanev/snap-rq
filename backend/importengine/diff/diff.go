// Package diff compares trees of nodes. It knows nothing about requests, specs
// or formats: a model describes itself as a tree of Nodes (an ID, a label,
// flat fields, children) and gets compared.
//
// Matching is by ID, never by position or name. Two compares two versions;
// Three is the sync review (base, theirs, mine); Lines is the line diff shown
// for multi-line values such as bodies.
package diff

import (
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Node is anything that can be compared: a folder, a request, an operation.
type Node struct {
	ID    string // stable identity among its siblings
	Kind  string // "folder", "request", "operation"; for display only
	Label string
	// Fields are flattened values: "method", "header.authorization", "body.text".
	Fields   map[string]string
	Children []Node
}

// Diffable is implemented by any model that wants to be compared.
type Diffable interface {
	DiffTree() Node
}

type Status string

const (
	Added     Status = "added"
	Removed   Status = "removed"
	Changed   Status = "changed"
	Conflict  Status = "conflict"
	Unchanged Status = "unchanged"
)

// Change is one node's outcome. Every compared node gets one, unchanged ones
// included, so a caller can list them too.
type Change struct {
	Path   []string      `json:"path"` // node IDs from the root down to this node
	Kind   string        `json:"kind"`
	Label  string        `json:"label"`
	Status Status        `json:"status"`
	Fields []FieldChange `json:"fields,omitempty"`
}

// FieldChange is one field that differs. In Two, Before and After are the
// two versions. In Three, Base is the common ancestor, Before is mine and
// After is theirs.
type FieldChange struct {
	Field  string `json:"field"`
	Status Status `json:"status"`
	Base   string `json:"base,omitempty"`
	Before string `json:"before"`
	After  string `json:"after"`
	Lines  []Line `json:"lines,omitempty"`
}

// value is a field's value and whether the node has the field at all.
type value struct {
	text string
	set  bool
}

func get(n *Node, field string) value {
	if n == nil {
		return value{}
	}
	v, ok := n.Fields[field]
	return value{v, ok}
}

func fieldNames(nodes ...*Node) []string {
	seen := map[string]bool{}
	for _, n := range nodes {
		if n == nil {
			continue
		}
		for k := range n.Fields {
			seen[k] = true
		}
	}
	names := make([]string, 0, len(seen))
	for k := range seen {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

func fieldChange(field string, status Status, base, before, after value) FieldChange {
	fc := FieldChange{Field: field, Status: status, Base: base.text, Before: before.text, After: after.text}
	if strings.Contains(before.text, "\n") || strings.Contains(after.text, "\n") {
		fc.Lines = Lines(before.text, after.text)
	}
	return fc
}

// children pairs up the children of several versions of a node by ID. A
// repeated ID among siblings is told apart by how often it has appeared, so
// two children sharing an ID are still matched one to one.
func children(nodes ...*Node) [][]*Node {
	index := map[string]int{}
	var groups [][]*Node
	for i, n := range nodes {
		if n == nil {
			continue
		}
		seen := map[string]int{}
		for j := range n.Children {
			c := &n.Children[j]
			key := c.ID
			if k := seen[c.ID]; k > 0 {
				key += "#" + strconv.Itoa(k)
			}
			seen[c.ID]++
			at, ok := index[key]
			if !ok {
				at = len(groups)
				index[key] = at
				groups = append(groups, make([]*Node, len(nodes)))
			}
			groups[at][i] = c
		}
	}
	return groups
}

func first(nodes ...*Node) *Node {
	for _, n := range nodes {
		if n != nil {
			return n
		}
	}
	return nil
}

func extend(path []string, id string) []string {
	return append(slices.Clip(path), id)
}
