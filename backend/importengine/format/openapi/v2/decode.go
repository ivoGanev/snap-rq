// Package v2 reads Swagger / OpenAPI 2.0. It converts the document to 3.0
// and reads it like any 3.0 spec, so both versions import the same way.
// 2.0 is read-only: exports are written as OpenAPI 3.
package v2

import (
	"github.com/getkin/kin-openapi/openapi2"
	"github.com/getkin/kin-openapi/openapi2conv"
	"github.com/getkin/kin-openapi/openapi3"

	"snap-rq/backend/importengine/format/openapi/api"
	"snap-rq/backend/importengine/format/openapi/v3"
)

func Decode(data []byte) (*api.API, error) {
	var doc2 openapi2.T
	if err := openapi2.UnmarshalFromData(data, &doc2); err != nil {
		return nil, err
	}
	doc3, err := openapi2conv.ToV3(&doc2)
	if err != nil {
		return nil, err
	}
	loader := openapi3.NewLoader()
	loader.IsExternalRefsAllowed = false
	if err := loader.ResolveRefsIn(doc3, nil); err != nil {
		return nil, err
	}
	return v3.FromDoc(doc3), nil
}
