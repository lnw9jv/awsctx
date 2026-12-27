// Package skills installs, inspects and updates the agent skill bundled with awsctx.
package skills

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
)

// dirs maps each agent to its configuration directory under the home directory.
var dirs = map[string]string{
	"antigravity":    ".gemini/config",
	"claude-code":    ".claude",
	"cline":          ".agents",
	"codex":          ".agents",
	"continue":       ".continue",
	"cursor":         ".agents",
	"gemini-cli":     ".agents",
	"github-copilot": ".agents",
	"kiro-cli":       ".agents",
	"opencode":       ".agents",
	"roo":            ".agents",
	"windsurf":       ".agents",
}

// published holds the SHA-256 of every published SKILL.md, oldest first, ending with the
// bundled one. An installed skill that matches an older entry has no user edits.
var published = []string{
	"21df14ad29d8fd2ce7ff2406c22d674befabea3dd3a9a52d0671b69bfee7b5d6", // v0.1.0
	"501a94d5c9a8559ef88a6557adacb41705e95b1a13d98815f3c6623e25a1d4e5",
}

// Status describes an installed skill compared to the bundled one.
type Status string

const (
	NotInstalled Status = "Not installed"
	UpToDate     Status = "Up to date"
	Outdated     Status = "Outdated"
	Modified     Status = "Modified" // edited by the user, or published after this binary
	Unreadable   Status = "Error"
)

var (
	ErrNotInstalled = errors.New("awsctx skill is not installed")
	ErrModified     = errors.New("awsctx skill has local modifications or an unknown version")
)

// Agents returns the supported agent IDs.
func Agents() []string { return slices.Sorted(maps.Keys(dirs)) }

// Locations returns one agent ID for each distinct skill path.
func Locations() []string {
	return slices.DeleteFunc(Agents(), func(agent string) bool { return Location(agent) != agent })
}

// Location returns the agent ID that stands for every agent sharing this agent's
// skill path, or "" for an unsupported agent.
func Location(agent string) string {
	dir, ok := dirs[agent]
	switch {
	case !ok:
		return ""
	case dir == ".agents":
		return "codex"
	default:
		return agent
	}
}

// Path returns an agent's skill path relative to the home directory.
func Path(agent string) string {
	return filepath.Join(dirs[agent], "skills", "awsctx", "SKILL.md")
}

// Home returns the absolute home directory.
func Home() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	if !filepath.IsAbs(home) {
		return "", errors.New("home directory must be absolute")
	}
	return home, nil
}

// Inspect compares an agent's installed skill to the bundled one without writing anything.
func Inspect(home, agent, bundled string) (Status, error) {
	root, err := os.OpenRoot(home)
	if err != nil {
		return Unreadable, err
	}
	defer root.Close()
	status, _, err := inspect(root, Path(agent), bundled)
	return status, err
}

func inspect(root *os.Root, path, bundled string) (Status, string, error) {
	info, err := root.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return NotInstalled, "", nil
	}
	if err != nil {
		return Unreadable, "", err
	}
	if !info.Mode().IsRegular() {
		return Unreadable, "", fmt.Errorf("%s is not a regular file", path)
	}
	data, err := root.ReadFile(path)
	if err != nil {
		return Unreadable, "", err
	}
	content := string(data)
	sum := sha256.Sum256(data)
	switch {
	case content == bundled:
		return UpToDate, content, nil
	case slices.Contains(published, hex.EncodeToString(sum[:])):
		return Outdated, content, nil
	default:
		return Modified, content, nil
	}
}

// Install writes the bundled skill unless a different one already exists.
func Install(home, agent, bundled string) error {
	path := Path(agent)
	root, err := os.OpenRoot(home)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := root.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, os.ErrExist) {
		status, _, err := inspect(root, path, bundled)
		if err != nil {
			return err
		}
		if status == UpToDate {
			return nil
		}
		return fmt.Errorf("%s already exists with different content, run 'awsctx skills update --agent %s' instead", path, agent)
	}
	if err != nil {
		return err
	}
	_, writeErr := f.WriteString(bundled)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		_ = root.Remove(path)
		return err
	}
	return nil
}

// Update replaces an outdated skill, or a modified one with force, and returns the
// status it found. It never installs a missing skill.
func Update(home, agent, bundled string, force bool) (Status, error) {
	root, err := os.OpenRoot(home)
	if err != nil {
		return Unreadable, err
	}
	defer root.Close()
	path := Path(agent)
	status, content, err := inspect(root, path, bundled)
	switch {
	case err != nil:
		return status, err
	case status == NotInstalled:
		return status, ErrNotInstalled
	case status == UpToDate:
		return status, nil
	case status == Modified && !force:
		return status, ErrModified
	}
	return status, replace(root, path, content, bundled)
}

// replace swaps in the new content atomically if path still holds the inspected content.
func replace(root *os.Root, path, inspected, content string) error {
	tmp := filepath.Join(filepath.Dir(path), ".SKILL.md-"+rand.Text())
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	_, writeErr := f.WriteString(content)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return err
	}
	_, current, err := inspect(root, path, content)
	if err != nil {
		return err
	}
	if current == content {
		return nil // another awsctx process updated it first
	}
	if current != inspected {
		return fmt.Errorf("%s changed during the update, try again", path)
	}
	return root.Rename(tmp, path)
}
