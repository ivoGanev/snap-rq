package openapisync

import (
	"context"

	"snap-rq/backend/commands/openapi"
)

// State is what is stored per source between checks.
type State struct {
	ContentHash string `json:"content_hash"`
	// PlanHash is of the plan last applied to the project.
	PlanHash string `json:"plan_hash"`
}

// Check reads a source and returns the plan when the bytes changed since the
// last check and its requests differ from the last applied ones. A plan is
// returned once: the caller keeps it as pending until the user reviews it.
func Check(ctx context.Context, src Source, st State) (State, *openapi.Plan, error) {
	docs, err := src.Read(ctx)
	if err != nil {
		return st, nil, err
	}
	content := openapi.HashDocs(docs)
	if content == st.ContentHash {
		return st, nil, nil
	}
	plan, err := openapi.PlanFromData(docs)
	if err != nil {
		return st, nil, err
	}
	st.ContentHash = content
	if plan.Hash() == st.PlanHash {
		return st, nil, nil
	}
	return st, &plan, nil
}
