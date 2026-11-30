package selfupdate

import "errors"

// RelaunchAfterExit is only needed for the macOS administrator update.
func RelaunchAfterExit(int, string) error {
	return errors.New("relaunching is not supported on Windows")
}
