package mcp

import (
	"reflect"
	"sort"
	"strings"
	"testing"
)

// TestExposedToolNames is the allowlist test: adding a tool means changing
// this list on purpose.
func TestExposedToolNames(t *testing.T) {
	want := []string{
		"add_to_favourite", "attach_script", "bulk_edit_requests", "create_collection", "create_favourite",
		"create_request", "create_requests", "delete_requests", "detach_script", "duplicate_request", "edit_request_content", "get_import_preview", "get_request", "import_collection", "import_collection_url",
		"list_collections", "list_environments", "list_favourites", "list_import_sources", "list_profiles", "list_projects", "list_recent_requests", "list_requests",
		"list_responses", "list_script_requests", "list_scripts", "list_trash", "list_variables", "move_requests", "preview_import_url",
		"remove_from_favourite", "rename_collection", "rename_favourite", "rename_script",
		"reorder_favourite_requests", "reorder_requests", "reorder_script_requests",
		"restore_from_trash", "select_environment", "set_favourite_request_colors", "set_import_auto_sync", "set_script_request_colors", "unlink_import_source",
	}
	var got []string
	for _, m := range Catalog {
		got = append(got, m.Name)
	}
	sort.Strings(got)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("exposed tools changed:\n got %v\nwant %v", got, want)
	}
}

func commandsOf(catalog []ToolMeta) []string {
	var out []string
	for _, m := range catalog {
		out = append(out, m.Command)
	}
	return out
}

func TestCatalogIsValid(t *testing.T) {
	if err := validate(Catalog, commandsOf(Catalog)); err != nil {
		t.Fatal(err)
	}
}

func TestNoToolCallsANeverExposedCommand(t *testing.T) {
	for _, m := range Catalog {
		for _, banned := range NeverExposed {
			if m.Command == banned {
				t.Errorf("tool %s calls %s", m.Name, banned)
			}
		}
	}
}

func TestOnlyShippedClassesAreAvailable(t *testing.T) {
	for _, m := range Catalog {
		switch m.Risk {
		case RiskRead, RiskOrganize, RiskContent, RiskExternal:
		default:
			t.Errorf("%s is %s; that class has no tools yet", m.Name, m.Risk)
		}
		isQuery := strings.HasPrefix(m.Name, "list_") || strings.HasPrefix(m.Name, "get_")
		if isQuery != (m.Risk == RiskRead) {
			t.Errorf("%s: query-named tools must be read, and only they", m.Name)
		}
	}
}

// What a request sends can only be changed through the content class, and
// every tool that does so asks the user first.
func TestContentToolsAskFirst(t *testing.T) {
	meta, ok := metaFor("edit_request_content")
	if !ok || meta.Risk != RiskContent {
		t.Fatalf("edit_request_content must be a content tool, got %+v", meta)
	}
	for _, m := range Catalog {
		if m.Risk == RiskContent && !approvalTools[m.Name] {
			t.Errorf("%s changes what a request sends but does not ask first", m.Name)
		}
		switch {
		case m.Risk != RiskContent, m.Name == "edit_request_content", m.Name == "create_requests", m.Name == "import_collection":
		default:
			t.Errorf("unexpected content tool %s", m.Name)
		}
	}
	for name := range approvalTools {
		if _, ok := metaFor(name); !ok {
			t.Errorf("approvalTools names %q, which is not in the catalog", name)
		}
	}
	if !approvalTools["delete_requests"] {
		t.Error("deleting requests must ask first")
	}
}

func TestValidateRejects(t *testing.T) {
	ok := ToolMeta{"a", "does a", RiskRead, "x.a"}
	cases := map[string]struct {
		catalog    []ToolMeta
		registered []string
		wantErr    string
	}{
		"duplicate name":      {[]ToolMeta{ok, ok}, []string{"x.a"}, "twice"},
		"unknown risk":        {[]ToolMeta{{"a", "d", "scary", "x.a"}}, []string{"x.a"}, "risk class"},
		"never exposed":       {[]ToolMeta{{"a", "d", RiskRead, "settings.update"}}, []string{"settings.update"}, "never be exposed"},
		"unregistered":        {[]ToolMeta{ok}, []string{"other"}, "unregistered"},
		"missing description": {[]ToolMeta{{"a", "", RiskRead, "x.a"}}, []string{"x.a"}, "required"},
	}
	for name, tc := range cases {
		err := validate(tc.catalog, tc.registered)
		if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
			t.Errorf("%s: got %v, want error containing %q", name, err, tc.wantErr)
		}
	}
}

// Copying as cURL fills in real secret values, so no tool may call it.
func TestNoToolCopiesAsCurl(t *testing.T) {
	for _, m := range Catalog {
		if strings.HasPrefix(m.Command, "curl.") {
			t.Errorf("tool %s calls %s, whose output can hold real secret values", m.Name, m.Command)
		}
	}
}

func TestSelectingAnEnvironmentIsAnOrganizingTool(t *testing.T) {
	m, ok := metaFor("select_environment")
	if !ok || m.Command != "environment.select" || m.Risk != RiskOrganize {
		t.Errorf("select_environment = %+v (%v), want an organize tool calling environment.select", m, ok)
	}
}
