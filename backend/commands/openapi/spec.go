package openapi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/getkin/kin-openapi/openapi3"
)

// Plan is the collections and requests a spec describes.
type Plan = importPlan

// PlanFromData builds one plan from spec documents, keyed by file name.
// Documents that aren't OpenAPI are skipped, so a folder can hold other files.
// Collections with the same name in several documents are merged.
func PlanFromData(docs map[string][]byte) (Plan, error) {
	names := make([]string, 0, len(docs))
	for name := range docs {
		names = append(names, name)
	}
	sort.Strings(names)

	byTag := map[string]*collectionSeed{}
	specs := 0
	for _, name := range names {
		// External refs stay off: a spec must not make the app fetch other files or URLs.
		loader := openapi3.Loader{IsExternalRefsAllowed: false}
		doc, err := loader.LoadFromData(docs[name])
		if err != nil || doc.OpenAPI == "" {
			if len(docs) == 1 {
				return Plan{}, fmt.Errorf("parsing openapi %s: %w", name, notASpec(err))
			}
			continue
		}
		if doc.Paths == nil || doc.Paths.Len() == 0 {
			continue
		}
		addOperations(byTag, doc)
		specs++
	}
	if specs == 0 {
		return Plan{}, fmt.Errorf("no OpenAPI spec with paths found")
	}
	return sortedPlan(byTag), nil
}

// Hash identifies what the plan would create. Formatting, key order and
// descriptions that don't reach a request leave it unchanged.
func (p importPlan) Hash() string {
	data, _ := json.Marshal(p)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func notASpec(err error) error {
	if err != nil {
		return err
	}
	return fmt.Errorf(`no "openapi" version field`)
}
