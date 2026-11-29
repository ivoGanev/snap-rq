package environments

import (
	"encoding/json"

	"snap-rq/backend/commands"
	"snap-rq/backend/models"
)

const environmentsPlace = "Environments"

func environmentName(name string) string { return "environment " + commands.Quote(name) }

func (Create) Describe(_, _, result json.RawMessage) commands.Description {
	var env models.Environment
	if json.Unmarshal(result, &env) != nil {
		return commands.Description{}
	}
	return commands.Description{Summary: "Created " + environmentName(env.Name), Place: environmentsPlace}
}

func (Delete) Describe(_, snapshot, _ json.RawMessage) commands.Description {
	var saved savedEnvironment
	if json.Unmarshal(snapshot, &saved) != nil {
		return commands.Description{}
	}
	return commands.Description{Summary: "Deleted " + environmentName(saved.Environment.Name), Place: environmentsPlace}
}

func (Update) Describe(input, snapshot, _ json.RawMessage) commands.Description {
	var before, after models.Environment
	if json.Unmarshal(snapshot, &before) != nil || json.Unmarshal(input, &after) != nil {
		return commands.Description{}
	}
	return commands.Description{
		Summary: "Renamed " + environmentName(before.Name) + " to " + commands.Quote(after.Name),
		Place:   environmentsPlace,
	}
}
