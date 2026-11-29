package requests

import (
	"database/sql"
	"encoding/json"

	"snap-rq/backend/commands"
	"snap-rq/backend/models"
)

func collectionName(tx *sql.Tx, id int64) string {
	var name string
	_ = tx.QueryRow(`SELECT name FROM collections WHERE id = ?`, id).Scan(&name)
	return name
}

// requestNames reads the requests' names, and the collection of the first.
func requestNames(tx *sql.Tx, ids []int64) (names []string, place string) {
	for i, id := range ids {
		var name string
		var collectionID int64
		if err := tx.QueryRow(`SELECT name, collection_id FROM http_requests WHERE id = ?`, id).
			Scan(&name, &collectionID); err != nil {
			continue
		}
		names = append(names, name)
		if i == 0 {
			place = collectionName(tx, collectionID)
		}
	}
	return names, place
}

func describeCreated(tx *sql.Tx, verb string, result json.RawMessage) commands.Description {
	var created []models.HttpRequest
	if json.Unmarshal(result, &created) != nil {
		var one models.HttpRequest
		if json.Unmarshal(result, &one) != nil {
			return commands.Description{}
		}
		created = []models.HttpRequest{one}
	}
	if len(created) == 0 {
		return commands.Description{}
	}
	names := make([]string, len(created))
	for i, r := range created {
		names[i] = r.Name
	}
	return commands.Description{
		Summary: verb + " " + commands.Subject(names, "request", "requests"),
		Place:   collectionName(tx, created[0].CollectionID),
	}
}

func (c Create) Describe(_, _, result json.RawMessage) commands.Description {
	return describeCreated(c.tx, "Created", result)
}

func (c CreateMany) Describe(_, _, result json.RawMessage) commands.Description {
	return describeCreated(c.tx, "Created", result)
}

func (c Duplicate) Describe(_, _, result json.RawMessage) commands.Description {
	return describeCreated(c.tx, "Duplicated", result)
}

func (c DuplicateMany) Describe(_, _, result json.RawMessage) commands.Description {
	return describeCreated(c.tx, "Duplicated", result)
}

func (c Delete) Describe(_, snapshot, _ json.RawMessage) commands.Description {
	var saved []savedRequest
	if json.Unmarshal(snapshot, &saved) != nil || len(saved) == 0 {
		return commands.Description{}
	}
	names := make([]string, len(saved))
	for i, one := range saved {
		names[i] = one.Request.Name
	}
	return commands.Description{
		Summary: "Deleted " + commands.Subject(names, "request", "requests"),
		Place:   collectionName(c.tx, saved[0].Request.CollectionID),
	}
}

// bulkVerbs words a bulk edit by the field it wrote.
var bulkVerbs = map[string]string{
	"name":      "Renamed",
	"url":       "Changed the URL of",
	"method":    "Changed the method of",
	"headers":   "Edited the headers of",
	"body":      "Edited the body of",
	"body_type": "Edited the body of",
	"body_form": "Edited the body of",
	"color":     "Changed the colour of",
}

func (c BulkSet) Describe(input, _, _ json.RawMessage) commands.Description {
	var in bulkSetInput
	if json.Unmarshal(input, &in) != nil {
		return commands.Description{}
	}
	verb, ok := bulkVerbs[in.Field]
	if !ok {
		verb = "Edited"
	}
	names, place := requestNames(c.tx, in.IDs)
	return commands.Description{Summary: verb + " " + commands.Subject(names, "request", "requests"), Place: place}
}

func (c EditMany) Describe(input, _, _ json.RawMessage) commands.Description {
	in, err := decodeEditMany(input)
	if err != nil {
		return commands.Description{}
	}
	var ids []int64
	seen := map[int64]bool{}
	for _, ch := range in.Changes {
		if !seen[ch.ID] {
			seen[ch.ID] = true
			ids = append(ids, ch.ID)
		}
	}
	names, place := requestNames(c.tx, ids)
	return commands.Description{Summary: "Edited " + commands.Subject(names, "request", "requests"), Place: place}
}

func (c Reorder) Describe(input, _, _ json.RawMessage) commands.Description {
	var in reorderInput
	if json.Unmarshal(input, &in) != nil {
		return commands.Description{}
	}
	return commands.Description{Summary: "Reordered requests", Place: collectionName(c.tx, in.CollectionID)}
}
