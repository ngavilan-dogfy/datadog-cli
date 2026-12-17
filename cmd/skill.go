package cmd

import (
	"bytes"
	"embed"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
)

// The /datadog skill (SKILL.md + references/*) ships inside the binary so it
// always matches the commands this version has. The copy in
// .claude/skills/datadog is identical and verified by TestSkillCopiesMatch.
//
//go:embed all:skill_data
var skillFS embed.FS

//go:embed skill_data/SKILL.md
var skillMD []byte

var (
	skillQuiet  bool
	skillTarget string
)

type skillAgentTarget struct {
	ID       string
	Label    string
	ProbeDir string // relative to $HOME; if present, target is auto-detected
	RelDir   string // skill directory relative to $HOME
}

var skillTargets = []skillAgentTarget{
	{ID: "claude", Label: "Claude Code", ProbeDir: ".claude", RelDir: filepath.Join(".claude", "skills", "datadog")},
	{ID: "codex", Label: "Codex", ProbeDir: ".codex", RelDir: filepath.Join(".codex", "skills", "datadog")},
	{ID: "cursor", Label: "Cursor", ProbeDir: ".cursor", RelDir: filepath.Join(".cursor", "skills", "datadog")},
	{ID: "antigravity", Label: "Antigravity", ProbeDir: ".gemini", RelDir: filepath.Join(".gemini", "config", "skills", "datadog")},
	{ID: "agents", Label: "Agents (standard)", ProbeDir: ".agents", RelDir: filepath.Join(".agents", "skills", "datadog")},
}

var skillCmd = &cobra.Command{
	Use:   "skill",
	Short: "Manage the /datadog agent skill (Claude Code, Codex, Cursor, Antigravity)",
	Long: `Install, update or remove the /datadog skill (SKILL.md + references/) for AI
coding agents, so sessions know how to investigate alerts, logs, traces,
metrics, dashboards and monitors with progressive disclosure and read-only
auto-approval.

By default (--target auto), installs to every agent detected on your machine
(~/.claude, ~/.codex, ~/.cursor, ~/.gemini, ~/.agents), falling back to Claude
Code if none are present yet. 'datadog update' refreshes installed copies.

Examples:
  datadog skill install                      # install/refresh for all detected agents
  datadog skill install --target claude      # only Claude Code
  datadog skill install --target claude,codex
  datadog skill install --target all         # all supported agent directories
  datadog skill status
  datadog skill remove`,
}

func skillPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("cannot find your home folder: %w", err)
	}
	return filepath.Join(home, ".claude", "skills", "datadog", "SKILL.md"), nil
}

func resolveSkillTargets(spec string, forInstall bool) ([]skillAgentTarget, string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, "", fmt.Errorf("cannot find your home folder: %w", err)
	}
	spec = strings.TrimSpace(strings.ToLower(spec))
	if spec == "" || spec == "auto" {
		var detected []skillAgentTarget
		for _, t := range skillTargets {
			_, probeErr := os.Stat(filepath.Join(home, t.ProbeDir))
			_, instErr := os.Stat(filepath.Join(home, t.RelDir, "SKILL.md"))
			if probeErr == nil || instErr == nil {
				detected = append(detected, t)
			}
		}
		if len(detected) == 0 {
			detected = []skillAgentTarget{skillTargets[0]}
		}
		return detected, home, nil
	}
	if spec == "all" {
		return skillTargets, home, nil
	}

	byID := make(map[string]skillAgentTarget, len(skillTargets))
	for _, t := range skillTargets {
		byID[t.ID] = t
	}
	var out []skillAgentTarget
	seen := map[string]bool{}
	for _, part := range strings.Split(spec, ",") {
		id := strings.TrimSpace(part)
		if id == "" {
			continue
		}
		t, ok := byID[id]
		if !ok {
			return nil, "", fmt.Errorf("unknown --target %q — supported: auto, all, claude, codex, cursor, antigravity, agents", id)
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, t)
		}
	}
	if len(out) == 0 && forInstall {
		out = []skillAgentTarget{skillTargets[0]}
	}
	return out, home, nil
}

// Codex accepts a narrower frontmatter schema than Claude Code. Preserve
// the Claude slash-command hint in the shared source and other installs.
func skillFileForDir(destDir, rel string, data []byte) []byte {
	if rel != "SKILL.md" || filepath.Base(filepath.Dir(filepath.Dir(destDir))) != ".codex" {
		return data
	}
	lines := bytes.Split(data, []byte("\n"))
	for i := 1; i < len(lines) && string(lines[i]) != "---"; i++ {
		if bytes.HasPrefix(lines[i], []byte("argument-hint:")) {
			return bytes.Join(append(lines[:i], lines[i+1:]...), []byte("\n"))
		}
	}
	return data
}

