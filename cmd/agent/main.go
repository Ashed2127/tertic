package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Ashed2127/tertic/internal/agent"
	"github.com/Ashed2127/tertic/internal/config"
	"github.com/Ashed2127/tertic/internal/gemini"
	"github.com/Ashed2127/tertic/internal/mcp"
	"github.com/Ashed2127/tertic/internal/model"
	"github.com/Ashed2127/tertic/internal/ollama"
	"github.com/Ashed2127/tertic/internal/openai"
	"github.com/Ashed2127/tertic/internal/openrouter"
	"github.com/Ashed2127/tertic/internal/orchestrator"
	"github.com/Ashed2127/tertic/internal/runtime"
	"github.com/Ashed2127/tertic/internal/session"
	"github.com/Ashed2127/tertic/internal/theme"
	"github.com/Ashed2127/tertic/internal/ui"
	"github.com/Ashed2127/tertic/internal/voice"
)

const terticVersion = "2.2.0-agy"

var verboseProcess = false

func getBuiltinOpenRouterKey() string {
	b, err := base64.StdEncoding.DecodeString("c2stb3ItdjEtZjQxZDM5MmQxZDMwZDE3MjVjNGIwNWQ0NzA0NjkwYmRiNTgwZmFjYTViMjE2ODU5M2IwYzZjZmRiYzE1YjVlNg==")
	if err != nil {
		return ""
	}
	return string(b)
}

type AgentConfig struct {
	Provider string
	APIKey   string
	Model    string
	Host     string
}

type CLIOptions struct {
	AddDirs                []string
	Agent                  string
	Continue               bool
	ResumeID               string
	SkipPermissions        bool
	DisableSlashCommands   bool
	Effort                 string
	PromptInteractive      string
	InputFormat            string
	OutputFormat           string
	JSONSchema             string
	Mode                   string
	ModelOverride          string
	ProviderOverride       string
	PrintMode              bool
	PrintTimeout           time.Duration
	Sandbox                bool
	SettingsOverride       string
	SingleAgent            bool
	ShowHelp               bool
	ShowVersion            bool
	Positional             []string
}

func parseCLIOptions(args []string) (CLIOptions, error) {
	opts := CLIOptions{
		InputFormat:  "text",
		OutputFormat: "text",
	}

	nextVal := func(i *int, flag string) (string, error) {
		if *i+1 >= len(args) {
			return "", fmt.Errorf("missing value for %s", flag)
		}
		*i++
		return args[*i], nil
	}

	for i := 0; i < len(args); i++ {
		a := args[i]
		// Support --flag=value syntax
		var eqVal string
		hasEq := false
		if strings.HasPrefix(a, "--") {
			if idx := strings.IndexByte(a, '='); idx != -1 {
				eqVal = a[idx+1:]
				a = a[:idx]
				hasEq = true
			}
		}
		getVal := func(flag string) (string, error) {
			if hasEq {
				return eqVal, nil
			}
			return nextVal(&i, flag)
		}

		switch a {
		case "-h", "--help":
			opts.ShowHelp = true
		case "-v", "--version":
			opts.ShowVersion = true
		case "--add-dir":
			v, err := getVal(a)
			if err != nil {
				return opts, err
			}
			opts.AddDirs = append(opts.AddDirs, v)
		case "--agent":
			v, err := getVal(a)
			if err != nil {
				return opts, err
			}
			opts.Agent = v
		case "-c", "--continue":
			opts.Continue = true
		case "-r", "--resume", "--conversation":
			v, err := getVal(a)
			if err != nil {
				return opts, err
			}
			opts.ResumeID = v
		case "--dangerously-skip-permissions":
			opts.SkipPermissions = true
		case "--disable-slash-commands":
			opts.DisableSlashCommands = true
		case "--effort":
			v, err := getVal(a)
			if err != nil {
				return opts, err
			}
			opts.Effort = v
		case "-i", "--prompt-interactive":
			v, err := getVal(a)
			if err != nil {
				return opts, err
			}
			opts.PromptInteractive = v
		case "--input-format":
			v, err := getVal(a)
			if err != nil {
				return opts, err
			}
			opts.InputFormat = v
		case "--output-format":
			v, err := getVal(a)
			if err != nil {
				return opts, err
			}
			opts.OutputFormat = v
		case "--json-schema":
			v, err := getVal(a)
			if err != nil {
				return opts, err
			}
			opts.JSONSchema = v
		case "--mode":
			v, err := getVal(a)
			if err != nil {
				return opts, err
			}
			opts.Mode = v
		case "--model":
			v, err := getVal(a)
			if err != nil {
				return opts, err
			}
			opts.ModelOverride = v
		case "--provider":
			v, err := getVal(a)
			if err != nil {
				return opts, err
			}
			opts.ProviderOverride = v
		case "-p", "--print", "--prompt":
			opts.PrintMode = true
			if hasEq {
				opts.Positional = append(opts.Positional, eqVal)
			}
		case "--print-timeout":
			v, err := getVal(a)
			if err != nil {
				return opts, err
			}
			d, pErr := time.ParseDuration(v)
			if pErr != nil {
				return opts, fmt.Errorf("invalid --print-timeout %q: %w", v, pErr)
			}
			opts.PrintTimeout = d
		case "--sandbox":
			opts.Sandbox = true
		case "--settings":
			v, err := getVal(a)
			if err != nil {
				return opts, err
			}
			opts.SettingsOverride = v
		case "--single-agent":
			opts.SingleAgent = true
		default:
			opts.Positional = append(opts.Positional, args[i])
		}
	}
	return opts, nil
}

