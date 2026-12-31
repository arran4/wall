package wallclient

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/arran4/wall/skills"
)

// ResolveSkillInstallTarget follows the same explicit scope and agent targets
// as the Records CLI. It performs no writes and never guesses the active agent.
func ResolveSkillInstallTarget(scope, agent string, getwd, homeDir func() (string, error)) (string, error) {
	scope, agent = strings.ToLower(strings.TrimSpace(scope)), strings.ToLower(strings.TrimSpace(agent))
	if scope == "" {
		scope = "project"
	}
	if agent == "" {
		agent = "common"
	}
	var root string
	var err error
	switch scope {
	case "project":
		if getwd == nil {
			getwd = os.Getwd
		}
		root, err = getwd()
	case "user":
		if homeDir == nil {
			homeDir = os.UserHomeDir
		}
		root, err = homeDir()
	default:
		return "", errors.New("skill scope must be project or user")
	}
	if err != nil {
		return "", err
	}
	if root == "" {
		return "", errors.New("skill root is empty")
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return "", err
	}
	var relative string
	switch agent {
	case "common":
		relative = filepath.Join(".agents", "skills")
	case "gemini":
		relative = filepath.Join(".gemini", "skills")
	case "antigravity":
		relative = filepath.Join(".gemini", "skills")
		if scope == "user" {
			relative = filepath.Join(".gemini", "antigravity-cli", "skills")
		}
	case "codex":
		relative = filepath.Join(".codex", "skills")
	case "claude":
		relative = filepath.Join(".claude", "skills")
	default:
		return "", errors.New("skill agent must be common, gemini, antigravity, codex or claude")
	}
	return filepath.Join(root, relative, "wall"), nil
}

// Create parent directories without following a symlink or replacing a file.
// Avoid silently installing into an unrelated directory via a linked target.
func ensureSkillParent(path string) error {
	path = filepath.Clean(path)
	fi, err := os.Lstat(path)
	if err == nil {
		if !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
			return errors.New("skill path contains a non-directory or symlink")
		}
		p := filepath.Dir(path)
		if p == path {
			return nil
		}
		return ensureSkillParent(p)
	}
	if !os.IsNotExist(err) {
		return err
	}
	parent := filepath.Dir(path)
	if parent == path {
		return err
	}
	if err = ensureSkillParent(parent); err != nil {
		return err
	}
	if err = os.Mkdir(path, 0750); err != nil && !os.IsExist(err) {
		return err
	}
	fi, err = os.Lstat(path)
	if err != nil {
		return err
	}
	if !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
		return errors.New("skill path changed or is a symlink")
	}
	return nil
}

// writeSkill creates a new destination directory atomically and exclusively
// writes its canonical file. Existing directories/files (even identical ones)
// are never overwritten by export or install.
func writeSkill(dest string) (err error) {
	if err = ensureSkillParent(filepath.Dir(dest)); err != nil {
		return err
	}
	if err = os.Mkdir(dest, 0750); err != nil {
		if os.IsExist(err) {
			return errors.New("skill destination exists; create-only installer refuses to overwrite it")
		}
		return err
	}
	f, err := os.OpenFile(filepath.Join(dest, "SKILL.md"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		_ = os.Remove(dest)
		return err
	}
	_, err = f.Write(skills.WallSkillMD)
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(filepath.Join(dest, "SKILL.md"))
		_ = os.Remove(dest)
	}
	return err
}

// SkillExport is a subcommand `wall skill export` -- Print the bundled Wall skill or export it create-only.
// Flags:
//
//	output: --output Parent directory; omit to print canonical SKILL.md to stdout
func SkillExport(output string) error {
	if strings.TrimSpace(output) == "" {
		_, err := os.Stdout.Write(skills.WallSkillMD)
		return err
	}
	root, err := filepath.Abs(output)
	if err != nil {
		return err
	}
	dest := filepath.Join(root, "wall")
	if err = writeSkill(dest); err != nil {
		return err
	}
	fmt.Println(dest)
	return nil
}

// SkillInstall is a subcommand `wall skill install` -- Offline create-only installation of the bundled Wall skill.
// Flags:
//
//	scope: --scope Project or user (default project)
//	agent: --agent Common, gemini, antigravity, codex or claude (default common)
func SkillInstall(scope, agent string) error {
	dest, err := ResolveSkillInstallTarget(scope, agent, nil, nil)
	if err != nil {
		return err
	}
	if err = writeSkill(dest); err != nil {
		return err
	}
	fmt.Println(dest)
	return nil
}
