package wallclient

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/arran4/wall/skills"
)

func TestResolveSkillTargets(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	project := filepath.Join(root, "project")
	for _, tc := range []struct{ scope, agent, base, path string }{
		{"", "", project, ".agents/skills/wall"},
		{"project", "gemini", project, ".gemini/skills/wall"},
		{"project", "antigravity", project, ".gemini/skills/wall"},
		{"project", "codex", project, ".codex/skills/wall"},
		{"project", "claude", project, ".claude/skills/wall"},
		{"user", "common", home, ".agents/skills/wall"},
		{"user", "gemini", home, ".gemini/skills/wall"},
		{"user", "antigravity", home, ".gemini/antigravity-cli/skills/wall"},
		{"user", "codex", home, ".codex/skills/wall"},
		{"user", "claude", home, ".claude/skills/wall"},
	} {
		got, err := ResolveSkillInstallTarget(tc.scope, tc.agent, func() (string, error) { return project, nil }, func() (string, error) { return home, nil })
		if err != nil || got != filepath.Join(tc.base, tc.path) {
			t.Fatalf("scope=%q agent=%q: %q %v", tc.scope, tc.agent, got, err)
		}
	}
	for _, tc := range []struct{ scope, agent string }{{"global", "codex"}, {"project", "../../escape"}} {
		if _, err := ResolveSkillInstallTarget(tc.scope, tc.agent, nil, nil); err == nil {
			t.Fatal("unrecognised target accepted")
		}
	}
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Fatal("resolving target had side effects")
	}
	if _, err := os.Stat(project); !os.IsNotExist(err) {
		t.Fatal("resolving target had side effects")
	}
}

func TestSkillCreateOnlyAndNoSymlinks(t *testing.T) {
	root := t.TempDir()
	dest := filepath.Join(root, "export", "wall")
	if err := writeSkill(dest); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dest, "SKILL.md")
	data, err := os.ReadFile(p)
	if err != nil || !bytes.Equal(data, skills.WallSkillMD) || !bytes.Contains(data, []byte("name: wall")) {
		t.Fatal("embedded file mismatch", err)
	}
	if err = os.WriteFile(p, []byte("user-edited"), 0644); err != nil {
		t.Fatal(err)
	}
	if err = writeSkill(dest); err == nil {
		t.Fatal("installer overwrote existing skill")
	}
	if data, err = os.ReadFile(p); err != nil || string(data) != "user-edited" {
		t.Fatal("existing user skill changed", err)
	}
	outside := filepath.Join(root, "outside")
	if err = os.Mkdir(outside, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err = os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	if err = writeSkill(filepath.Join(link, "wall")); err == nil {
		t.Fatal("installer followed symlink")
	}
	if _, err = os.Stat(filepath.Join(outside, "wall")); !os.IsNotExist(err) {
		t.Fatal("symlink target modified")
	}
	target := filepath.Join(root, "existing-target")
	if err = os.Symlink(outside, target); err != nil {
		t.Fatal(err)
	}
	if err = writeSkill(target); err == nil {
		t.Fatal("installer overwrote symlink destination")
	}
	entries, err := os.ReadDir(outside)
	if err != nil || len(entries) != 0 {
		t.Fatal("existing external folder changed", err)
	}
}
