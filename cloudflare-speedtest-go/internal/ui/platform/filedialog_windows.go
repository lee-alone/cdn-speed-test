//go:build windows

package platform

import (
	"fmt"
	"strings"
	"syscall"
	"unsafe"
)

var (
	comdlg32           = syscall.NewLazyDLL("comdlg32.dll")
	procGetOpenFileW   = comdlg32.NewProc("GetOpenFileNameW")
	procGetSaveFileW   = comdlg32.NewProc("GetSaveFileNameW")
	procCommDlgExtErrW = comdlg32.NewProc("CommDlgExtendedError")
)

const (
	ofnExplorer        = 0x00080000
	ofnFileMustExist   = 0x00001000
	ofnPathMustExist   = 0x00000800
	ofnOverwritePrompt = 0x00000002
	ofnNoChangeDir     = 0x00000008
)

type openFileNameW struct {
	lStructSize       uint32
	hwndOwner         uintptr
	hInstance         uintptr
	lpstrFilter       *uint16
	lpstrCustomFilter *uint16
	nMaxCustFilter    uint32
	nFilterIndex      uint32
	lpstrFile         *uint16
	nMaxFile          uint32
	lpstrFileTitle    *uint16
	nMaxFileTitle     uint32
	lpstrInitialDir   *uint16
	lpstrTitle        *uint16
	flags             uint32
	nFileOffset       uint16
	nFileExtension    uint16
	lpstrDefExt       *uint16
	lCustData         uintptr
	lpfnHook          uintptr
	lpTemplateName    *uint16
	pvReserved        unsafe.Pointer
	dwReserved        uint32
	flagsEx           uint32
}

// FileFilter pairs a display label with semicolon-separated patterns (e.g. "*.txt;*.json").
type FileFilter struct {
	Label   string
	Pattern string
}

// OpenFileDialog displays a native Windows Open File dialog without requiring CGO.
// Returns ("", nil) if the user cancels.
func OpenFileDialog(title string, filters []FileFilter) (string, error) {
	return runFileDialog(false, title, "", "", filters)
}

// SaveFileDialog displays a native Windows Save File dialog without requiring CGO.
// Returns ("", nil) if the user cancels.
func SaveFileDialog(title, defaultName, defaultExt string, filters []FileFilter) (string, error) {
	return runFileDialog(true, title, defaultName, defaultExt, filters)
}

func runFileDialog(save bool, title, defaultName, defaultExt string, filters []FileFilter) (string, error) {
	buf := make([]uint16, 4096)
	if defaultName != "" {
		u, err := syscall.UTF16FromString(defaultName)
		if err == nil && len(u) < len(buf) {
			copy(buf, u)
		}
	}

	var titlePtr *uint16
	if title != "" {
		titlePtr, _ = syscall.UTF16PtrFromString(title)
	}
	var defExtPtr *uint16
	if defaultExt != "" {
		defExtPtr, _ = syscall.UTF16PtrFromString(defaultExt)
	}

	filterUTF16 := buildWin32Filter(filters)
	var filterPtr *uint16
	if len(filterUTF16) > 0 {
		filterPtr = &filterUTF16[0]
	}

	flags := uint32(ofnExplorer | ofnNoChangeDir)
	if save {
		flags |= ofnOverwritePrompt | ofnPathMustExist
	} else {
		flags |= ofnFileMustExist | ofnPathMustExist
	}

	ofn := openFileNameW{
		lStructSize: uint32(unsafe.Sizeof(openFileNameW{})),
		lpstrFilter: filterPtr,
		lpstrFile:   &buf[0],
		nMaxFile:    uint32(len(buf)),
		lpstrTitle:  titlePtr,
		flags:       flags,
		lpstrDefExt: defExtPtr,
	}

	var r uintptr
	if save {
		r, _, _ = procGetSaveFileW.Call(uintptr(unsafe.Pointer(&ofn)))
	} else {
		r, _, _ = procGetOpenFileW.Call(uintptr(unsafe.Pointer(&ofn)))
	}
	if r == 0 {
		code, _, _ := procCommDlgExtErrW.Call()
		if code == 0 {
			return "", nil
		}
		return "", fmt.Errorf("file dialog error code: 0x%x", code)
	}
	return syscall.UTF16ToString(buf), nil
}

func buildWin32Filter(filters []FileFilter) []uint16 {
	if len(filters) == 0 {
		filters = []FileFilter{{Label: "All Files", Pattern: "*.*"}}
	}
	var parts []uint16
	for _, f := range filters {
		label := strings.TrimSpace(f.Label)
		pattern := strings.TrimSpace(f.Pattern)
		if label == "" || pattern == "" {
			continue
		}
		if u, err := syscall.UTF16FromString(label); err == nil {
			parts = append(parts, u...)
		}
		if u, err := syscall.UTF16FromString(pattern); err == nil {
			parts = append(parts, u...)
		}
	}
	parts = append(parts, 0)
	return parts
}
