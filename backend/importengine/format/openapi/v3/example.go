package v3

import (
	"maps"

	"github.com/getkin/kin-openapi/openapi3"
)

// Deep enough for real request bodies; deeper nesting is left out.
const maxExampleDepth = 8

// exampleFor builds a value from a schema when the spec gives no example:
// the schema's example, default or first enum value, else a placeholder by
// type, following refs, allOf and the first of oneOf / anyOf. A schema that
// refers back to itself stops at the second visit.
func exampleFor(ref *openapi3.SchemaRef) any {
	return build(ref, map[*openapi3.Schema]bool{}, 0)
}

func build(ref *openapi3.SchemaRef, path map[*openapi3.Schema]bool, depth int) any {
	if ref == nil || ref.Value == nil || depth > maxExampleDepth {
		return nil
	}
	s := ref.Value
	if path[s] {
		return nil
	}
	path[s] = true
	defer delete(path, s)

	switch {
	case s.Example != nil:
		return s.Example
	case s.Default != nil:
		return s.Default
	case len(s.Enum) > 0:
		return s.Enum[0]
	case len(s.AllOf) > 0:
		merged := map[string]any{}
		for _, part := range s.AllOf {
			if obj, ok := build(part, path, depth+1).(map[string]any); ok {
				maps.Copy(merged, obj)
			}
		}
		maps.Copy(merged, properties(s, path, depth))
		return merged
	case len(s.OneOf) > 0:
		return build(s.OneOf[0], path, depth+1)
	case len(s.AnyOf) > 0:
		return build(s.AnyOf[0], path, depth+1)
	}

	switch {
	case s.Type.Is("object") || len(s.Properties) > 0:
		return properties(s, path, depth)
	case s.Type.Is("array"):
		if item := build(s.Items, path, depth+1); item != nil {
			return []any{item}
		}
		return []any{}
	case s.Type.Is("string"):
		return stringFor(s.Format)
	case s.Type.Is("integer"), s.Type.Is("number"):
		return 0
	case s.Type.Is("boolean"):
		return false
	}
	return nil
}

func properties(s *openapi3.Schema, path map[*openapi3.Schema]bool, depth int) map[string]any {
	obj := map[string]any{}
	for name, prop := range s.Properties {
		if prop != nil && prop.Value != nil && prop.Value.ReadOnly {
			continue // the server sets it; a request doesn't send it
		}
		if v := build(prop, path, depth+1); v != nil {
			obj[name] = v
		}
	}
	return obj
}

func stringFor(format string) string {
	switch format {
	case "date-time":
		return "2024-01-01T00:00:00Z"
	case "date":
		return "2024-01-01"
	case "email":
		return "user@example.com"
	case "uuid":
		return "00000000-0000-0000-0000-000000000000"
	case "uri", "url":
		return "https://example.com"
	default:
		return "string"
	}
}
