package ui

import (
	"bufio"
	"fmt"
	"os"
	"strings"
	"syscall"
	"unicode/utf8"
	"unsafe"

	"github.com/Ashed2127/tertic/internal/commands"
	"github.com/Ashed2127/tertic/internal/theme"
)

// InteractiveSlashReader handles full character-by-character interactive prompt input
// with real-time slash command discovery, arrow navigation, TAB completion, and ESC closing.
type InteractiveSlashReader struct {
	promptPrefix string
	state        commands.AppState
	registry     *commands.Registry
	history      []string
}

// NewInteractiveSlashReader creates a new reader
func NewInteractiveSlashReader(promptPrefix string, state commands.AppState) *InteractiveSlashReader {
	return &InteractiveSlashReader{
		promptPrefix: promptPrefix,
		state:        state,
		registry:     commands.Default(),
	}
}

// SetHistory attaches prior prompt history for Up/Down cycling when the slash menu is closed.
func (r *InteractiveSlashReader) SetHistory(hist []string) {
	r.history = hist
}

// ReadLine performs line reading. If the user begins typing '/', it renders
// the interactive command suggestions overlay dynamically without duplicating lines.
// If stdin is not a terminal, it safely falls back to standard line reading.
func (r *InteractiveSlashReader) ReadLine(fallbackReader *bufio.Reader) (string, error) {
	fd := int(os.Stdin.Fd())
	var oldState syscall.Termios
	ret, _, _ := syscall.Syscall6(syscall.SYS_IOCTL, uintptr(fd), uintptr(syscall.TCGETS), uintptr(unsafe.Pointer(&oldState)), 0, 0, 0)
	if int(ret) != 0 {
		fmt.Print(r.promptPrefix)
		line, err := fallbackReader.ReadString('\n')
		if err != nil {
			return "", err
		}
		return strings.TrimRight(line, "\r\n"), nil
	}

	raw := oldState
	raw.Lflag &^= (syscall.ICANON | syscall.ECHO)
	raw.Cc[syscall.VMIN] = 1
	raw.Cc[syscall.VTIME] = 0
	_, _, _ = syscall.Syscall6(syscall.SYS_IOCTL, uintptr(fd), uintptr(syscall.TCSETS), uintptr(unsafe.Pointer(&raw)), 0, 0, 0)

	defer func() {
		_, _, _ = syscall.Syscall6(syscall.SYS_IOCTL, uintptr(fd), uintptr(syscall.TCSETS), uintptr(unsafe.Pointer(&oldState)), 0, 0, 0)
	}()

	var input []rune
	selectedIndex := 0
	menuOpen := false
	prevCursorRow := 0
	histIdx := len(r.history)
	draftInput := ""

	promptVisibleWidth := VisibleWidth(r.promptPrefix)

	computeCursorPos := func(inputStr string, termWidth int) (row, col int) {
		totalCols := promptVisibleWidth + StringDisplayWidth(inputStr)
		if totalCols <= 0 {
			return 0, 0
		}
		row = (totalCols - 1) / termWidth
		col = totalCols - row*termWidth
		return row, col
	}

	// render atomically erases from the top of the prompt region (\r\033[J),
	// writes the prompt+input once, optionally writes the menu below (guaranteed < termWidth per line),
	// and repositions the cursor back onto the input line without reprinting text.
	render := func(matches []commands.Command) {
		th := theme.Current()
		termWidth, termHeight := GetTerminalSize()
		if termWidth < 30 {
			termWidth = 30
		}
		if termHeight < 8 {
			termHeight = 8
		}

		var sb strings.Builder

		if prevCursorRow > 0 {
			sb.WriteString(fmt.Sprintf("\033[%dA", prevCursorRow))
		}
		sb.WriteString("\r\033[J")

		inputStr := string(input)
		sb.WriteString(r.promptPrefix)
		sb.WriteString(inputStr)

		newCursorRow, newCursorCol := computeCursorPos(inputStr, termWidth)

		if menuOpen && len(matches) > 0 {
			if selectedIndex >= len(matches) {
				selectedIndex = len(matches) - 1
			}
			if selectedIndex < 0 {
				selectedIndex = 0
			}

			menuLines := buildSlashMenuLines(matches, selectedIndex, termWidth, termHeight, newCursorRow, th)
			for _, mLine := range menuLines {
				sb.WriteString("\n\r")
				sb.WriteString(mLine)
			}

			sb.WriteString(fmt.Sprintf("\033[%dA\r", len(menuLines)))
			if newCursorCol > 0 {
				moveCol := newCursorCol
				if moveCol >= termWidth {
					moveCol = termWidth - 1
				}
				if moveCol > 0 {
					sb.WriteString(fmt.Sprintf("\033[%dC", moveCol))
				}
			}
		}

		prevCursorRow = newCursorRow
		_, _ = os.Stdout.WriteString(sb.String())
	}

	clearAllAndPrintFinal := func(text string) {
		var sb strings.Builder
		if prevCursorRow > 0 {
			sb.WriteString(fmt.Sprintf("\033[%dA", prevCursorRow))
		}
		sb.WriteString("\r\033[J")
		sb.WriteString(r.promptPrefix)
		sb.WriteString(text)
		sb.WriteString("\n")
		prevCursorRow = 0
		_, _ = os.Stdout.WriteString(sb.String())
	}

	// Initial prompt render
	render(nil)

	updateSlashState := func(resetSelection bool) []commands.Command {
		curStr := string(input)
		if strings.HasPrefix(curStr, "/") {
			menuOpen = true
			if resetSelection {
				selectedIndex = 0
			}
			return r.registry.Filter(curStr, r.state)
		}
		menuOpen = false
		return nil
	}

	buf := make([]byte, 64)
	for {
		n, err := os.Stdin.Read(buf)
		if err != nil {
			if prevCursorRow > 0 {
				fmt.Printf("\033[%dA", prevCursorRow)
			}
			fmt.Print("\r\033[J")
			return string(input), err
		}
		if n == 0 {
			continue
		}

		data := buf[:n]
		for len(data) > 0 {
			// Escape sequences (CSI \033[... and SS3 \033O...)
			if data[0] == 27 {
				if len(data) >= 3 && (data[1] == '[' || data[1] == 'O') {
					var code byte
					var nextIdx int
					if data[1] == 'O' {
						code = data[2]
						nextIdx = 3
					} else {
						seqEnd := 2
						for seqEnd < len(data) && (data[seqEnd] < 0x40 || data[seqEnd] > 0x7E) {
							seqEnd++
						}
						if seqEnd < len(data) {
							code = data[seqEnd]
							nextIdx = seqEnd + 1
						}
					}
					if nextIdx > 0 {
						data = data[nextIdx:]
						matches := updateSlashState(false)
						switch code {
						case 'A': // UP arrow
							if menuOpen && len(matches) > 0 {
								if selectedIndex > 0 {
									selectedIndex--
								} else {
									selectedIndex = len(matches) - 1
								}
								render(matches)
							} else if !menuOpen && len(r.history) > 0 {
								if histIdx == len(r.history) {
									draftInput = string(input)
								}
								if histIdx > 0 {
									histIdx--
									input = []rune(r.history[histIdx])
									render(nil)
								}
							}
						case 'B': // DOWN arrow
							if menuOpen && len(matches) > 0 {
								if selectedIndex < len(matches)-1 {
									selectedIndex++
								} else {
									selectedIndex = 0
								}
								render(matches)
							} else if !menuOpen && len(r.history) > 0 {
								if histIdx < len(r.history)-1 {
									histIdx++
									input = []rune(r.history[histIdx])
									render(nil)
								} else if histIdx == len(r.history)-1 {
									histIdx = len(r.history)
									input = []rune(draftInput)
									render(nil)
								}
							}
						}
						continue
					}
				}

				// Standalone ESC
				data = data[1:]
				if menuOpen {
					menuOpen = false
					render(nil)
				} else {
					input = nil
					render(nil)
				}
				continue
			}

			b := data[0]
			if b == '\n' || b == '\r' {
				matches := updateSlashState(false)
				if menuOpen && len(matches) > 0 && selectedIndex >= 0 && selectedIndex < len(matches) {
					sel := matches[selectedIndex].Name
					clearAllAndPrintFinal(sel)
					return sel, nil
				}
				curStr := string(input)
				clearAllAndPrintFinal(curStr)
				return curStr, nil
			}

			if b == '\t' {
				data = data[1:]
				matches := updateSlashState(false)
				if menuOpen && len(matches) > 0 && selectedIndex >= 0 && selectedIndex < len(matches) {
					sel := matches[selectedIndex].Name
					input = []rune(sel)
					matches = updateSlashState(true)
					render(matches)
				} else if atCompleted, ok := completeAtPath(string(input)); ok {
					input = []rune(atCompleted)
					render(nil)
				}
				continue
			}

			if b == 3 { // Ctrl+C
				clearAllAndPrintFinal("")
				return "", nil
			}

			if b == 4 { // Ctrl+D
				data = data[1:]
				if len(input) == 0 {
					clearAllAndPrintFinal("")
					return "/exit", nil
				}
				continue
			}

			if b == 127 || b == 8 { // Backspace
				data = data[1:]
				if len(input) > 0 {
					wasMenuOpen := menuOpen
					removedRune := input[len(input)-1]
					input = input[:len(input)-1]
					matches := updateSlashState(true)
					// Fast path for single-char ASCII erase when menu was and stays closed on row 0
					if !wasMenuOpen && !menuOpen && prevCursorRow == 0 && RuneDisplayWidth(removedRune) == 1 {
						_, _ = os.Stdout.WriteString("\b \b")
					} else {
						render(matches)
					}
				}
				continue
			}

			if b >= 32 {
				rn, sz := utf8.DecodeRune(data)
				if rn != utf8.RuneError || sz == 1 {
					data = data[sz:]
					if rn >= 32 {
						wasMenuOpen := menuOpen
						input = append(input, rn)
						matches := updateSlashState(true)
						if !wasMenuOpen && !menuOpen {
							// Fast path: echo character directly instead of clearing & reprinting entire prompt
							termWidth := GetTerminalWidth()
							if termWidth < 30 {
								termWidth = 30
							}
							newRow, _ := computeCursorPos(string(input), termWidth)
							prevCursorRow = newRow
							_, _ = os.Stdout.WriteString(string(rn))
						} else {
							render(matches)
						}
					}
					continue
				}
			}

			data = data[1:]
		}
	}
}

