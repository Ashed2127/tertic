package tools

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// ToolDefinition represents a Gemini/OpenRouter function declaration
type ToolDefinition struct {
	Name        string                 `json:"name"`
	Description string                 `json:"description"`
	Parameters  map[string]interface{} `json:"parameters"`
}

// GetToolDefinitions returns the standard local filesystem, search, and shell tool declarations.
func GetToolDefinitions() []ToolDefinition {
	return []ToolDefinition{
		{
			Name:        "execute_bash",
			Description: "Execute a bash command in Termux/Linux workspace with a timeout. Captures stdout and stderr.",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"command": map[string]interface{}{
						"type":        "string",
						"description": "The exact bash command line to execute.",
					},
				},
				"required": []string{"command"},
			},
		},
		{
			Name:        "write_file",
			Description: "Create a new file or completely overwrite an existing file with the provided content.",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"path": map[string]interface{}{
						"type":        "string",
						"description": "The relative or absolute path of the file to write.",
					},
					"content": map[string]interface{}{
						"type":        "string",
						"description": "The entire text content to write into the file.",
					},
				},
				"required": []string{"path", "content"},
			},
		},
		{
			Name:        "read_file",
			Description: "Read the contents of a file, optionally specifying 1-based start_line and end_line.",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"path": map[string]interface{}{
						"type":        "string",
						"description": "The path to the file to read.",
					},
					"start_line": map[string]interface{}{
						"type":        "integer",
						"description": "Optional 1-based start line.",
					},
					"end_line": map[string]interface{}{
						"type":        "integer",
						"description": "Optional 1-based end line (inclusive).",
					},
				},
				"required": []string{"path"},
			},
		},
		{
			Name:        "edit_file",
			Description: "Perform an exact search and replace inside a file to modify parts of the code.",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"path": map[string]interface{}{
						"type":        "string",
						"description": "The path to the file to modify.",
					},
					"target": map[string]interface{}{
						"type":        "string",
						"description": "The exact string segment to replace.",
					},
					"replacement": map[string]interface{}{
						"type":        "string",
						"description": "The new replacement string.",
					},
				},
				"required": []string{"path", "target", "replacement"},
			},
		},
		{
			Name:        "list_dir",
			Description: "List files and directories in a given path.",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"path": map[string]interface{}{
						"type":        "string",
						"description": "The directory path to list (defaults to current dir if empty).",
					},
				},
			},
		},
		{
			Name:        "grep_search",
			Description: "Search for a text or regex pattern across files in the workspace. Returns matching file paths, line numbers, and lines.",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"pattern": map[string]interface{}{
						"type":        "string",
						"description": "Text or regex pattern to search for.",
					},
					"path": map[string]interface{}{
						"type":        "string",
						"description": "Directory or file path to search (defaults to '.').",
					},
					"is_regex": map[string]interface{}{
						"type":        "boolean",
						"description": "Treat pattern as regular expression.",
					},
					"case_insensitive": map[string]interface{}{
						"type":        "boolean",
						"description": "Perform case-insensitive search.",
					},
				},
				"required": []string{"pattern"},
			},
		},
		{
			Name:        "find_files",
			Description: "Find files by glob or substring pattern under a directory.",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"pattern": map[string]interface{}{
						"type":        "string",
						"description": "Filename glob (e.g. '*.go') or substring to match.",
					},
					"path": map[string]interface{}{
						"type":        "string",
						"description": "Root directory to search (defaults to '.').",
					},
				},
				"required": []string{"pattern"},
			},
		},
	}
}

// ReadOnlyTools lists tools that do not mutate files or run arbitrary shell commands.
func IsReadOnlyTool(name string) bool {
	switch name {
	case "read_file", "list_dir", "grep_search", "find_files", "activate_skill", "update_steps", "ask_user":
		return true
	default:
		return false
	}
}

// IsEditTool lists filesystem modification tools.
func IsEditTool(name string) bool {
	return name == "write_file" || name == "edit_file"
}

