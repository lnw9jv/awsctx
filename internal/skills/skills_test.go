package skills

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const bundled = "new skill"

// writeSkill installs content for agent under a temporary home directory.
func writeSkill(t *testing.T, home, agent, content string) string {
	t.Helper()
	path := filepath.Join(home, Path(agent))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// releaseSkill makes content count as a published version during the test.
func releaseSkill(t *testing.T, content string) {
	t.Helper()
	old := published
	sum := sha256.Sum256([]byte(content))
	published = append(slices.Clone(old), hex.EncodeToString(sum[:]))
	t.Cleanup(func() { published = old })
}

func assertOnlySkill(t *testing.T, path, content string) {
	t.Helper()
	if got, err := os.ReadFile(path); err != nil || string(got) != content {
		t.Errorf("skill = %q, %v, want %q", got, err, content)
	}
	files, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(files) != 1 {
		t.Errorf("skill directory = %v, %v, want only SKILL.md", files, err)
	}
}

func TestPublishedEndsWithBundledSkill(t *testing.T) {
	data, err := os.ReadFile("../../skills/awsctx/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:]); published[len(published)-1] != got {
		t.Errorf("SKILL.md changed: append %q to published and keep the checksums of merged versions, or users of those versions cannot update", got)
	}
}

func TestLocationCoversEveryAgent(t *testing.T) {
	if len(Agents()) != 12 {
		t.Errorf("agents = %v, want 12", Agents())
	}
	for _, agent := range Agents() {
		location := Location(agent)
		if !slices.Contains(Locations(), location) || Path(location) != Path(agent) {
			t.Errorf("Location(%s) = %q", agent, location)
		}
	}
	if got, want := Locations(), []string{"antigravity", "claude-code", "codex", "continue"}; !slices.Equal(got, want) {
		t.Errorf("Locations() = %v, want %v", got, want)
	}
	if Location("unknown") != "" {
		t.Error("unknown agent has a location")
	}
}

func TestInspect(t *testing.T) {
	releaseSkill(t, "old skill")
	for content, want := range map[string]Status{
		bundled: UpToDate, "old skill": Outdated, "custom": Modified, "": Modified,
	} {
		home := t.TempDir()
		writeSkill(t, home, "codex", content)
		if got, err := Inspect(home, "cursor", bundled); err != nil || got != want {
			t.Errorf("Inspect(%q) = %q, %v, want %q", content, got, err, want)
		}
	}
}

func TestInspectMissingSkillCreatesNothing(t *testing.T) {
	home := t.TempDir()
	if got, err := Inspect(home, "codex", bundled); err != nil || got != NotInstalled {
		t.Errorf("Inspect = %q, %v", got, err)
	}
	if files, err := os.ReadDir(home); err != nil || len(files) != 0 {
		t.Errorf("home = %v, %v, want empty", files, err)
	}
	if got, err := Inspect(filepath.Join(home, "missing"), "codex", bundled); err == nil || got != Unreadable {
		t.Errorf("missing home = %q, %v, want an error", got, err)
	}
}

func TestUnsafeDestinationIsRefused(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, setup := range map[string]func(path string) error{
		"symlink": func(path string) error { return os.Symlink(outside, path) },
		"symlink inside home": func(path string) error {
			target := filepath.Join(filepath.Dir(path), "target")
			return errors.Join(os.WriteFile(target, []byte("custom"), 0o600), os.Symlink("target", path))
		},
		"directory": func(path string) error { return os.Mkdir(path, 0o755) },
		"escape": func(path string) error {
			dir := filepath.Dir(path)
			return errors.Join(os.Remove(dir), os.Symlink(filepath.Dir(outside), dir))
		},
		"unreadable": func(path string) error { return os.WriteFile(path, nil, 0) },
	} {
		t.Run(name, func(t *testing.T) {
			if name == "unreadable" && os.Geteuid() == 0 {
				t.Skip("root ignores file permissions")
			}
			home := t.TempDir()
			path := filepath.Join(home, Path("codex"))
			if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), setup(path)); err != nil {
				t.Fatal(err)
			}
			if got, err := Inspect(home, "codex", bundled); err == nil || got != Unreadable {
				t.Errorf("Inspect = %q, %v, want an error", got, err)
			}
			if _, err := Update(home, "codex", bundled, true); err == nil {
				t.Error("Update succeeded")
			}
			if got, err := os.ReadFile(outside); err != nil || string(got) != "outside" {
				t.Errorf("outside file = %q, %v", got, err)
			}
		})
	}
}

func TestUpdate(t *testing.T) {
	releaseSkill(t, "old skill")
	for _, tc := range []struct {
		content string
		force   bool
		want    string
		status  Status
		err     error
	}{
		{"old skill", false, bundled, Outdated, nil},
		{bundled, false, bundled, UpToDate, nil},
		{bundled, true, bundled, UpToDate, nil},
		{"custom", false, "custom", Modified, ErrModified},
		{"custom", true, bundled, Modified, nil},
	} {
		home := t.TempDir()
		path := writeSkill(t, home, "codex", tc.content)
		before, _ := os.Stat(path)
		status, err := Update(home, "codex", bundled, tc.force)
		if status != tc.status || !errors.Is(err, tc.err) {
			t.Errorf("Update(%q, %v) = %q, %v, want %q, %v", tc.content, tc.force, status, err, tc.status, tc.err)
		}
		assertOnlySkill(t, path, tc.want)
		if after, err := os.Stat(path); err != nil || os.SameFile(before, after) != (tc.content == tc.want) {
			t.Errorf("Update(%q, %v) replaced an unchanged file or kept a stale one: %v", tc.content, tc.force, err)
		}
	}
}

func TestUpdateDoesNotInstallMissingSkill(t *testing.T) {
	home := t.TempDir()
	for _, force := range []bool{false, true} {
		if _, err := Update(home, "codex", bundled, force); !errors.Is(err, ErrNotInstalled) {
			t.Errorf("Update(force=%v) error = %v", force, err)
		}
	}
	if files, err := os.ReadDir(home); err != nil || len(files) != 0 {
		t.Errorf("home = %v, %v, want empty", files, err)
	}
}

func TestReplaceKeepsConcurrentEdit(t *testing.T) {
	home := t.TempDir()
	path := writeSkill(t, home, "codex", "edited meanwhile")
	root, err := os.OpenRoot(home)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := replace(root, Path("codex"), "inspected before", bundled); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Errorf("replace error = %v, want a changed file error", err)
	}
	assertOnlySkill(t, path, "edited meanwhile")
}

func TestReplaceAcceptsConcurrentUpdate(t *testing.T) {
	home := t.TempDir()
	path := writeSkill(t, home, "codex", bundled)
	root, err := os.OpenRoot(home)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := replace(root, Path("codex"), "old skill", bundled); err != nil {
		t.Errorf("replace after another process updated the skill: %v", err)
	}
	assertOnlySkill(t, path, bundled)
}

func TestFailedUpdateKeepsSkill(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	releaseSkill(t, "old skill")
	home := t.TempDir()
	path := writeSkill(t, home, "codex", "old skill")
	if err := os.Chmod(filepath.Dir(path), 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Dir(path), 0o700) })
	if _, err := Update(home, "codex", bundled, false); err == nil {
		t.Error("Update succeeded in a read-only directory")
	}
	assertOnlySkill(t, path, "old skill")
}