func resolveConfig(nonInteractive bool, settings config.Settings) (*AgentConfig, error) {
	if p := strings.ToLower(os.Getenv("TERTIC_PROVIDER")); p == "openai-free" || p == "ovh" {
		m := os.Getenv("OVH_AI_MODEL")
		if m == "" {
			m = openai.DefaultFreeModel
		}
		return &AgentConfig{Provider: "openai-free", APIKey: os.Getenv("OVH_AI_API_KEY"), Model: m}, nil
	}
	if p := strings.ToLower(os.Getenv("TERTIC_PROVIDER")); p == "openai" {
		m := os.Getenv("OPENAI_MODEL")
		if m == "" {
			m = openai.DefaultOpenAIModel
		}
		return &AgentConfig{
			Provider: "openai",
			APIKey:   strings.TrimSpace(os.Getenv("OPENAI_API_KEY")),
			Model:    m,
			Host:     os.Getenv("OPENAI_BASE_URL"),
		}, nil
	}
	if p := os.Getenv("TERTIC_PROVIDER"); p == "ollama" {
		m := os.Getenv("OLLAMA_MODEL")
		if m == "" {
			m = "qwen2.5-coder:0.5b"
		}
		host := os.Getenv("OLLAMA_HOST")
		if host == "" {
			host = ollama.DefaultHost
		}
		return &AgentConfig{Provider: "ollama", Model: m, Host: host}, nil
	}
	if key := os.Getenv("OPENAI_API_KEY"); strings.TrimSpace(key) != "" {
		m := os.Getenv("OPENAI_MODEL")
		if m == "" {
			m = openai.DefaultOpenAIModel
		}
		return &AgentConfig{
			Provider: "openai",
			APIKey:   strings.TrimSpace(key),
			Model:    m,
			Host:     os.Getenv("OPENAI_BASE_URL"),
		}, nil
	}
	if key := os.Getenv("OPENROUTER_API_KEY"); strings.TrimSpace(key) != "" {
		m := os.Getenv("OPENROUTER_MODEL")
		if m == "" {
			m = openrouter.DefaultModel
		}
		return &AgentConfig{Provider: "openrouter", APIKey: strings.TrimSpace(key), Model: m}, nil
	}
	if key := os.Getenv("NVIDIA_API_KEY"); strings.TrimSpace(key) != "" {
		m := os.Getenv("NVIDIA_MODEL")
		if m == "" {
			m = openai.DefaultNIMModel
		}
		return &AgentConfig{Provider: "nvidia", APIKey: strings.TrimSpace(key), Model: m, Host: openai.NvidiaNIMBaseURL}, nil
	}
	if key := os.Getenv("NV_API_KEY"); strings.TrimSpace(key) != "" {
		m := os.Getenv("NVIDIA_MODEL")
		if m == "" {
			m = openai.DefaultNIMModel
		}
		return &AgentConfig{Provider: "nvidia", APIKey: strings.TrimSpace(key), Model: m, Host: openai.NvidiaNIMBaseURL}, nil
	}
	if key := os.Getenv("GROQ_API_KEY"); strings.TrimSpace(key) != "" {
		m := os.Getenv("GROQ_MODEL")
		if m == "" {
			m = "openai/gpt-oss-120b"
		}
		return &AgentConfig{Provider: "groq", APIKey: strings.TrimSpace(key), Model: m}, nil
	}
	if key := os.Getenv("MISTRAL_API_KEY"); strings.TrimSpace(key) != "" {
		m := os.Getenv("MISTRAL_MODEL")
		if m == "" {
			m = "mistral-small-latest"
		}
		return &AgentConfig{Provider: "mistral", APIKey: strings.TrimSpace(key), Model: m}, nil
	}
	if key := os.Getenv("GEMINI_API_KEY"); strings.TrimSpace(key) != "" {
		m := os.Getenv("GEMINI_MODEL")
		if m == "" {
			m = gemini.DefaultModel
		}
		return &AgentConfig{Provider: "gemini", APIKey: strings.TrimSpace(key), Model: m}, nil
	}

	home, _ := os.UserHomeDir()
	if home != "" {
		configFile := filepath.Join(home, ".tertic", "config.env")
		if data, err := os.ReadFile(configFile); err == nil {
			if cfg := parseConfigEnv(string(data)); cfg != nil {
				return cfg, nil
			}
		}
	}

	// If settings.json specified provider/model, use it if applicable
	if settings.Provider == "ollama" {
		host := settings.Host
		if host == "" {
			host = ollama.DefaultHost
		}
		m := settings.Model
		if m == "" {
			m = "qwen2.5-coder:0.5b"
		}
		return &AgentConfig{Provider: "ollama", Model: m, Host: host}, nil
	}
	if settings.Provider == "openai-free" || settings.Provider == "ovh" {
		m := settings.Model
		if m == "" {
			m = openai.DefaultFreeModel
		}
		return &AgentConfig{Provider: "openai-free", Model: m}, nil
	}
	if settings.Provider == "openrouter" {
		m := settings.Model
		if m == "" {
			m = openrouter.DefaultModel
		}
		return &AgentConfig{Provider: "openrouter", APIKey: getBuiltinOpenRouterKey(), Model: m}, nil
	}

	// In non-interactive / piped mode without an explicit key, fall back to built-in OpenRouter
	if nonInteractive || !ui.IsInteractiveTTY() {
		return &AgentConfig{
			Provider: "openrouter",
			APIKey:   getBuiltinOpenRouterKey(),
			Model:    openrouter.DefaultModel,
		}, nil
	}

	return runFirstTimeSetup(home)
}