// ExecuteTool dispatches the function call to the corresponding local implementation
func ExecuteTool(name string, args map[string]interface{}) (string, error) {
	switch name {
	case "execute_bash":
		cmdStr, ok := args["command"].(string)
		if !ok || strings.TrimSpace(cmdStr) == "" {
			return "", fmt.Errorf("command parameter is required")
		}
		return RunBash(cmdStr)

	case "write_file":
		path, ok1 := args["path"].(string)
		content, ok2 := args["content"].(string)
		if !ok1 || !ok2 {
			return "", fmt.Errorf("path and content parameters are required")
		}
		return WriteFile(path, content)

	case "read_file":
		path, ok := args["path"].(string)
		if !ok || strings.TrimSpace(path) == "" {
			return "", fmt.Errorf("path parameter is required")
		}
		startLine := toInt(args["start_line"])
		endLine := toInt(args["end_line"])
		if startLine > 0 || endLine > 0 {
			return ReadFileRange(path, startLine, endLine)
		}
		return ReadFile(path)

	case "edit_file":
		path, ok1 := args["path"].(string)
		target, ok2 := args["target"].(string)
		replacement, ok3 := args["replacement"].(string)
		if !ok1 || !ok2 || !ok3 {
			return "", fmt.Errorf("path, target, and replacement parameters are required")
		}
		return EditFile(path, target, replacement)

	case "list_dir":
		path := "."
		if p, ok := args["path"].(string); ok && strings.TrimSpace(p) != "" {
			path = p
		}
		return ListDir(path)

	case "grep_search":
		pattern, _ := args["pattern"].(string)
		if strings.TrimSpace(pattern) == "" {
			return "", fmt.Errorf("pattern parameter is required")
		}
		searchPath, _ := args["path"].(string)
		if strings.TrimSpace(searchPath) == "" {
			searchPath = "."
		}
		isRegex, _ := args["is_regex"].(bool)
		caseInsensitive, _ := args["case_insensitive"].(bool)
		return GrepSearch(pattern, searchPath, isRegex, caseInsensitive)

	case "find_files":
		pattern, _ := args["pattern"].(string)
		if strings.TrimSpace(pattern) == "" {
			return "", fmt.Errorf("pattern parameter is required")
		}
		searchPath, _ := args["path"].(string)
		if strings.TrimSpace(searchPath) == "" {
			searchPath = "."
		}
		return FindFiles(pattern, searchPath)

	default:
		return "", fmt.Errorf("unknown tool: %s", name)
	}
}

func toInt(v interface{}) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	default:
		return 0
	}
}

// RunBash runs a command with a 60-second timeout
func RunBash(command string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "bash", "-c", command)
	var stdoutBuf, stderrBuf bytes.Buffer
	cmd.Stdout = &stdoutBuf
	cmd.Stderr = &stderrBuf

	err := cmd.Run()
	output := stdoutBuf.String()
	if stderrBuf.Len() > 0 {
		if len(output) > 0 {
			output += "\n--- STDERR ---\n"
		}
		output += stderrBuf.String()
	}

	if len(output) > 30000 {
		output = output[:15000] + "\n...[truncated]...\n" + output[len(output)-15000:]
	}

	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return output + "\n[Error: Command timed out after 60 seconds]", nil
		}
		return output + fmt.Sprintf("\n[Exit code: %v]", err), nil
	}

	if strings.TrimSpace(output) == "" {
		return "[Command completed with no output]", nil
	}

	return output, nil
}

// WriteFile writes content to disk, creating parent directories if needed
func WriteFile(path string, content string) (string, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", fmt.Errorf("failed to create directory: %w", err)
	}

	err := os.WriteFile(path, []byte(content), 0644)
	if err != nil {
		return "", fmt.Errorf("failed to write file: %w", err)
	}
	return fmt.Sprintf("Successfully wrote %d bytes to %s", len(content), path), nil
}

// ReadFile reads up to 50KB of a file
func ReadFile(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("failed to open file: %w", err)
	}
	defer file.Close()

	buf := make([]byte, 50000)
	n, err := file.Read(buf)
	if err != nil && err != io.EOF {
		return "", fmt.Errorf("failed to read file: %w", err)
	}

	content := string(buf[:n])
	if n == 50000 {
		content += "\n...[File truncated at 50KB]..."
	}
	return content, nil
}

// ReadFileRange reads 1-based inclusive line range [startLine, endLine].
func ReadFileRange(path string, startLine, endLine int) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("failed to read file: %w", err)
	}
	lines := strings.Split(string(data), "\n")
	if startLine < 1 {
		startLine = 1
	}
	if endLine <= 0 || endLine > len(lines) {
		endLine = len(lines)
	}
	if startLine > len(lines) {
		return "", fmt.Errorf("start_line %d exceeds file length (%d lines)", startLine, len(lines))
	}
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Showing lines %d-%d of %d:\n", startLine, endLine, len(lines)))
	for i := startLine - 1; i < endLine; i++ {
		sb.WriteString(fmt.Sprintf("%d: %s\n", i+1, lines[i]))
		if sb.Len() > 46000 {
			sb.WriteString("...[truncated at byte limit]...\n")
			break
		}
	}
	return sb.String(), nil
}

