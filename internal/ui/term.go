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

// VisibleWidth returns the printable rune count of s, skipping ANSI CSI escape sequences.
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
			// CSI sequence ends at byte in 0x40..0x7E (excluding '[')
			if s[i] >= 0x40 && s[i] <= 0x7E && s[i] != '[' {
				inEsc = false
			}
			i++
			continue
		}
		_, size := utf8.DecodeRuneInString(s[i:])
		count++
		i += size
	}
	return count
}

// TruncatePlain truncates a plain string (no ANSI escapes) to at most maxRunes runes.
func TruncatePlain(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	// Flatten newlines/tabs to single spaces for single-line UI rows
	s = strings.NewReplacer("\r", " ", "\n", " ", "\t", " ").Replace(s)
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	if maxRunes <= 3 {
		return string(runes[:maxRunes])
	}
	return string(runes[:maxRunes-3]) + "..."
}
