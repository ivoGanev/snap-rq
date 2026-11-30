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

// PlanFromData builds one plan from spec documents keyed by file name.
// With several documents, ones that aren't OpenAPI are skipped and
// collections with the same name are merged.
func PlanFromData(docs map[string][]byte) (Plan, error) {
	byTag := map[string]*collectionSeed{}
	for _, name := range sortedNames(docs) {
		// External refs stay off: a spec must not make the app read other files or URLs.
		loader := openapi3.Loader{IsExternalRefsAllowed: false}
		doc, err := loader.LoadFromData(docs[name])
		if err == nil && doc.OpenAPI == "" {
			err = fmt.Errorf(`no "openapi" version field`)
		}
		if err != nil {
			if len(docs) == 1 {
				return Plan{}, fmt.Errorf("parsing openapi: %w", err)
			}
			continue
		}
		if doc.Paths != nil {
			addOperations(byTag, doc)
		}
	}
	if len(byTag) == 0 {
		return Plan{}, fmt.Errorf("this spec has no paths, nothing to import")
	}
	return sortedPlan(byTag), nil
}

// Hash changes only when the requests would: formatting, key order and
// descriptions that don't reach a request leave it the same.
func (p importPlan) Hash() string {
	data, _ := json.Marshal(p)
	return hashBytes(data)
}

// HashDocs identifies the documents' exact bytes and names.
func HashDocs(docs map[string][]byte) string {
	h := sha256.New()
	for _, name := range sortedNames(docs) {
		fmt.Fprintf(h, "%s\x00%d\x00", name, len(docs[name]))
		h.Write(docs[name])
	}
	return hex.EncodeToString(h.Sum(nil))
}

func hashBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func sortedNames(docs map[string][]byte) []string {
	names := make([]string, 0, len(docs))
	for name := range docs {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
