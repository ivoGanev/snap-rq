package api

import (
	"strconv"
	"strings"

	"snap-rq/backend/importengine/diff"
)

// DiffTree describes the API for a spec-to-spec diff: one node per operation.
func (a *API) DiffTree() diff.Node {
	root := diff.Node{ID: "root", Kind: "api", Label: a.Title}
	for _, op := range a.Operations {
		root.Children = append(root.Children, op.node())
	}
	return root
}

func (op Operation) node() diff.Node {
	f := map[string]string{
		"method":     op.Method,
		"path":       op.Path,
		"summary":    op.Summary,
		"tags":       strings.Join(op.Tags, ", "),
		"security":   strings.Join(op.Security, ", "),
		"deprecated": strconv.FormatBool(op.Deprecated),
	}
	if len(op.Servers) > 0 {
		f["server"] = op.Servers[0].URL
	}
	for _, p := range op.Parameters {
		key := "param." + string(p.In) + "." + p.Name
		f[key] = "optional"
		if p.Required {
			f[key] = "required"
		}
		if p.Example != "" {
			f[key+".example"] = p.Example
		}
	}
	if op.Body != nil {
		f["body.media_type"] = op.Body.MediaType
		f["body.example"] = op.Body.Example
		f["body.fields"] = strings.Join(op.Body.Fields, ", ")
	}
	label := op.Summary
	if label == "" {
		label = string(op.ID)
	}
	return diff.Node{ID: string(op.ID), Kind: "operation", Label: label, Fields: f}
}
