package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const importSpec = `openapi: 3.0.3
info: {title: Pets API, version: "1"}
servers: [{url: https://api.example.com}]
paths:
  /pets:
    get: {tags: [pets], summary: List pets}
    post: {tags: [pets], summary: Add a pet}
`

func TestImportToolsOverTheRealProtocol(t *testing.T) {
	h := newHarness(t)
	session := h.connect()
	project := h.firstID(h.run("project.list", noInput{}))
	path := filepath.Join(t.TempDir(), "openapi.yaml")
	if err := os.WriteFile(path, []byte(importSpec), 0o644); err != nil {
		t.Fatal(err)
	}

	out, ok := callTool(t, session, "get_import_preview", map[string]any{"project_id": project, "path": path})
	if !ok || !strings.Contains(out, `"item_id":"GET /pets"`) || !strings.Contains(out, `"status":"added"`) {
		t.Fatalf("get_import_preview: ok=%v %s", ok, out)
	}
	if strings.Contains(out, `"catalog"`) {
		t.Error("the preview hands the client the catalog, which only import_collection needs")
	}

	out, ok = callTool(t, session, "import_collection", map[string]any{
		"project_id": project, "path": path, "picks": []map[string]any{{"item_id": "GET /pets"}},
	})
	if !ok || !strings.Contains(out, `"requests_created":1`) {
		t.Fatalf("import_collection with one pick: ok=%v %s", ok, out)
	}

	out, ok = callTool(t, session, "list_import_sources", map[string]any{"project_id": project})
	var sources []struct {
		ID       int64  `json:"id"`
		Location string `json:"location"`
	}
	if !ok || json.Unmarshal([]byte(out), &sources) != nil || len(sources) != 1 || sources[0].Location != path {
		t.Fatalf("list_import_sources: ok=%v %s", ok, out)
	}

	// A saved source by id: the imported request is unchanged, and the one
	// left unticked was dismissed with the import.
	out, ok = callTool(t, session, "get_import_preview", map[string]any{"project_id": project, "source_id": sources[0].ID})
	var preview struct {
		Review struct {
			Collections []struct {
				Items []struct {
					ItemID string `json:"item_id"`
					Status string `json:"status"`
				} `json:"items"`
			} `json:"collections"`
		} `json:"review"`
	}
	if !ok || json.Unmarshal([]byte(out), &preview) != nil {
		t.Fatalf("preview of the saved source: ok=%v %s", ok, out)
	}
	got := map[string]string{}
	for _, c := range preview.Review.Collections {
		for _, item := range c.Items {
			got[item.ItemID] = item.Status
		}
	}
	if len(got) != 1 || got["GET /pets"] != "unchanged" {
		t.Fatalf("saved source review = %v, want only GET /pets, unchanged", got)
	}

	if out, ok = callTool(t, session, "set_import_auto_sync", map[string]any{"source_id": sources[0].ID, "auto_sync": true}); !ok {
		t.Fatalf("set_import_auto_sync: %s", out)
	}
	if out, ok = callTool(t, session, "unlink_import_source", map[string]any{"source_id": sources[0].ID}); !ok {
		t.Fatalf("unlink_import_source: %s", out)
	}
}

func TestURLImportToolsAreOffByDefault(t *testing.T) {
	h := newHarness(t)
	session := h.connect()
	for _, name := range []string{"preview_import_url", "import_collection_url"} {
		if out, ok := callTool(t, session, name, map[string]any{"project_id": 1, "url": "https://api.example.com/openapi.json"}); ok {
			t.Errorf("%s ran while the external class is off: %s", name, out)
		}
	}
}
