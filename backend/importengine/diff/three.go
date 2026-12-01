// Three-way compare for sync. For each request, matched by ID, it looks at
// three versions: base (the spec at the last import), theirs (the spec now)
// and mine (the request in SnapRQ).
//
// Per field: if the spec didn't change it, there is nothing to do; if only the
// spec changed it, it is a change to take; if both changed it differently, it
// is a conflict. A request only in the spec is added; one the spec dropped is
// removed (shown, never deleted); one the user deleted stays deleted unless
// the spec changed it since.

package diff

// Three compares base with theirs and with mine: what changed upstream
// (theirs) since base, and whether mine changed the same thing.
//
// A node only in mine, or only in base, is not reported: it never came from
// theirs. A node theirs removed is Removed. A node mine deleted is Added again
// only when theirs changed it since base.
func Three(base, theirs, mine Node) []Change {
	var out []Change
	three(nil, &base, &theirs, &mine, &out)
	return out
}

func three(parent []string, base, theirs, mine *Node, out *[]Change) {
	if theirs == nil && (base == nil || mine == nil) {
		return
	}
	n := first(theirs, mine, base)
	path := extend(parent, n.ID)
	c := Change{Path: path, Kind: n.Kind, Label: n.Label}

	switch {
	case theirs == nil:
		c.Status = Removed
	case mine == nil:
		c.Status = Added
		if base != nil && same(base, theirs) {
			return // deleted by mine, and nothing new upstream
		}
	default:
		c.Status = Unchanged
		for _, f := range fieldNames(base, theirs, mine) {
			b, t, m := get(base, f), get(theirs, f), get(mine, f)
			status := mergeField(base != nil, b, t, m)
			if status == Unchanged {
				continue
			}
			c.Fields = append(c.Fields, fieldChange(f, status, b, m, t))
			if status == Conflict || c.Status == Unchanged {
				c.Status = status
			}
		}
	}
	*out = append(*out, c)

	for _, g := range children(base, theirs, mine) {
		three(path, g[0], g[1], g[2], out)
	}
}

// mergeField decides one field. Without a base (a request that was there
// before syncing), a difference is offered as a change, not a conflict:
// there is no way to tell who changed it.
func mergeField(hasBase bool, base, theirs, mine value) Status {
	switch {
	case theirs == mine:
		return Unchanged
	case !hasBase:
		return Changed
	case theirs == base:
		return Unchanged // only mine changed it
	case mine == base:
		return Changed
	default:
		return Conflict
	}
}

func same(a, b *Node) bool {
	for _, f := range fieldNames(a, b) {
		if get(a, f) != get(b, f) {
			return false
		}
	}
	return true
}
