package openapisync

import (
	"context"

	"snap-rq/backend/commands/openapi"
)

// State is what is stored per source between checks.
type State struct {
	Version Version `json:"version"`
	// AppliedPlanHash is the plan the project was last synced to.
	AppliedPlanHash string `json:"applied_plan_hash"`
}

// Result is one check's outcome. Pending is set when the spec now describes
// different requests from the ones last applied.
type Result struct {
	State   State
	Pending *openapi.Plan
}

// Check fetches a source and reports whether its requests differ from the
// last applied ones. Only Plan.Hash decides: a spec whose bytes changed but
// whose requests didn't (formatting, descriptions) is not pending.
func Check(ctx context.Context, src Source, st State) (Result, error) {
	f, err := src.Fetch(ctx, st.Version)
	if err != nil {
		return Result{State: st}, err
	}
	if f.Unchanged {
		st.Version = f.Version
		return Result{State: st}, nil
	}
	plan, err := openapi.PlanFromData(f.Docs)
	if err != nil {
		// The version stays old, so a fixed spec is fetched and parsed again.
		return Result{State: st}, err
	}
	st.Version = f.Version
	if plan.Hash() == st.AppliedPlanHash {
		return Result{State: st}, nil
	}
	return Result{State: st, Pending: &plan}, nil
}
