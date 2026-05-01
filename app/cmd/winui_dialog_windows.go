//go:build windows

package cmd

import (
	"errors"
	"os/exec"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	comdlg32             = windows.NewLazySystemDLL("comdlg32.dll")
	procGetOpenFileNameW = comdlg32.NewProc("GetOpenFileNameW")
)

const (
	ofnPathMustExist = 0x00000800
	ofnFileMustExist = 0x00001000
	ofnExplorer      = 0x00080000
	ofnNoChangeDir   = 0x00000008
	ofnHideReadOnly  = 0x00000004
)

// openFileNameW mirrors the OPENFILENAMEW struct from commdlg.h. Field order is critical.
type openFileNameW struct {
	StructSize      uint32
	Owner           uintptr
	Instance        uintptr
	Filter          *uint16
	CustomFilter    *uint16
	MaxCustomFilter uint32
	FilterIndex     uint32
	File            *uint16
	MaxFile         uint32
	FileTitle       *uint16
	MaxFileTitle    uint32
	InitialDir      *uint16
	Title           *uint16
	Flags           uint32
	FileOffset      uint16
	FileExtension   uint16
	DefExt          *uint16
	CustData        uintptr
	FnHook          uintptr
	TemplateName    *uint16
	PvReserved      uintptr
	DwReserved      uint32
	FlagsEx         uint32
}

// errOpenFileCancelled is returned when the user dismissed the open-file dialog.
var errOpenFileCancelled = errors.New("file selection cancelled")

// pickConfigFile opens a native Windows file dialog filtered to YAML files.
// Returns the absolute path of the chosen file, or errOpenFileCancelled if the user cancelled.
func pickConfigFile(title string) (string, error) {
	const fileBufSize = 1024
	fileBuf := make([]uint16, fileBufSize)
	filter := utf16WithDoubleNull("YAML config\x00*.yaml;*.yml\x00All files\x00*.*\x00")
	titleW, _ := syscall.UTF16PtrFromString(title)

	ofn := openFileNameW{
		StructSize: uint32(unsafe.Sizeof(openFileNameW{})),
		Filter:     &filter[0],
		File:       &fileBuf[0],
		MaxFile:    fileBufSize,
		Title:      titleW,
		Flags:      ofnPathMustExist | ofnFileMustExist | ofnExplorer | ofnNoChangeDir | ofnHideReadOnly,
	}
	ret, _, _ := procGetOpenFileNameW.Call(uintptr(unsafe.Pointer(&ofn)))
	if ret == 0 {
		return "", errOpenFileCancelled
	}
	return syscall.UTF16ToString(fileBuf), nil
}

// utf16WithDoubleNull builds a UTF-16 buffer terminated with two NULs, which is required
// for the OFN.Filter format (pairs of strings, double-null terminated).
func utf16WithDoubleNull(s string) []uint16 {
	out := utf16.Encode([]rune(s))
	out = append(out, 0, 0)
	return out
}

// openInExplorer opens the given path in Windows Explorer.
// If `selectFile` is true, Explorer launches with the file selected in its parent directory.
func openInExplorer(path string, selectFile bool) error {
	if selectFile {
		return exec.Command("explorer.exe", "/select,", path).Start()
	}
	return exec.Command("explorer.exe", path).Start()
}