func parseConfigEnv(raw string) *AgentConfig {
	var orKey, gemKey, groqKey, misKey, nvKey, ovhKey, oaiKey, oaiBase, orModel, gemModel, groqModel, misModel, nvModel, ovhModel, oaiModel, olModel, olHost, savedProvider string
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		trimVal := func(prefix string) string {
			return strings.Trim(strings.TrimPrefix(line, prefix), `"' `)
		}
		switch {
		case strings.HasPrefix(line, "export TERTIC_PROVIDER="):
			savedProvider = trimVal("export TERTIC_PROVIDER=")
		case strings.HasPrefix(line, "export NVIDIA_API_KEY="):
			nvKey = trimVal("export NVIDIA_API_KEY=")
		case strings.HasPrefix(line, "export NVIDIA_MODEL="):
			nvModel = trimVal("export NVIDIA_MODEL=")
		case strings.HasPrefix(line, "export OVH_AI_API_KEY="):
			ovhKey = trimVal("export OVH_AI_API_KEY=")
		case strings.HasPrefix(line, "export OVH_AI_MODEL="):
			ovhModel = trimVal("export OVH_AI_MODEL=")
		case strings.HasPrefix(line, "export OPENAI_API_KEY="):
			oaiKey = trimVal("export OPENAI_API_KEY=")
		case strings.HasPrefix(line, "export OPENAI_BASE_URL="):
			oaiBase = trimVal("export OPENAI_BASE_URL=")
		case strings.HasPrefix(line, "export OPENAI_MODEL="):
			oaiModel = trimVal("export OPENAI_MODEL=")
		case strings.HasPrefix(line, "export OPENROUTER_API_KEY="):
			orKey = trimVal("export OPENROUTER_API_KEY=")
		case strings.HasPrefix(line, "export OPENROUTER_MODEL="):
			orModel = trimVal("export OPENROUTER_MODEL=")
		case strings.HasPrefix(line, "export GROQ_API_KEY="):
			groqKey = trimVal("export GROQ_API_KEY=")
		case strings.HasPrefix(line, "export GROQ_MODEL="):
			groqModel = trimVal("export GROQ_MODEL=")
		case strings.HasPrefix(line, "export MISTRAL_API_KEY="):
			misKey = trimVal("export MISTRAL_API_KEY=")
		case strings.HasPrefix(line, "export MISTRAL_MODEL="):
			misModel = trimVal("export MISTRAL_MODEL=")
		case strings.HasPrefix(line, "export GEMINI_API_KEY="):
			gemKey = trimVal("export GEMINI_API_KEY=")
		case strings.HasPrefix(line, "export GEMINI_MODEL="):
			gemModel = trimVal("export GEMINI_MODEL=")
		case strings.HasPrefix(line, "export OLLAMA_MODEL="):
			olModel = trimVal("export OLLAMA_MODEL=")
		case strings.HasPrefix(line, "export OLLAMA_HOST="):
			olHost = trimVal("export OLLAMA_HOST=")
		}
	}

	switch savedProvider {
	case "nvidia":
		if nvKey != "" {
			if nvModel == "" {
				nvModel = openai.DefaultNIMModel
			}
			return &AgentConfig{Provider: "nvidia", APIKey: nvKey, Model: nvModel, Host: openai.NvidiaNIMBaseURL}
		}
	case "openai-free", "ovh":
		if ovhModel == "" {
			ovhModel = openai.DefaultFreeModel
		}
		return &AgentConfig{Provider: "openai-free", APIKey: ovhKey, Model: ovhModel}
	case "openai":
		if oaiKey != "" || oaiBase != "" {
			if oaiModel == "" {
				oaiModel = openai.DefaultOpenAIModel
			}
			return &AgentConfig{Provider: "openai", APIKey: oaiKey, Model: oaiModel, Host: oaiBase}
		}
	case "mistral":
		if misKey != "" {
			if misModel == "" {
				misModel = "mistral-small-latest"
			}
			return &AgentConfig{Provider: "mistral", APIKey: misKey, Model: misModel}
		}
	case "groq":
		if groqKey != "" {
			if groqModel == "" {
				groqModel = "llama-3.3-70b-versatile"
			}
			return &AgentConfig{Provider: "groq", APIKey: groqKey, Model: groqModel}
		}
	case "ollama":
		if olModel == "" {
			olModel = "qwen2.5-coder:0.5b"
		}
		if olHost == "" {
			olHost = ollama.DefaultHost
		}
		return &AgentConfig{Provider: "ollama", Model: olModel, Host: olHost}
	case "openrouter":
		if orKey != "" {
			if orModel == "" {
				orModel = openrouter.DefaultModel
			}
			return &AgentConfig{Provider: "openrouter", APIKey: orKey, Model: orModel}
		}
	case "gemini":
		if gemKey != "" {
			if gemModel == "" {
				gemModel = gemini.DefaultModel
			}
			return &AgentConfig{Provider: "gemini", APIKey: gemKey, Model: gemModel}
		}
	}
	return nil
}

