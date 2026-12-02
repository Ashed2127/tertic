package ui

import (
	"os"
	"strconv"
	"strings"
	"syscall"
	"unicode/utf8"
	"unsafe"
)

type winsize struct {
	Row    uint16
	Col    uint16
	Xpixel uint16
	Ypixel uint16
}

// GetTerminalSize returns the (width, height) of the terminal, defaulting to (80, 24).
func GetTerminalSize() (int, int) {
	for _, f := range []*os.File{os.Stdin, os.Stdout} {
		if f == nil {
			continue
		}
		ws := &winsize{}
		ret, _, _ := syscall.Syscall(syscall.SYS_IOCTL,
			f.Fd(),
			uintptr(syscall.TIOCGWINSZ),
			uintptr(unsafe.Pointer(ws)))
		if int(ret) == 0 && ws.Col > 0 && ws.Row > 0 {
			return int(ws.Col), int(ws.Row)
		}
	}

	w, h := 80, 24
	if cols, err := strconv.Atoi(os.Getenv("COLUMNS")); err == nil && cols > 0 {
		w = cols
	}
	if lines, err := strconv.Atoi(os.Getenv("LINES")); err == nil && lines > 0 {
		h = lines
	}
	return w, h
}

// GetTerminalWidth returns the column width of the terminal (default 80 if cannot detect).
func GetTerminalWidth() int {
	w, _ := GetTerminalSize()
	return w
}

// GetTerminalHeight returns the row height of the terminal (default 24 if cannot detect).
func GetTerminalHeight() int {
	_, h := GetTerminalSize()
	return h
}

// RuneDisplayWidth returns conservative terminal column width (1 or 2) for a rune.
func RuneDisplayWidth(r rune) int {
	if r < 32 || r == 0x7F {
		return 0
	}
	// Common wide/emoji/CJK ranges so lines never unexpectedly wrap
	if (r >= 0x1100 && r <= 0x115F) ||
		(r >= 0x2E80 && r <= 0xA4CF) ||
		(r >= 0xAC00 && r <= 0xD7A3) ||
		(r >= 0xF900 && r <= 0xFAFF) ||
		(r >= 0xFE10 && r <= 0xFE6F) ||
		(r >= 0xFF01 && r <= 0xFF60) ||
		(r >= 0xFFE0 && r <= 0xFFE6) ||
		(r >= 0x1F300 && r <= 0x1FAFF) ||
		(r >= 0x2600 && r <= 0x26FF) {
		return 2
	}
	return 1
}

// StringDisplayWidth returns the terminal column width of plain text (no ANSI escapes).
func StringDisplayWidth(s string) int {
	w := 0
	for _, r := range s {
		w += RuneDisplayWidth(r)
	}
	return w
}

// VisibleWidth returns the printable column width of s, skipping ANSI CSI escape sequences.
func VisibleWidth(s string) int {
	count := 0
	inEsc := false
	for i := 0; i < len(s); {
		if s[i] == '\033' {
			inEsc = true
			i++
			continue
		}
		if inEsc {
			if s[i] >= 0x40 && s[i] <= 0x7E && s[i] != '[' {
				inEsc = false
			}
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		count += RuneDisplayWidth(r)
		i += size
	}
	return count
}

// TruncatePlain truncates a plain string (no ANSI escapes) so its display width is <= maxCols.
func TruncatePlain(s string, maxCols int) string {
	if maxCols <= 0 {
		return ""
	}
	s = strings.NewReplacer("\r", " ", "\n", " ", "\t", " ").Replace(s)
	if StringDisplayWidth(s) <= maxCols {
		return s
	}
	if maxCols <= 3 {
		var out strings.Builder
		w := 0
		for _, r := range s {
			rw := RuneDisplayWidth(r)
			if w+rw > maxCols {
				break
			}
			out.WriteRune(r)
			w += rw
		}
		return out.String()
	}
	limit := maxCols - 3
	var out strings.Builder
	w := 0
	for _, r := range s {
		rw := RuneDisplayWidth(r)
		if w+rw > limit {
			break
		}
		out.WriteRune(r)
		w += rw
	}
	out.WriteString("...")
	return out.String()
}
