// How the review is built: the user's linked requests are put in the same
// folders the spec has them in, so a request moved to another collection still
// matches; the three-way compare runs; the result is grouped by collection for
// the dialog.

package importer

import (
	"strings"

	"snap-rq/backend/importengine/catalog"
	"snap-rq/backend/importengine/diff"
	"snap-rq/backend/importmap"
	"snap-rq/backend/repository"
)

// Review is what the import dialog shows: per collection, each request the
// source has and what importing it would do.
type Review struct {
	SourceID    int64              `json:"source_id"` // 0 until the source is saved by an import
	Collections []ReviewCollection `json:"collections"`
}

type ReviewCollection struct {
	Name   string       `json:"name"`
	Exists bool         `json:"exists"` // the project already has a collection with this name
	Items  []ReviewItem `json:"items"`
}

type ReviewItem struct {
	ItemID string             `json:"item_id"`
	Method string             `json:"method"`
	Name   string             `json:"name"`
	URL    string             `json:"url"`
	Status diff.Status        `json:"status"`
	Fields []diff.FieldChange `json:"fields,omitempty"`
}

// compared is everything a review and an apply work from.
type compared struct {
	theirs  *catalog.Catalog
	mine    *catalog.Catalog
	linked  map[catalog.ItemID]repository.ImportedRequest
	changes []diff.Change
}

// compare diffs the incoming catalog with the snapshot and with the requests
// the source's earlier imports made.
func compare(imports repository.Imports, sourceID int64, incoming *catalog.Catalog) (compared, error) {
	theirs := importmap.Normalise(incoming)
	base := &catalog.Catalog{}
	if sourceID != 0 {
		src, err := imports.Source(sourceID, repository.KeepEncrypted)
		if err != nil {
			return compared{}, err
		}
		base = src.Snapshot
	}
	rows, err := imports.LinkedRequests(sourceID)
	if err != nil {
		return compared{}, err
	}
	linked := map[catalog.ItemID]repository.ImportedRequest{}
	for _, row := range rows {
		if row.ItemID != "" {
			linked[row.ItemID] = row
		}
	}
	mine := arrange(linked, theirs, base)
	changes := diff.Three(base.DiffTree(), theirs.DiffTree(), mine.DiffTree())
	return compared{theirs: theirs, mine: mine, linked: linked, changes: changes}, nil
}

// arrange puts the linked requests in the folders the source has them in, so
// a request the user moved to another collection still matches its item.
func arrange(linked map[catalog.ItemID]repository.ImportedRequest, theirs, base *catalog.Catalog) *catalog.Catalog {
	mine := &catalog.Catalog{Title: theirs.Title}
	for id, row := range linked {
		folders := []string{row.CollectionName}
		if _, path, ok := theirs.Find(id); ok {
			folders = path
		} else if _, path, ok := base.Find(id); ok {
			folders = path
		}
		f := folderAt(&mine.Folders, folders)
		f.Requests = append(f.Requests, importmap.FromRequest(row.Request, id))
	}
	mine.Sort()
	return mine
}

func folderAt(folders *[]catalog.Folder, path []string) *catalog.Folder {
	for i := range *folders {
		if (*folders)[i].Name == path[0] {
			if len(path) == 1 {
				return &(*folders)[i]
			}
			return folderAt(&(*folders)[i].Folders, path[1:])
		}
	}
	*folders = append(*folders, catalog.Folder{Name: path[0]})
	last := &(*folders)[len(*folders)-1]
	if len(path) == 1 {
		return last
	}
	return folderAt(&last.Folders, path[1:])
}

func (c compared) review(sourceID int64, collectionNames map[string]bool) Review {
	rev := Review{SourceID: sourceID}
	at := map[string]int{}
	for _, ch := range c.changes {
		if ch.Kind != "request" || len(ch.Path) < 3 {
			continue
		}
		collection := strings.TrimPrefix(ch.Path[1], "folder:")
		i, ok := at[collection]
		if !ok {
			i = len(rev.Collections)
			at[collection] = i
			rev.Collections = append(rev.Collections, ReviewCollection{
				Name: collection, Exists: collectionNames[strings.ToLower(collection)], Items: []ReviewItem{},
			})
		}
		id := catalog.ItemID(ch.Path[len(ch.Path)-1])
		r, _, ok := c.theirs.Find(id)
		if !ok {
			r, _, _ = c.mine.Find(id)
		}
		rev.Collections[i].Items = append(rev.Collections[i].Items, ReviewItem{
			ItemID: string(id), Method: r.Method, Name: r.Name, URL: r.URL, Status: ch.Status, Fields: ch.Fields,
		})
	}
	if rev.Collections == nil {
		rev.Collections = []ReviewCollection{}
	}
	return rev
}