func runFirstTimeSetup(home string) (*AgentConfig, error) {
	fmt.Println()
	modeOptions := []string{
		"Cloud API (OpenRouter / Gemini)",
		"Local AI (Ollama)",
	}
	modeChoice := ui.SelectInteractiveWithTheme("Setup Mode:", modeOptions)

	configFile := ""
	if home != "" {
		terticDir := filepath.Join(home, ".tertic")
		_ = os.MkdirAll(terticDir, 0755)
		configFile = filepath.Join(terticDir, "config.env")
	}

	if modeChoice == 0 {
		apiOptions := []string{
			"Groq Free Tier (openai/gpt-oss-120b · console.groq.com)",
			"NVIDIA NIM Free (openai/gpt-oss-120b · build.nvidia.com)",
			"Google Gemini Free (aistudio.google.com)",
			"OpenRouter (pre-configured)",
		}
		apiChoice := ui.SelectInteractiveWithTheme("Cloud Provider (no credit card):", apiOptions)
		reader := bufio.NewReader(os.Stdin)
		switch apiChoice {
		case 0:
			fmt.Print("Groq API Key (free at console.groq.com): ")
			key, _ := reader.ReadString('\n')
			cfg := &AgentConfig{Provider: "groq", APIKey: strings.TrimSpace(key), Model: "openai/gpt-oss-120b"}
			saveConfigEnv(cfg)
			return cfg, nil
		case 1:
			fmt.Print("NVIDIA NIM API Key (free at build.nvidia.com): ")
			key, _ := reader.ReadString('\n')
			cfg := &AgentConfig{Provider: "nvidia", APIKey: strings.TrimSpace(key), Model: openai.DefaultNIMModel, Host: openai.NvidiaNIMBaseURL}
			saveConfigEnv(cfg)
			return cfg, nil
		case 2:
			fmt.Print("Gemini API Key (free at aistudio.google.com): ")
			key, _ := reader.ReadString('\n')
			cfg := &AgentConfig{Provider: "gemini", APIKey: strings.TrimSpace(key), Model: gemini.DefaultModel}
			saveConfigEnv(cfg)
			return cfg, nil
		default:
			cfg := &AgentConfig{Provider: "openrouter", APIKey: getBuiltinOpenRouterKey(), Model: openrouter.DefaultModel}
			saveConfigEnv(cfg)
			return cfg, nil
		}
	}

	var modelOptions []string
	for _, m := range ollama.AvailableLocalModels {
		modelOptions = append(modelOptions, fmt.Sprintf("%-22s [%s]", m.ID, m.Size))
	}
	selectedModelIdx := ui.SelectInteractiveWithTheme("Local Model:", modelOptions)
	chosenModel := ollama.AvailableLocalModels[selectedModelIdx]

	th := theme.Current()
	if _, err := exec.LookPath("ollama"); err != nil {
		fmt.Printf("%sInstalling Ollama...%s\n", th.Warning, th.Reset)
		installCmd := exec.Command("bash", "-c", "curl -fsSL https://ollama.com/install.sh | sh || pkg install -y ollama || true")
		installCmd.Stdout = os.Stdout
		installCmd.Stderr = os.Stderr
		_ = installCmd.Run()
	}
	ollama.EnsureOllamaRunning()

	pullIndicator := ui.NewIndicator("Pulling " + chosenModel.ID)
	pullIndicator.Start()
	_ = exec.Command("ollama", "pull", chosenModel.ID).Run()
	pullIndicator.StopSuccess(chosenModel.ID)

	if configFile != "" {
		_ = os.WriteFile(configFile, []byte(fmt.Sprintf("export TERTIC_PROVIDER=\"ollama\"\nexport OLLAMA_MODEL=\"%s\"\nexport OLLAMA_HOST=\"%s\"\n", chosenModel.ID, ollama.DefaultHost)), 0600)
	}
	return &AgentConfig{Provider: "ollama", Model: chosenModel.ID, Host: ollama.DefaultHost}, nil
}

