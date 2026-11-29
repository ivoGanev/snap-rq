package groups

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

// collectionOfRequest is where the request is after the run.
func collectionOfRequest(tx *sql.Tx, requestID int64) string {
	var name string
	_ = tx.QueryRow(`SELECT c.name FROM http_requests r JOIN collections c ON c.id = r.collection_id WHERE r.id = ?`,
		requestID).Scan(&name)
	return name
}

func groupName(name string) string {
	if name == "" {
		return "a group"
	}
	return "group " + commands.Quote(name)
}

func (c Create) Describe(input, _, result json.RawMessage) commands.Description {
	var in createInput
	var out createResult
	if json.Unmarshal(input, &in) != nil || json.Unmarshal(result, &out) != nil {
		return commands.Description{}
	}
	return commands.Description{
		Summary: "Grouped " + commands.Count(len(in.RequestIDs), "request", "requests") + " into " + groupName(out.Name),
		Place:   collectionName(c.tx, in.CollectionID),
	}
}

func (c Delete) Describe(_, snapshot, _ json.RawMessage) commands.Description {
	var saved deleteSnapshot
	if json.Unmarshal(snapshot, &saved) != nil {
		return commands.Description{}
	}
	return commands.Description{
		Summary: "Ungrouped " + groupName(saved.Group.Name),
		Place:   collectionName(c.tx, saved.Group.CollectionID),
	}
}

func (c Update) Describe(_, snapshot, result json.RawMessage) commands.Description {
	var before, after models.RequestGroup
	if json.Unmarshal(snapshot, &before) != nil || json.Unmarshal(result, &after) != nil {
		return commands.Description{}
	}
	summary := "Changed the colour of " + groupName(after.Name)
	if before.Name != after.Name {
		summary = "Renamed " + groupName(before.Name) + " to " + commands.Quote(after.Name)
	}
	return commands.Description{Summary: summary, Place: collectionName(c.tx, after.CollectionID)}
}

func (c SetRequests) Describe(input, _, _ json.RawMessage) commands.Description {
	var in setRequestsInput
	if json.Unmarshal(input, &in) != nil {
		return commands.Description{}
	}
	moved := commands.Count(len(in.RequestIDs), "request", "requests")
	if in.GroupID == 0 {
		return commands.Description{Summary: "Took " + moved + " out of their group", Place: c.placeOf(in.RequestIDs)}
	}
	g, err := queryGroup(c.tx, in.GroupID)
	if err != nil {
		return commands.Description{Summary: "Moved " + moved + " to a group", Place: c.placeOf(in.RequestIDs)}
	}
	return commands.Description{Summary: "Moved " + moved + " to " + groupName(g.Name), Place: collectionName(c.tx, g.CollectionID)}
}

func (c SetRequests) placeOf(ids []int64) string {
	if len(ids) == 0 {
		return ""
	}
	return collectionOfRequest(c.tx, ids[0])
}

func (c Arrange) Describe(input, _, _ json.RawMessage) commands.Description {
	var in arrangeInput
	if json.Unmarshal(input, &in) != nil {
		return commands.Description{}
	}
	return commands.Description{Summary: "Rearranged requests", Place: collectionName(c.tx, in.CollectionID)}
}

func (c MoveToCollection) Describe(input, _, _ json.RawMessage) commands.Description {
	var in moveInput
	if json.Unmarshal(input, &in) != nil {
		return commands.Description{}
	}
	var what string
	switch {
	case len(in.GroupIDs) > 0 && len(in.RequestIDs) == 0:
		what = commands.Count(len(in.GroupIDs), "group", "groups")
	case len(in.GroupIDs) == 0:
		what = commands.Count(len(in.RequestIDs), "request", "requests")
	default:
		what = commands.Count(len(in.GroupIDs), "group", "groups") + " and " +
			commands.Count(len(in.RequestIDs), "request", "requests")
	}
	target := collectionName(c.tx, in.CollectionID)
	return commands.Description{Summary: "Moved " + what + " to " + commands.Quote(target), Place: target}
}
