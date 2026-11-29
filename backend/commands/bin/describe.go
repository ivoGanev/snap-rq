package bin

import (
	"encoding/json"

	"snap-rq/backend/commands"
)

func (Restore) Describe(_, snapshot, _ json.RawMessage) commands.Description {
	var saved []savedBinRow
	if json.Unmarshal(snapshot, &saved) != nil {
		return commands.Description{}
	}
	names := make([]string, len(saved))
	for i, row := range saved {
		names[i] = row.Name
	}
	return commands.Description{
		Summary: "Restored " + commands.Subject(names, "request", "requests") + " from the bin",
		Place:   "Bin",
	}
}