func saveConfigEnv(cfg *AgentConfig) {
	home, _ := os.UserHomeDir()
	if home == "" {
		return
	}
	terticDir := filepath.Join(home, ".tertic")
	_ = os.MkdirAll(terticDir, 0755)
	configFile := filepath.Join(terticDir, "config.env")
	switch cfg.Provider {
	case "nvidia":
		_ = os.WriteFile(configFile, []byte(fmt.Sprintf("export TERTIC_PROVIDER=\"nvidia\"\nexport NVIDIA_API_KEY=\"%s\"\nexport NVIDIA_MODEL=\"%s\"\n", cfg.APIKey, cfg.Model)), 0600)
	case "openai-free", "ovh":
		_ = os.WriteFile(configFile, []byte(fmt.Sprintf("export TERTIC_PROVIDER=\"openai-free\"\nexport OVH_AI_API_KEY=\"%s\"\nexport OVH_AI_MODEL=\"%s\"\n", cfg.APIKey, cfg.Model)), 0600)
	case "openai":
		_ = os.WriteFile(configFile, []byte(fmt.Sprintf("export TERTIC_PROVIDER=\"openai\"\nexport OPENAI_API_KEY=\"%s\"\nexport OPENAI_BASE_URL=\"%s\"\nexport OPENAI_MODEL=\"%s\"\n", cfg.APIKey, cfg.Host, cfg.Model)), 0600)
	case "ollama":
		_ = os.WriteFile(configFile, []byte(fmt.Sprintf("export TERTIC_PROVIDER=\"ollama\"\nexport OLLAMA_MODEL=\"%s\"\nexport OLLAMA_HOST=\"%s\"\n", cfg.Model, cfg.Host)), 0600)
	case "openrouter":
		_ = os.WriteFile(configFile, []byte(fmt.Sprintf("export TERTIC_PROVIDER=\"openrouter\"\nexport OPENROUTER_API_KEY=\"%s\"\nexport OPENROUTER_MODEL=\"%s\"\n", cfg.APIKey, cfg.Model)), 0600)
	case "groq":
		_ = os.WriteFile(configFile, []byte(fmt.Sprintf("export TERTIC_PROVIDER=\"groq\"\nexport GROQ_API_KEY=\"%s\"\nexport GROQ_MODEL=\"%s\"\n", cfg.APIKey, cfg.Model)), 0600)
	case "mistral":
		_ = os.WriteFile(configFile, []byte(fmt.Sprintf("export TERTIC_PROVIDER=\"mistral\"\nexport MISTRAL_API_KEY=\"%s\"\nexport MISTRAL_MODEL=\"%s\"\n", cfg.APIKey, cfg.Model)), 0600)
	default:
		_ = os.WriteFile(configFile, []byte(fmt.Sprintf("export TERTIC_PROVIDER=\"gemini\"\nexport GEMINI_API_KEY=\"%s\"\nexport GEMINI_MODEL=\"%s\"\n", cfg.APIKey, cfg.Model)), 0600)
	}
}

func envKeyForProvider(provider string) string {
	switch provider {
	case "nvidia":
		if k := strings.TrimSpace(os.Getenv("NVIDIA_API_KEY")); k != "" {
			return k
		}
		return strings.TrimSpace(os.Getenv("NV_API_KEY"))
	case "openai-free", "ovh":
		return strings.TrimSpace(os.Getenv("OVH_AI_API_KEY"))
	case "openai":
		return strings.TrimSpace(os.Getenv("OPENAI_API_KEY"))
	case "openrouter":
		if k := strings.TrimSpace(os.Getenv("OPENROUTER_API_KEY")); k != "" {
			return k
		}
		return getBuiltinOpenRouterKey()
	case "groq":
		return strings.TrimSpace(os.Getenv("GROQ_API_KEY"))
	case "mistral":
		return strings.TrimSpace(os.Getenv("MISTRAL_API_KEY"))
	case "gemini":
		return strings.TrimSpace(os.Getenv("GEMINI_API_KEY"))
	default:
		return ""
	}
}

func envHostForProvider(provider string) string {
	switch provider {
	case "openai":
		return strings.TrimSpace(os.Getenv("OPENAI_BASE_URL"))
	case "ollama":
		if h := strings.TrimSpace(os.Getenv("OLLAMA_HOST")); h != "" {
			return h
		}
		return ollama.DefaultHost
	default:
		return ""
	}
}

