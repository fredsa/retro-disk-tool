//go:build windows

package terminal

import (
	"os"
	"syscall"
	"unsafe"
)

const (
	enableVirtualTerminalProcessing = 0x0004
	fileTypePipe                    = 0x0003
	fileNameInfo                    = 2
)

var (
	kernel32                       = syscall.NewLazyDLL("kernel32.dll")
	getConsoleMode                 = kernel32.NewProc("GetConsoleMode")
	setConsoleMode                 = kernel32.NewProc("SetConsoleMode")
	getFileType                    = kernel32.NewProc("GetFileType")
	getFileInformationByHandleEx   = kernel32.NewProc("GetFileInformationByHandleEx")
)

// consoleVT reports whether f is a Windows console and whether VT processing
// is on, enabling it if necessary.
func consoleVT(f *os.File) (isConsole, enabled, enabledNow bool) {
	h := f.Fd()
	var mode uint32
	r, _, _ := getConsoleMode.Call(h, uintptr(unsafe.Pointer(&mode)))
	if r == 0 {
		return false, false, false
	}
	if mode&enableVirtualTerminalProcessing != 0 {
		return true, true, false
	}
	r, _, _ = setConsoleMode.Call(h, uintptr(mode|enableVirtualTerminalProcessing))
	if r != 0 {
		return true, true, true
	}
	return true, false, false
}

// isCygwinPTY reports whether f is a Cygwin/MSYS2/Git Bash mintty PTY pipe
// (e.g. \msys-<hex>-pty0-to-master) rather than a regular pipe or file.
func isCygwinPTY(f *os.File) bool {
	h := f.Fd()
	ft, _, _ := getFileType.Call(h)
	if ft != fileTypePipe {
		return false
	}
	var buf struct {
		FileNameLength uint32
		FileName       [256]uint16
	}
	r, _, _ := getFileInformationByHandleEx.Call(
		h,
		fileNameInfo,
		uintptr(unsafe.Pointer(&buf)),
		uintptr(unsafe.Sizeof(buf)),
	)
	if r == 0 {
		return false
	}
	n := int(buf.FileNameLength / 2)
	if n > len(buf.FileName) {
		n = len(buf.FileName)
	}
	name := syscall.UTF16ToString(buf.FileName[:n])
	return isCygwinPTYName(name)
}
