package selfupdate

import (
	"os/exec"
	"runtime"
	"strings"
	"testing"
)

func TestAdminSwapScriptQuotesPaths(t *testing.T) {
	got := AdminSwapScript("/Applications/Snap RQ's.app", "/tmp/new/SnapRQ.app")
	for _, want := range []string{
		`mv '/Applications/Snap RQ'\''s.app' '/Applications/Snap RQ'\''s.app.bak'`,
		`ditto '/tmp/new/SnapRQ.app' '/Applications/Snap RQ'\''s.app'`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("script %q lacks %q", got, want)
		}
	}
}

func TestShellQuoteSurvivesTheShell(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a POSIX shell")
	}
	for _, s := range []string{"plain", "with space", `it's`, `"$HOME" \ ; rm -rf`} {
		out, err := exec.Command("/bin/sh", "-c", "printf %s "+shellQuote(s)).Output()
		if err != nil {
			t.Fatal(err)
		}
		if string(out) != s {
			t.Errorf("%q came back as %q", s, out)
		}
	}
}

func TestAdminAppleScriptEscapesTheScript(t *testing.T) {
	got := AdminAppleScript(`echo "a\b"`)
	want := `do shell script "echo \"a\\b\"" with administrator privileges`
	if got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
