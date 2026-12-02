package ui

import (
	"bufio"
	"fmt"
	"os"
	"strings"
	"syscall"
	"unsafe"

	"github.com/Ashed2127/tertic/internal/commands"
	"github.com/Ashed2127/tertic/internal/theme"
)

// ReadMultiline reads input line-by-line.
// If stdin is an interactive terminal, it uses InteractiveSlashReader for
// real-time slash-command autocomplete, arrow navigation, and TAB completion.
// If a line ends with '\' or user enters '"""', it continues multiline input until closed or empty line.
// Regular lines submit immediately on Enter.
func ReadMultiline(reader *bufio.Reader, promptPrefix string) (string, error) {
	return ReadMultilineWithState(reader, promptPrefix, commands.AppState{})
}

// ReadMultilineWithState reads input with awareness of the current application state (e.g. recording)
func ReadMultilineWithState(reader *bufio.Reader, promptPrefix string, state commands.AppState) (string, error) {
	return ReadMultilineWithHistory(reader, promptPrefix, state, nil)
}

// ReadMultilineWithHistory reads input with slash autocomplete and Up/Down prompt history.
func ReadMultilineWithHistory(reader *bufio.Reader, promptPrefix string, state commands.AppState, history []string) (string, error) {
	slashReader := NewInteractiveSlashReader(promptPrefix, state)
	slashReader.SetHistory(history)
	firstLine, err := slashReader.ReadLine(reader)
	if err != nil {
		return "", err
	}

	trimmedFirst := strings.TrimRight(firstLine, "\r\n")

	// Multiline delimiter block """
	if strings.HasPrefix(trimmedFirst, `"""`) {
		var lines []string
		content := strings.TrimPrefix(trimmedFirst, `"""`)
		if strings.HasSuffix(content, `"""`) && len(content) >= 3 {
			return strings.TrimSuffix(content, `"""`), nil
		}
		if content != "" {
			lines = append(lines, content)
		}
		th := theme.Current()
		for {
			fmt.Printf("%s... ❯%s ", th.Muted, th.Reset)
			nextLine, err := reader.ReadString('\n')
			if err != nil {
				break
			}
			trimmedNext := strings.TrimRight(nextLine, "\r\n")
			if strings.HasSuffix(trimmedNext, `"""`) {
				lines = append(lines, strings.TrimSuffix(trimmedNext, `"""`))
				break
			}
			lines = append(lines, trimmedNext)
		}
		return strings.Join(lines, "\n"), nil
	}

	// Line continuation using trailing backslash \
	if strings.HasSuffix(trimmedFirst, "\\") {
		var lines []string
		lines = append(lines, strings.TrimSuffix(trimmedFirst, "\\"))
		th := theme.Current()
		for {
			fmt.Printf("%s... ❯%s ", th.Muted, th.Reset)
			nextLine, err := reader.ReadString('\n')
			if err != nil {
				break
			}
			trimmedNext := strings.TrimRight(nextLine, "\r\n")
			if strings.HasSuffix(trimmedNext, "\\") {
				lines = append(lines, strings.TrimSuffix(trimmedNext, "\\"))
			} else {
				lines = append(lines, trimmedNext)
				break
			}
		}
		return strings.Join(lines, "\n"), nil
	}

	return trimmedFirst, nil
}

// ShowSlashSuggestions prints instant command suggestions from the central registry
func ShowSlashSuggestions() {
	th := theme.Current()
	fmt.Printf("\n%s%sCommand suggestions:%s\n", th.Bold, th.Primary, th.Reset)
	for _, cmd := range commands.Default().ListAll() {
		fmt.Printf("  %s%-12s%s %s%s%s\n", th.Primary, cmd.Name, th.Reset, th.Muted, cmd.Description, th.Reset)
	}
}

// SelectInteractiveWithTheme presents an interactive arrow-key selector respecting active theme
func SelectInteractiveWithTheme(title string, options []string) int {
	if len(options) == 0 {
		return 0
	}
	fd := int(os.Stdin.Fd())
	var oldState syscall.Termios
	ret, _, _ := syscall.Syscall6(syscall.SYS_IOCTL, uintptr(fd), uintptr(syscall.TCGETS), uintptr(unsafe.Pointer(&oldState)), 0, 0, 0)
	isTTY := int(ret) == 0
	if isTTY {
		raw := oldState
		raw.Lflag &^= (syscall.ICANON | syscall.ECHO)
		raw.Cc[syscall.VMIN] = 1
		raw.Cc[syscall.VTIME] = 0
		_, _, _ = syscall.Syscall6(syscall.SYS_IOCTL, uintptr(fd), uintptr(syscall.TCSETS), uintptr(unsafe.Pointer(&raw)), 0, 0, 0)
	}

	restore := func() {
		if isTTY {
			_, _, _ = syscall.Syscall6(syscall.SYS_IOCTL, uintptr(fd), uintptr(syscall.TCSETS), uintptr(unsafe.Pointer(&oldState)), 0, 0, 0)
		}
		fmt.Print("\033[?25h") // Show cursor
	}
	defer restore()

	fmt.Print("\033[?25l") // Hide cursor
	selected := 0
	th := theme.Current()
	prevRenderedRows := 0

	render := func() {
		termWidth, termHeight := GetTerminalSize()
		if termWidth < 30 {
			termWidth = 30
		}
		if termHeight < 6 {
			termHeight = 6
		}

		maxVisible := termHeight - 3
		if maxVisible < 2 {
			maxVisible = 2
		}
		if len(options) < maxVisible {
			maxVisible = len(options)
		}

		startIdx := 0
		if selected >= maxVisible {
			startIdx = selected - maxVisible + 1
		}
		endIdx := startIdx + maxVisible
		if endIdx > len(options) {
			endIdx = len(options)
		}

		var sb strings.Builder
		if prevRenderedRows > 0 {
			sb.WriteString(fmt.Sprintf("\033[%dA", prevRenderedRows))
		}
		sb.WriteString("\r\033[J")

		safeTitle := TruncatePlain(title, termWidth-3)
		sb.WriteString(fmt.Sprintf("%s%s%s\n", th.Bold, safeTitle, th.Reset))

		maxOptLen := termWidth - 7
		if maxOptLen < 10 {
			maxOptLen = 10
		}
		for i := startIdx; i < endIdx; i++ {
			opt := TruncatePlain(options[i], maxOptLen)
			if i == selected {
				sb.WriteString(fmt.Sprintf(" %s%s❯ %s%s\n", th.Bold, th.Primary, opt, th.Reset))
			} else {
				sb.WriteString(fmt.Sprintf("   %s%s%s\n", th.Muted, opt, th.Reset))
			}
		}

		prevRenderedRows = 1 + (endIdx - startIdx)
		_, _ = os.Stdout.WriteString(sb.String())
	}

	render()

	buf := make([]byte, 16)
	for {
		n, err := os.Stdin.Read(buf)
		if err != nil {
			break
		}
		if n == 0 {
			continue
		}

		if n == 1 {
			if buf[0] == '\n' || buf[0] == '\r' {
				break
			}
			if buf[0] == 3 { // Ctrl+C
				restore()
				os.Exit(0)
			}
		} else if n >= 3 && buf[0] == 27 && (buf[1] == '[' || buf[1] == 'O') {
			switch buf[2] {
			case 'A': // UP arrow
				if selected > 0 {
					selected--
					render()
				}
			case 'B': // DOWN arrow
				if selected < len(options)-1 {
					selected++
					render()
				}
			}
		}
	}
	fmt.Println()
	return selected
}
