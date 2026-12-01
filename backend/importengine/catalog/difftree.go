package catalog

import (
	"sort"
	"strconv"
	"strings"

	"snap-rq/backend/importengine/diff"
)

// DiffTree describes the catalog for the diff: folders by name, requests by ID.
func (c *Catalog) DiffTree() diff.Node {
	root := diff.Node{ID: "root", Kind: "catalog", Label: c.Title}
	for _, f := range c.Folders {
		root.Children = append(root.Children, f.node())
	}
	return root
}

func (f Folder) node() diff.Node {
	n := diff.Node{ID: "folder:" + f.Name, Kind: "folder", Label: f.Name}
	for _, sub := range f.Folders {
		n.Children = append(n.Children, sub.node())
	}
	for _, r := range f.Requests {
		n.Children = append(n.Children, r.node())
	}
	return n
}

func (r Request) node() diff.Node {
	fields := map[string]string{
		"name":      r.Name,
		"method":    r.Method,
		"url":       r.URL,
		"body.type": string(r.Body.Type),
	}
	if r.Body.Text != "" {
		fields["body.text"] = r.Body.Text
	}
	indexed(fields, "header.", r.Headers)
	indexed(fields, "body.field.", r.Body.Fields)
	if r.Auth != nil {
		fields["auth.type"] = r.Auth.Type
		fields["auth.in"] = r.Auth.In
		fields["auth.name"] = r.Auth.Name
		fields["auth.value"] = r.Auth.Value
	}
	for name, v := range r.Variables {
		fields["var."+name] = v
	}
	return diff.Node{ID: string(r.ID), Kind: "request", Label: r.Name, Fields: fields}
}

// indexed flattens name/value pairs into fields. Header names are compared
// case-insensitively; a repeated name gets "#2", "#3" in the order it appears.
func indexed(fields map[string]string, prefix string, pairs []Header) {
	seen := map[string]int{}
	for _, p := range pairs {
		key := strings.ToLower(strings.TrimSpace(p.Name))
		seen[key]++
		if n := seen[key]; n > 1 {
			key += "#" + strconv.Itoa(n)
		}
		fields[prefix+key] = p.Value
	}
}

// Sort orders folders by name and requests by URL then method, so the same
// input always gives the same catalog.
func (c *Catalog) Sort() {
	sortFolders(c.Folders)
}

func sortFolders(folders []Folder) {
	sort.SliceStable(folders, func(i, j int) bool { return folders[i].Name < folders[j].Name })
	for i := range folders {
		reqs := folders[i].Requests
		sort.SliceStable(reqs, func(a, b int) bool {
			if reqs[a].URL != reqs[b].URL {
				return reqs[a].URL < reqs[b].URL
			}
			return reqs[a].Method < reqs[b].Method
		})
		sortFolders(folders[i].Folders)
	}
}
