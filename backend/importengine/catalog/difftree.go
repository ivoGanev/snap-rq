package catalog

import (
	"sort"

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

// FolderID is the diff ID of a top-level folder.
func FolderID(name string) string { return "folder:" + name }

func (f Folder) node() diff.Node {
	n := diff.Node{ID: FolderID(f.Name), Kind: "folder", Label: f.Name}
	for _, sub := range f.Folders {
		n.Children = append(n.Children, sub.node())
	}
	for _, r := range f.Requests {
		n.Children = append(n.Children, diff.Node{ID: string(r.ID), Kind: "request", Label: r.Name, Fields: r.Fields()})
	}
	return n
}

// Find returns the request with the given ID and the names of the folders it
// is in.
func (c *Catalog) Find(id ItemID) (Request, []string, bool) {
	var found Request
	var path []string
	ok := false
	c.Walk(func(folders []string, r Request) {
		if !ok && r.ID == id {
			found, path, ok = r, folders, true
		}
	})
	return found, path, ok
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
