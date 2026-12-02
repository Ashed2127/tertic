package ui

import (
	"fmt"
	"strings"

	"github.com/Ashed2127/tertic/internal/commands"
	"github.com/Ashed2127/tertic/internal/theme"
	"github.com/Ashed2127/tertic/internal/voice"
)

// RenderBanner renders the modern minimalist Tertic header
func RenderBanner(version, provider, modelName, workDir string, inputMode voice.InputMode) {
	RenderBannerWithMode(version, provider, modelName, workDir, inputMode, "auto", true)
}

// RenderBannerWithMode renders a clean, compact agy-style header.
func RenderBannerWithMode(version, provider, modelName, workDir string, inputMode voice.InputMode, execMode string, showTips bool) {
	th := theme.Current()

	execBadge := strings.ToLower(execMode)
	if execBadge == "" {
		execBadge = "auto"
	}

	shortDir := workDir
	if len(shortDir) > 36 {
		shortDir = "..." + shortDir[len(shortDir)-33:]
	}

	modeExtra := ""
	if inputMode == voice.ModeVoice {
		modeExtra = fmt.Sprintf(" · %svoice%s", th.RecordColor, th.Reset)
	} else if inputMode == voice.ModeHybrid {
		modeExtra = fmt.Sprintf(" · %shybrid%s", th.Secondary, th.Reset)
	}

	fmt.Printf("\n%s%stertic%s %s%s · %s/%s · %s%s%s\n",
		th.Primary, th.Bold, th.Reset,
		th.Muted, version, provider, modelName,
		th.Success, execBadge, th.Reset)
	fmt.Printf("%s%s · /help%s%s\n\n", th.Muted, shortDir, th.Reset, modeExtra)
}

// RenderHelp prints a compact categorized help reference
func RenderHelp() {
	th := theme.Current()
	fmt.Println()

	categories := []commands.Category{
		commands.CategoryGeneral,
		commands.CategoryWorkflow,
		commands.CategoryModels,
		commands.CategoryAgents,
		commands.CategoryVoice,
		commands.CategoryConfig,
		commands.CategorySession,
		commands.CategoryExtensions,
		commands.CategoryDeveloper,
	}

	allCmds := commands.Default().ListAll()
	for _, cat := range categories {
		var catCmds []commands.Command
		for _, c := range allCmds {
			if c.Category == cat {
				catCmds = append(catCmds, c)
			}
		}
		if len(catCmds) == 0 {
			continue
		}

		fmt.Printf(" %s%s[%s]%s\n", th.Bold, th.Secondary, cat, th.Reset)
		for _, c := range catCmds {
			fmt.Printf("   %s%-12s%s %s%s%s\n", th.Primary, c.Name, th.Reset, th.Muted, c.Description, th.Reset)
		}
		fmt.Println()
	}
}

// RenderInputPrompt renders a distinctive, clean input prompt line
func RenderInputPrompt(mode voice.InputMode) string {
	th := theme.Current()
	switch mode {
	case voice.ModeVoice:
		return fmt.Sprintf("%s%s[voice] ❯%s ", th.RecordColor, th.Bold, th.Reset)
	case voice.ModeHybrid:
		return fmt.Sprintf("%s%s[hybrid] ❯%s ", th.Secondary, th.Bold, th.Reset)
	default:
		return fmt.Sprintf("%s%st ❯%s ", th.Primary, th.Bold, th.Reset)
	}
}