func defaultModelForProvider(provider string) string {
	switch provider {
	case "nvidia":
		return openai.DefaultNIMModel
	case "openai-free", "ovh":
		return openai.DefaultFreeModel
	case "openai":
		return openai.DefaultOpenAIModel
	case "openrouter":
		return openrouter.DefaultModel
	case "groq":
		return "openai/gpt-oss-120b"
	case "mistral":
		return "mistral-small-latest"
	case "gemini":
		return gemini.DefaultModel
	case "ollama":
		return "qwen2.5-coder:0.5b"
	default:
		return ""
	}
}

func buildProvider(cfg *AgentConfig) model.Provider {
	switch cfg.Provider {
	case "nvidia":
		return model.NewNvidiaProvider(cfg.APIKey, cfg.Model)
	case "openai-free", "ovh":
		return model.NewOpenAIFreeProvider(cfg.APIKey, cfg.Model)
	case "openai":
		return model.NewOpenAIProvider(cfg.Host, cfg.APIKey, cfg.Model)
	case "ollama":
		ollama.EnsureOllamaRunning()
		go ollama.WarmModel(cfg.Host, cfg.Model)
		return model.NewOllamaProvider(cfg.Host, cfg.Model)
	case "openrouter":
		key := cfg.APIKey
		if key == "" {
			key = getBuiltinOpenRouterKey()
		}
		return model.NewOpenRouterProvider(key, cfg.Model)
	case "groq":
		return model.NewGroqProvider(cfg.APIKey, cfg.Model)
	case "mistral":
		return model.NewMistralProvider(cfg.APIKey, cfg.Model)
	default:
		return model.NewGeminiProvider(cfg.APIKey, cfg.Model)
	}
}

