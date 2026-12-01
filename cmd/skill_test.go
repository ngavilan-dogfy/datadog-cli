package cmd

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The skill ships twice: embedded in the binary (skill install) and in
// .claude/skills/datadog for sessions inside this repo. Every file must match.
func TestSkillCopiesMatch(t *testing.T) {
	err := fs.WalkDir(skillFS, "skill_data", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel("skill_data", path)
		if err != nil {
			return err
		}
		want, err := skillFS.ReadFile(path)
		if err != nil {
			return err
		}
		repoPath := filepath.Join("..", ".claude", "skills", "datadog", rel)
		got, err := os.ReadFile(repoPath)
		if err != nil {
			t.Fatalf("missing repo copy %s: %v", repoPath, err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("%s differs from cmd/%s: sync .claude/skills/datadog from cmd/skill_data", repoPath, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(skillMD), "---\nname: datadog\ndescription:") {
		t.Fatal("the skill needs its frontmatter (name, description)")
	}
}

func TestInstallSkillToDirAndStatus(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "datadog")
	if skillDirCurrent(dir) {
		t.Fatal("empty dir should not be current")
	}
	if err := installSkillToDir(dir); err != nil {
		t.Fatal(err)
	}
	if !skillDirCurrent(dir) {
		t.Fatal("freshly installed skill dir must be current")
	}
	for _, rel := range []string{"SKILL.md", "references/incidents.md", "references/observability.md", "references/queries.md"} {
		if _, err := os.Stat(filepath.Join(dir, rel)); err != nil {
			t.Errorf("expected installed file %s: %v", rel, err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "references", "queries.md"), []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}
	if skillDirCurrent(dir) {
		t.Fatal("modified reference file must make skillDirCurrent false")
	}
}

func TestResolveSkillTargets(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	_ = os.MkdirAll(filepath.Join(home, ".claude"), 0o755)
	_ = os.MkdirAll(filepath.Join(home, ".gemini"), 0o755)

	got, _, err := resolveSkillTargets("auto", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != "claude" || got[1].ID != "antigravity" {
		t.Fatalf("auto targets = %+v, want [claude antigravity]", got)
	}

	all, _, err := resolveSkillTargets("all", true)
	if err != nil || len(all) != len(skillTargets) {
		t.Fatalf("all targets = %d, err = %v", len(all), err)
	}

	if _, _, err := resolveSkillTargets("unknown-agent", true); err == nil {
		t.Fatal("expected error for unknown target")
	}
}
