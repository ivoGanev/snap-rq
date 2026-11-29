package variables

import (
	"database/sql"
	"encoding/json"

	"snap-rq/backend/commands"
	"snap-rq/backend/models"
)

func environmentName(tx *sql.Tx, id int64) string {
	var name string
	_ = tx.QueryRow(`SELECT name FROM environments WHERE id = ?`, id).Scan(&name)
	return name
}

func (c Create) Describe(input, _, _ json.RawMessage) commands.Description {
	var in struct {
		EnvironmentID int64  `json:"environment_id"`
		Key           string `json:"key"`
	}
	if json.Unmarshal(input, &in) != nil {
		return commands.Description{}
	}
	return commands.Description{Summary: "Added variable " + commands.Quote(in.Key), Place: environmentName(c.tx, in.EnvironmentID)}
}

func (c Delete) Describe(_, snapshot, _ json.RawMessage) commands.Description {
	var saved models.EnvironmentVariable
	if json.Unmarshal(snapshot, &saved) != nil {
		return commands.Description{}
	}
	return commands.Description{Summary: "Deleted variable " + commands.Quote(saved.Key), Place: environmentName(c.tx, saved.EnvironmentID)}
}