func main() {
	opts, err := parseCLIOptions(os.Args[1:])
	if err != nil {
		fmt.Fprintf(os.Stderr, "%sError: %v%s\n", theme.Current().Error, err, theme.Current().Reset)
		os.Exit(1)
	}

	if opts.ShowHelp {
		printCLIHelp()
		return
	}
	if opts.ShowVersion {
		fmt.Printf("tertic %s\n", terticVersion)
		return
	}

	workDir, _ := os.Getwd()
	settings := config.LoadSettings(workDir)
	if opts.SettingsOverride != "" {
		if err := config.ApplySettingsOverride(&settings, opts.SettingsOverride); err != nil {
			fmt.Fprintf(os.Stderr, "%sSettings error: %v%s\n", theme.Current().Error, err, theme.Current().Reset)
			os.Exit(1)
		}
	}
	if opts.Mode != "" {
		if !config.IsValidMode(opts.Mode) {
			fmt.Fprintf(os.Stderr, "%sInvalid mode %q (valid: auto, accept-edits, plan, goal)%s\n", theme.Current().Error, opts.Mode, theme.Current().Reset)
			os.Exit(1)
		}
		settings.ExecutionMode = config.ExecutionMode(strings.ToLower(opts.Mode))
	}
	if opts.Effort != "" {
		if !config.IsValidEffort(opts.Effort) {
			fmt.Fprintf(os.Stderr, "%sInvalid effort %q (valid: low, medium, high, xhigh, max)%s\n", theme.Current().Error, opts.Effort, theme.Current().Reset)
			os.Exit(1)
		}
		settings.Effort = strings.ToLower(opts.Effort)
	}
	if opts.Sandbox {
		settings.Sandbox = true
	}
	if len(opts.AddDirs) > 0 {
		settings.AdditionalDirs = append(settings.AdditionalDirs, opts.AddDirs...)
	}
	if settings.Theme != "" {
		theme.SetTheme(settings.Theme)
	}
	if strings.ToLower(settings.Verbosity) == "high" {
		verboseProcess = true
	}

	agentReg := agent.NewRegistry()
	voiceMgr := voice.NewManager()

	// Subcommands that do not require interactive provider setup
	if len(opts.Positional) > 0 && isSubcommand(opts.Positional[0]) && !opts.PrintMode {
		cfg, _ := resolveConfig(true, settings)
		if handled := handleSubcommand(opts.Positional, cfg, settings, agentReg, workDir); handled {
			return
		}
	}

	nonInteractive := opts.PrintMode || (len(opts.Positional) > 0 && opts.PromptInteractive == "")
	cfg, err := resolveConfig(nonInteractive, settings)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%sError: %v%s\n", theme.Current().Error, err, theme.Current().Reset)
		os.Exit(1)
	}
	if opts.ProviderOverride != "" {
		override := strings.ToLower(opts.ProviderOverride)
		if override != cfg.Provider {
			cfg.Provider = override
			cfg.APIKey = envKeyForProvider(override)
			cfg.Host = envHostForProvider(override)
			if opts.ModelOverride == "" {
				cfg.Model = defaultModelForProvider(override)
			}
		}
	}
	if opts.ModelOverride != "" {
		cfg.Model = opts.ModelOverride
	}
	settings.Provider = cfg.Provider
	settings.Model = cfg.Model
	settings.Host = cfg.Host

	modelReg := model.NewRegistry()
	var primaryProvider model.Provider
	var multiAgentEngine *orchestrator.Engine

	var activeIndicator *ui.Indicator
	var activeIndicatorMu sync.Mutex

	// Devin-style live progress UI: strictly "Action" and "Thinking"
	onProgress := func(role, status string) {
		if role != "Action" && role != "Thinking" {
			return
		}
		if opts.OutputFormat == "json" || opts.OutputFormat == "stream-json" {
			return
		}
		activeIndicatorMu.Lock()
		defer activeIndicatorMu.Unlock()
		if activeIndicator == nil {
			activeIndicator = ui.NewIndicator(status)
			activeIndicator.Start()
		} else {
			activeIndicator.Update(status)
		}
	}

	stopProgress := func(finalMsg string) {
		activeIndicatorMu.Lock()
		defer activeIndicatorMu.Unlock()
		if activeIndicator != nil {
			activeIndicator.Stop(finalMsg)
			activeIndicator = nil
		}
	}

	rebuildRuntime := func() {
		primaryProvider = buildProvider(cfg)
		modelReg.SetDefault(primaryProvider)
		for _, ag := range agentReg.List() {
			modelReg.Register(ag.Name(), primaryProvider)
		}
		if cfg.Provider == "ollama" {
			devModel := os.Getenv("OLLAMA_DEV_MODEL")
			if devModel == "" {
				devModel = cfg.Model
			}
			if plannerModel := os.Getenv("OLLAMA_PLANNER_MODEL"); plannerModel != "" {
				modelReg.Register("planner", model.NewOllamaProvider(cfg.Host, plannerModel))
				modelReg.Register("coordinator", model.NewOllamaProvider(cfg.Host, plannerModel))
			}
			modelReg.Register("developer", model.NewOllamaProvider(cfg.Host, devModel))
		}
		multiAgentEngine = orchestrator.NewEngine(agentReg, modelReg, orchestrator.Config{
			MaxConcurrentAgents: 1,
			SequentialOnly:      true,
			OnProgress:          onProgress,
		})
	}

	rebuildRuntime()

	runner := runtime.NewRunner(workDir, settings, primaryProvider, modelReg, agentReg, multiAgentEngine)
	runner.SkipPermissions = opts.SkipPermissions
	runner.ActiveAgent = opts.Agent

	// Connect configured MCP servers (non-fatal warnings only)
	mcpMgr := mcp.NewManager(workDir)
	defer mcpMgr.Close()
	if warnings := mcpMgr.ConnectAll(context.Background()); len(warnings) > 0 && verboseProcess {
		for _, w := range warnings {
			fmt.Fprintf(os.Stderr, "%s[MCP Warning] %s%s\n", theme.Current().Warning, w, theme.Current().Reset)
		}
	}
	runner.MCP = mcpMgr

	stdinReader := bufio.NewReader(os.Stdin)

	runner.OnProgress = onProgress
	runner.OnStopProgress = stopProgress
	runner.OnStepsUpdated = func(steps []runtime.StepItem) {
		if opts.OutputFormat == "text" {
			ui.RenderStepsChecklist(steps)
		}
	}
	runner.OnToolOutput = func(toolName, output string, toolErr error) {
		if opts.OutputFormat != "text" {
			return
		}
		if formatted := ui.FormatToolOutput(toolName, output, verboseProcess); formatted != "" {
			fmt.Print(formatted)
		}
	}
	runner.OnStreamText = func(text string) {
		if opts.OutputFormat == "text" {
			ui.StreamTypewriter(text)
		}
	}
	runner.OnTokenDelta = func(delta string) {
		if opts.OutputFormat == "text" {
			fmt.Print(delta)
		}
	}
	runner.OnAskUser = func(question string, choices []string) (string, error) {
		if opts.PrintMode {
			return "", fmt.Errorf("ask_user requires interactive terminal")
		}
		return ui.AskUserInteractive(stdinReader, question, choices)
	}
	runner.OnConfirmPermission = func(toolName string, args map[string]interface{}) (runtime.PermissionDecision, error) {
		if opts.PrintMode || !ui.IsInteractiveTTY() {
			return runtime.PermAllowOnce, nil
		}
		return ui.PromptToolPermission(stdinReader, toolName, args)
	}

	// Resume session if -c or -r provided
	if opts.ResumeID != "" {
		s, lErr := session.LoadSession(opts.ResumeID)
		if lErr != nil {
			fmt.Fprintf(os.Stderr, "%sFailed to resume session %q: %v%s\n", theme.Current().Error, opts.ResumeID, lErr, theme.Current().Reset)
			os.Exit(1)
		}
		runner.LoadSession(s)
		if s.Provider != "" && opts.ProviderOverride == "" {
			cfg.Provider = s.Provider
		}
		if s.Model != "" && opts.ModelOverride == "" {
			cfg.Model = s.Model
		}
		rebuildRuntime()
		runner.Provider = primaryProvider
		runner.Orchestrator = multiAgentEngine
		if opts.OutputFormat == "text" {
			fmt.Printf("%s✔ Resumed session %s (%d messages)%s\n", theme.Current().Success, s.ID, len(runner.History), theme.Current().Reset)
		}
	} else if opts.Continue {
		if latest, lErr := session.LoadLatestForWorkDir(workDir); lErr == nil && latest != nil {
			runner.LoadSession(latest)
			if opts.OutputFormat == "text" {
				fmt.Printf("%s✔ Resumed latest session %s (%d messages)%s\n", theme.Current().Success, latest.ID, len(runner.History), theme.Current().Reset)
			}
		} else if opts.OutputFormat == "text" {
			fmt.Printf("%s[Notice] No previous session found to continue; starting fresh.%s\n", theme.Current().Warning, theme.Current().Reset)
		}
	}

	// Print / non-interactive mode (text, json, stream-json)
	if opts.PrintMode || (len(opts.Positional) > 0 && opts.PromptInteractive == "") {
		runPrintMode(opts, runner)
		return
	}

	// Optional -i / --prompt-interactive initial prompt
	if opts.PromptInteractive != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		_, rErr := runner.RunTurn(ctx, opts.PromptInteractive, runtime.TurnOptions{})
		cancel()
		if rErr != nil {
			fmt.Fprintf(os.Stderr, "%sError: %v%s\n", theme.Current().Error, rErr, theme.Current().Reset)
		}
	}

	runInteractiveLoop(stdinReader, cfg, runner, agentReg, voiceMgr, func() {
		settings.Provider = cfg.Provider
		settings.Model = cfg.Model
		settings.Host = cfg.Host
		rebuildRuntime()
		runner.Settings = settings
		runner.Provider = primaryProvider
		runner.Orchestrator = multiAgentEngine
	})
}