func installSkillToDir(destDir string) error {
	return fs.WalkDir(skillFS, "skill_data", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel("skill_data", path)
		if err != nil {
			return err
		}
		target := destDir
		if rel != "." {
			target = filepath.Join(destDir, rel)
		}
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := skillFS.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, skillFileForDir(destDir, rel, data), 0o644)
	})
}

func skillDirCurrent(destDir string) bool {
	current := true
	_ = fs.WalkDir(skillFS, "skill_data", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel("skill_data", path)
		if err != nil {
			current = false
			return nil
		}
		want, err := skillFS.ReadFile(path)
		if err != nil {
			current = false
			return nil
		}
		got, err := os.ReadFile(filepath.Join(destDir, rel))
		if err != nil || !bytes.Equal(got, skillFileForDir(destDir, rel, want)) {
			current = false
		}
		return nil
	})
	return current
}

var skillInstallCmd = &cobra.Command{
	Use:   "install",
	Short: "Install or refresh the /datadog skill (SKILL.md + references/)",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		targets, home, err := resolveSkillTargets(skillTarget, true)
		if err != nil {
			return err
		}
		if !skillQuiet {
			fmt.Println()
		}
		for _, t := range targets {
			destDir := filepath.Join(home, t.RelDir)
			if err := installSkillToDir(destDir); err != nil {
				return fmt.Errorf("install skill for %s: %w", t.Label, err)
			}
			if !skillQuiet {
				sayOK(t.Label + " skill installed " + wzMuted.Render(tildePath(destDir)))
			}
		}
		if skillQuiet {
			return nil
		}
		fmt.Println("    Use " + wzBold.Render("/datadog") + " in your agent session, or just ask:")
		fmt.Println(wzMuted.Render("    \"what's alerting?\", \"why is api slow since 10:00?\", \"show me the on-call dashboard\""))
		fmt.Println()
		return nil
	},
}

var skillRemoveCmd = &cobra.Command{
	Use:   "remove",
	Short: "Remove the /datadog skill from agent directories",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		targets, home, err := resolveSkillTargets(skillTarget, false)
		if err != nil {
			return err
		}
		removed := 0
		for _, t := range targets {
			destDir := filepath.Join(home, t.RelDir)
			if _, err := os.Stat(filepath.Join(destDir, "SKILL.md")); os.IsNotExist(err) {
				continue
			}
			if err := os.RemoveAll(destDir); err != nil {
				return fmt.Errorf("remove skill for %s: %w", t.Label, err)
			}
			sayOK(t.Label + " skill removed " + wzMuted.Render(tildePath(destDir)))
			removed++
		}
		if removed == 0 {
			sayInfo("The skill isn't installed.")
		}
		return nil
	},
}

var skillStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Check whether the /datadog skill is installed and current",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		targets, home, err := resolveSkillTargets(skillTarget, false)
		if err != nil {
			return err
		}
		for _, t := range targets {
			destDir := filepath.Join(home, t.RelDir)
			skillFile := filepath.Join(destDir, "SKILL.md")
			_, statErr := os.Stat(skillFile)
			switch {
			case os.IsNotExist(statErr):
				sayInfo(t.Label + ": not installed. Run: " + cmdHint("datadog skill install --target "+t.ID))
			case statErr != nil:
				return statErr
			case !skillDirCurrent(destDir):
				sayWarn(t.Label+": installed from another version "+wzMuted.Render(tildePath(destDir)), "Refresh it: datadog skill install")
			default:
				sayOK(t.Label + ": installed and current " + wzMuted.Render(tildePath(destDir)))
			}
		}
		return nil
	},
}

// skillInstalled reports whether the user has the skill installed in any
// target directory, so `datadog update` can refresh it automatically.
func skillInstalled() bool {
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	for _, t := range skillTargets {
		if _, err := os.Stat(filepath.Join(home, t.RelDir, "SKILL.md")); err == nil {
			return true
		}
	}
	return false
}

func init() {
	skillCmd.PersistentFlags().StringVar(&skillTarget, "target", "auto", "Agent target(s): auto, all, claude, codex, cursor, antigravity, agents (comma-separated)")
	skillInstallCmd.Flags().BoolVarP(&skillQuiet, "quiet", "q", false, "Print nothing on success (for scripts and installers)")
	skillCmd.AddCommand(skillInstallCmd, skillRemoveCmd, skillStatusCmd)
	rootCmd.AddCommand(skillCmd)
}