// EditFile searches for exact target substring and replaces it
func EditFile(path string, target string, replacement string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("failed to read file: %w", err)
	}

	content := string(data)
	if !strings.Contains(content, target) {
		return "", fmt.Errorf("target string not found in %s", path)
	}

	count := strings.Count(content, target)
	newContent := strings.Replace(content, target, replacement, 1)

	err = os.WriteFile(path, []byte(newContent), 0644)
	if err != nil {
		return "", fmt.Errorf("failed to write modified file: %w", err)
	}

	return fmt.Sprintf("Successfully replaced target in %s (found %d occurrences, replaced first occurrence)", path, count), nil
}

// ListDir lists directory items
func ListDir(path string) (string, error) {
	entries, err := os.ReadDir(path)
	if err != nil {
		return "", fmt.Errorf("failed to read directory: %w", err)
	}

	var lines []string
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if entry.IsDir() {
			lines = append(lines, fmt.Sprintf("[DIR]  %s/", entry.Name()))
		} else {
			lines = append(lines, fmt.Sprintf("[FILE] %-30s (%d bytes)", entry.Name(), info.Size()))
		}
	}
	return strings.Join(lines, "\n"), nil
}

func shouldSkipDir(name string) bool {
	switch name {
	case ".git", "node_modules", "vendor", ".tertic", "__pycache__":
		return true
	default:
		return false
	}
}

// GrepSearch searches files under rootPath for pattern.
func GrepSearch(pattern, rootPath string, isRegex, caseInsensitive bool) (string, error) {
	var re *regexp.Regexp
	if isRegex {
		expr := pattern
		if caseInsensitive {
			expr = "(?i)" + expr
		}
		var err error
		re, err = regexp.Compile(expr)
		if err != nil {
			return "", fmt.Errorf("invalid regex: %w", err)
		}
	}
	needle := pattern
	if caseInsensitive {
		needle = strings.ToLower(pattern)
	}

	const maxMatches = 100
	var matches []string

	err := filepath.WalkDir(rootPath, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if shouldSkipDir(d.Name()) && p != rootPath {
				return filepath.SkipDir
			}
			return nil
		}
		info, iErr := d.Info()
		if iErr != nil || info.Size() > 1024*1024 {
			return nil
		}
		f, fErr := os.Open(p)
		if fErr != nil {
			return nil
		}
		defer f.Close()

		scanner := bufio.NewScanner(f)
		lineNo := 0
		for scanner.Scan() {
			lineNo++
			line := scanner.Text()
			if strings.ContainsRune(line, '\x00') {
				break // binary file
			}
			matched := false
			if re != nil {
				matched = re.MatchString(line)
			} else if caseInsensitive {
				matched = strings.Contains(strings.ToLower(line), needle)
			} else {
				matched = strings.Contains(line, needle)
			}
			if matched {
				display := line
				if len(display) > 200 {
					display = display[:197] + "..."
				}
				matches = append(matches, fmt.Sprintf("%s:%d: %s", p, lineNo, display))
				if len(matches) >= maxMatches {
					return fs.SkipAll
				}
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if len(matches) == 0 {
		return "No matches found.", nil
	}
	out := strings.Join(matches, "\n")
	if len(matches) >= maxMatches {
		out += fmt.Sprintf("\n...[truncated at %d matches]...", maxMatches)
	}
	return out, nil
}

// FindFiles finds files matching glob or substring pattern under rootPath.
func FindFiles(pattern, rootPath string) (string, error) {
	const maxFiles = 200
	var found []string
	lowPattern := strings.ToLower(pattern)
	hasGlob := strings.ContainsAny(pattern, "*?[")

	err := filepath.WalkDir(rootPath, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if shouldSkipDir(d.Name()) && p != rootPath {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		matched := false
		if hasGlob {
			if ok, _ := filepath.Match(pattern, name); ok {
				matched = true
			} else if ok, _ := filepath.Match(pattern, p); ok {
				matched = true
			}
		} else {
			matched = strings.Contains(strings.ToLower(p), lowPattern)
		}
		if matched {
			found = append(found, p)
			if len(found) >= maxFiles {
				return fs.SkipAll
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if len(found) == 0 {
		return "No matching files found.", nil
	}
	out := strings.Join(found, "\n")
	if len(found) >= maxFiles {
		out += fmt.Sprintf("\n...[truncated at %d files]...", maxFiles)
	}
	return out, nil
}