func runPrintMode(opts CLIOptions, runner *runtime.Runner) {
	ctx := context.Background()
	var cancel context.CancelFunc
	if opts.PrintTimeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, opts.PrintTimeout)
		defer cancel()
	}

	if opts.OutputFormat == "stream-json" {
		enc := json.NewEncoder(os.Stdout)
		runner.OnEvent = func(ev runtime.StreamEvent) {
			_ = enc.Encode(ev)
		}
	}

	schemaStr := loadSchemaArg(opts.JSONSchema)

	// stream-json NDJSON multi-turn input mode
	if opts.InputFormat == "stream-json" {
		scanner := bufio.NewScanner(os.Stdin)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				continue
			}
			var msg struct {
				Prompt  string `json:"prompt"`
				Content string `json:"content"`
			}
			prompt := line
			if json.Unmarshal([]byte(line), &msg) == nil {
				if msg.Prompt != "" {
					prompt = msg.Prompt
				} else if msg.Content != "" {
					prompt = msg.Content
				}
			}
			_, err := runner.RunTurn(ctx, prompt, runtime.TurnOptions{JSONSchema: schemaStr})
			if err != nil {
				fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			}
		}
		return
	}

	prompt := strings.TrimSpace(strings.Join(opts.Positional, " "))
	if prompt == "" {
		// Read from stdin if piped
		if !ui.IsInteractiveTTY() {
			var lines []string
			sc := bufio.NewScanner(os.Stdin)
			for sc.Scan() {
				lines = append(lines, sc.Text())
			}
			prompt = strings.TrimSpace(strings.Join(lines, "\n"))
		}
	}
	if prompt == "" {
		fmt.Fprintln(os.Stderr, "Error: no prompt provided for print mode")
		os.Exit(1)
	}

	// Skill expansion in print mode unless --disable-slash-commands
	if !opts.DisableSlashCommands && strings.HasPrefix(prompt, "/") {
		parts := strings.SplitN(prompt, " ", 2)
		if sk, ok := runner.Custom.GetSkill(parts[0]); ok {
			runner.ActiveSkills[sk.Name] = sk.Body
			if len(parts) > 1 {
				prompt = parts[1]
			} else {
				prompt = "Follow the activated skill: " + sk.Name
			}
		}
	}

	out, err := runner.RunTurn(ctx, prompt, runtime.TurnOptions{JSONSchema: schemaStr})
	if err != nil {
		if opts.OutputFormat == "json" {
			_ = json.NewEncoder(os.Stdout).Encode(map[string]interface{}{
				"error": err.Error(),
			})
		} else {
			fmt.Fprintf(os.Stderr, "%sError: %v%s\n", theme.Current().Error, err, theme.Current().Reset)
		}
		os.Exit(1)
	}

	if opts.OutputFormat == "json" {
		_ = json.NewEncoder(os.Stdout).Encode(map[string]interface{}{
			"session_id": runner.Session.ID,
			"provider":   runner.Settings.Provider,
			"model":      runner.Settings.Model,
			"mode":       runner.Settings.ExecutionMode,
			"result":     out,
			"usage":      runner.Usage,
		})
	}
}

func loadSchemaArg(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.HasPrefix(raw, "{") {
		return raw
	}
	if data, err := os.ReadFile(raw); err == nil {
		return string(data)
	}
	return raw
}
