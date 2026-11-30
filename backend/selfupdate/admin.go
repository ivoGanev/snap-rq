package selfupdate

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// ErrAdminCanceled is returned when the administrator password prompt is dismissed.
var ErrAdminCanceled = errors.New("the update was canceled: SnapRQ needs an administrator's password to replace itself")

// AdminSwapScript is the shell script that puts the new bundle at target,
// keeping the old one as a backup until the copy has succeeded.
func AdminSwapScript(target, staged string) string {
	t, n, b := shellQuote(target), shellQuote(staged), shellQuote(target+".bak")
	return fmt.Sprintf("rm -rf %[3]s && mv %[1]s %[3]s || exit 1; "+
		"if ditto %[2]s %[1]s; then rm -rf %[3]s; else rm -rf %[1]s; mv %[3]s %[1]s; exit 1; fi",
		t, n, b)
}

// AdminAppleScript runs script through macOS's administrator password prompt.
func AdminAppleScript(script string) string {
	return `do shell script "` + appleScriptEscape(script) + `" with administrator privileges`
}

// SwapAsAdmin replaces target with staged as an administrator. The running
// app can keep running from its moved bundle until it quits.
func SwapAsAdmin(target, staged string) error {
	out, err := exec.Command("osascript", "-e", AdminAppleScript(AdminSwapScript(target, staged))).CombinedOutput()
	if err == nil {
		return nil
	}
	// AppleScript's "User canceled" error.
	if strings.Contains(string(out), "(-128)") {
		return ErrAdminCanceled
	}
	return fmt.Errorf("SnapRQ couldn't replace %s: %s", target, strings.TrimSpace(string(out)))
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func appleScriptEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s)
}