func buildSlashMenuLines(matches []commands.Command, selectedIndex, termWidth, termHeight, cursorRow int, th theme.Theme) []string {
	maxItems := 8
	availForItems := termHeight - 6 - cursorRow
	if availForItems < 2 {
		availForItems = 2
	}
	if availForItems < maxItems {
		maxItems = availForItems
	}
	if len(matches) < maxItems {
		maxItems = len(matches)
	}

	startIdx := 0
	if selectedIndex >= maxItems {
		startIdx = selectedIndex - maxItems + 1
	}
	endIdx := startIdx + maxItems
	if endIdx > len(matches) {
		endIdx = len(matches)
	}

	var menuLines []string
	menuLines = append(menuLines, fmt.Sprintf("  %s%sCOMMANDS%s", th.Bold, th.Border, th.Reset))

	nameColW := 13
	prefixW := 2 + 1 + nameColW + 1 // "  " + " " + name + " "
	maxDescLen := termWidth - prefixW - 4
	if maxDescLen < 8 {
		maxDescLen = 8
	}

	for i := startIdx; i < endIdx; i++ {
		cmd := matches[i]
		cmdName := TruncatePlain(cmd.Name, nameColW)
		desc := TruncatePlain(cmd.Description, maxDescLen)
		if i == selectedIndex {
			menuLines = append(menuLines, fmt.Sprintf("  \033[7m %-*s %s \033[0m", nameColW, cmdName, desc))
		} else {
			menuLines = append(menuLines, fmt.Sprintf("  %s%-*s%s %s%s%s", th.Primary, nameColW, cmdName, th.Reset, th.Muted, desc, th.Reset))
		}
	}

	footerText := "↑↓ Navigate  TAB Complete  ENTER Select  ESC Close"
	if termWidth < 58 {
		footerText = "↑↓ Nav  TAB Fill  ENTER Run  ESC"
	}
	footerText = TruncatePlain(footerText, termWidth-4)
	menuLines = append(menuLines, fmt.Sprintf("  %s%s%s", th.Muted, footerText, th.Reset))
	return menuLines
}

func completeAtPath(cur string) (string, bool) {
	idx := strings.LastIndex(cur, "@")
	if idx == -1 {
		return "", false
	}
	prefix := cur[idx+1:]
	if strings.ContainsAny(prefix, " \t\n") {
		return "", false
	}
	dir := "."
	base := prefix
	if slash := strings.LastIndexByte(prefix, '/'); slash != -1 {
		dir = prefix[:slash]
		if dir == "" {
			dir = "/"
		}
		base = prefix[slash+1:]
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", false
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), base) {
			completed := e.Name()
			if dir != "." {
				completed = strings.TrimSuffix(dir, "/") + "/" + completed
			}
			if e.IsDir() {
				completed += "/"
			}
			return cur[:idx+1] + completed, true
		}
	}
	return "", false
}
