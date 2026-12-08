//go:build !windows

package terminal

import "os"

func consoleVT(f *os.File) (isConsole, enabled, enabledNow bool) {
	return false, false, false
}

func isCygwinPTY(f *os.File) bool {
	return false
}
