package api

import (
	"encoding/json"
	"fmt"
)

// ExampleText turns a parsed example value into the text a request sends:
// strings as they are, anything else as indented JSON.
func ExampleText(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	default:
		data, err := json.MarshalIndent(t, "", "  ")
		if err != nil {
			return fmt.Sprint(t)
		}
		return string(data)
	}
}
