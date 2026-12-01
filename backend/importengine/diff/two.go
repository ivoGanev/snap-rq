package diff

// Two compares two versions of a tree.
func Two(before, after Node) []Change {
	var out []Change
	two(nil, &before, &after, &out)
	return out
}

func two(parent []string, before, after *Node, out *[]Change) {
	n := first(after, before)
	path := extend(parent, n.ID)
	c := Change{Path: path, Kind: n.Kind, Label: n.Label}
	switch {
	case before == nil:
		c.Status = Added
	case after == nil:
		c.Status = Removed
	default:
		c.Status = Unchanged
	}
	for _, f := range fieldNames(before, after) {
		b, a := get(before, f), get(after, f)
		if b == a {
			continue
		}
		status := Changed
		switch {
		case !b.set:
			status = Added
		case !a.set:
			status = Removed
		}
		c.Fields = append(c.Fields, fieldChange(f, status, value{}, b, a))
	}
	if c.Status == Unchanged && len(c.Fields) > 0 {
		c.Status = Changed
	}
	*out = append(*out, c)

	for _, pair := range children(before, after) {
		two(path, pair[0], pair[1], out)
	}
}
