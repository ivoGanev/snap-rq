package collections

import (
	"encoding/json"

	"snap-rq/backend/commands"
	"snap-rq/backend/models"
)

func (Create) Describe(_, _, result json.RawMessage) commands.Description {
	var created models.Collection
	if json.Unmarshal(result, &created) != nil {
		return commands.Description{}
	}
	return commands.Description{Summary: "Created collection " + commands.Quote(created.Name), Place: created.Name}
}

func (Update) Describe(input, snapshot, _ json.RawMessage) commands.Description {
	var before, after models.Collection
	if json.Unmarshal(snapshot, &before) != nil || json.Unmarshal(input, &after) != nil {
		return commands.Description{}
	}
	return commands.Description{
		Summary: "Renamed collection " + commands.Quote(before.Name) + " to " + commands.Quote(after.Name),
		Place:   after.Name,
	}
}

func (c SetAppearance) Describe(input, _, _ json.RawMessage) commands.Description {
	var in struct {
		CollectionID int64 `json:"collection_id"`
	}
	if json.Unmarshal(input, &in) != nil {
		return commands.Description{}
	}
	var name string
	_ = c.tx.QueryRow(`SELECT name FROM collections WHERE id = ?`, in.CollectionID).Scan(&name)
	return commands.Description{Summary: "Changed the icon of collection " + commands.Quote(name), Place: name}
}
