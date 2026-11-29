package scripts

import (
	"encoding/json"

	"snap-rq/backend/commands"
)

const scriptsPlace = "Scripts"

func scriptName(name string) string { return "script " + commands.Quote(name) }

func (Attach) Describe(input, _, _ json.RawMessage) commands.Description {
	var in attachInput
	if json.Unmarshal(input, &in) != nil {
		return commands.Description{}
	}
	return commands.Description{Summary: "Attached " + scriptName(in.ScriptName), Place: scriptsPlace}
}

func (Detach) Describe(input, _, _ json.RawMessage) commands.Description {
	var in detachInput
	if json.Unmarshal(input, &in) != nil {
		return commands.Description{}
	}
	return commands.Description{Summary: "Detached " + scriptName(in.ScriptName), Place: scriptsPlace}
}

func (Delete) Describe(input, _, _ json.RawMessage) commands.Description {
	var in scriptRef
	if json.Unmarshal(input, &in) != nil {
		return commands.Description{}
	}
	return commands.Description{Summary: "Deleted " + scriptName(in.ScriptName), Place: scriptsPlace}
}

func (Rename) Describe(input, _, _ json.RawMessage) commands.Description {
	var in renameInput
	if json.Unmarshal(input, &in) != nil {
		return commands.Description{}
	}
	return commands.Description{
		Summary: "Renamed " + scriptName(in.OldName) + " to " + commands.Quote(in.NewName),
		Place:   scriptsPlace,
	}
}
