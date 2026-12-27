package skills

import (
	"os"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestConfigPath(t *testing.T) {
	t.Setenv("HOME", "/home/me")
	for xdg, want := range map[string]string{
		"":         "/home/me/.config/awsctx/config.json",
		"relative": "/home/me/.config/awsctx/config.json",
		"/xdg":     "/xdg/awsctx/config.json",
	} {
		t.Setenv("XDG_CONFIG_HOME", xdg)
		if got, err := ConfigPath(); err != nil || got != want {
			t.Errorf("ConfigPath with XDG_CONFIG_HOME=%q = %q, %v, want %q", xdg, got, err, want)
		}
	}
	t.Setenv("HOME", "relative")
	t.Setenv("XDG_CONFIG_HOME", "")
	if _, err := ConfigPath(); err == nil {
		t.Error("ConfigPath accepted a relative home")
	}
}

func TestAutoUpdateRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new", "awsctx", "config.json")
	if err := SetAutoUpdate(path, []string{"codex"}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Errorf("disabling created the config directory: %v", err)
	}
	for _, step := range []struct {
		agents []string
		enable bool
		want   []string
	}{
		{[]string{"cursor", "claude-code"}, true, []string{"claude-code", "codex"}},
		{[]string{"codex"}, true, []string{"claude-code", "codex"}},
		{[]string{"windsurf"}, false, []string{"claude-code"}},
		{Locations(), false, nil},
	} {
		if err := SetAutoUpdate(path, step.agents, step.enable); err != nil {
			t.Fatal(err)
		}
		if got, err := AutoUpdate(path); err != nil || !slices.Equal(got, step.want) {
			t.Errorf("after %+v: %v, %v", step, got, err)
		}
	}
	for name, want := range map[string]os.FileMode{path: 0o600, filepath.Dir(path): 0o700} {
		if info, err := os.Stat(name); err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: %v, %v, want mode %o", name, info, err, want)
		}
	}
	// NFS on Linux only locks files opened for writing, so the directory cannot be the lock.
	if files, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "*")); len(files) != 2 || filepath.Base(files[1]) != "config.lock" {
		t.Errorf("config directory = %v, want config.json and config.lock", files)
	}
}

func TestConfigBelowFileIsMissing(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(file, "awsctx", "config.json")
	if got, err := AutoUpdate(path); err != nil || got != nil {
		t.Errorf("AutoUpdate = %v, %v, want none", got, err)
	}
	if err := SetAutoUpdate(path, []string{"codex"}, false); err != nil {
		t.Errorf("disable: %v", err)
	}
	if err := SetAutoUpdate(path, []string{"codex"}, true); err == nil {
		t.Error("enable succeeded without a config directory")
	}
}

func TestValidConfigs(t *testing.T) {
	for content, want := range map[string][]string{
		"{}": nil, `{"skills":{}}`: nil, `{"skills":{"auto_update":[]}}`: nil,
		" {\n\t\"skills\" : { \"auto_update\": [ \"cursor\", \"codex\", \"claude-code\" ] }\n}\n\n": {"claude-code", "codex"},
	} {
		path := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if got, err := AutoUpdate(path); err != nil || !slices.Equal(got, want) {
			t.Errorf("AutoUpdate(%q) = %v, %v, want %v", content, got, err, want)
		}
		if err := SetAutoUpdate(path, []string{"continue"}, true); err != nil {
			t.Errorf("SetAutoUpdate(%q): %v", content, err)
		}
	}
}

func TestInvalidConfigIsKept(t *testing.T) {
	for _, content := range []string{
		"", "{", `{} {}`, `{"skills":{"auto_update":["unknown"]}}`, `{"skills":{"auto_update":"codex"}}`, `{"other":1}`,
		"null", `{"skills":null}`, `{"skills":{"auto_update":null}}`, `{"skills":{"auto_update":[null]}}`,
		`{"skills":{"auto_update":["unknown"],"auto_update":["codex"]}}`,
		`{"skills":{"auto_update":["codex"]},"skills":{}}`, `{"Skills":{"auto_update":["codex"]}}`,
	} {
		path := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if got, err := AutoUpdate(path); err == nil {
			t.Errorf("AutoUpdate(%q) = %v, want an error", content, got)
		}
		for _, enable := range []bool{true, false} {
			if err := SetAutoUpdate(path, []string{"codex"}, enable); err == nil {
				t.Errorf("SetAutoUpdate(%q, %v) succeeded", content, enable)
			}
		}
		if got, err := os.ReadFile(path); err != nil || string(got) != content {
			t.Errorf("config = %q, %v, want %q", got, err, content)
		}
	}
}

func TestSetAutoUpdateKeepsSymlink(t *testing.T) {
	dir := t.TempDir()
	target, path := filepath.Join(dir, "dotfiles.json"), filepath.Join(dir, "config.json")
	if err := os.WriteFile(target, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	if err := SetAutoUpdate(path, []string{"codex"}, true); err != nil {
		t.Fatal(err)
	}
	if got, err := AutoUpdate(target); err != nil || !slices.Equal(got, []string{"codex"}) {
		t.Errorf("symlink target = %v, %v", got, err)
	}
}

// The target may come back, for example on an external drive, with its settings.
func TestDanglingSymlinkIsNotAMissingConfig(t *testing.T) {
	for _, link := range []string{"config.json", "awsctx", ".config"} {
		t.Run(link, func(t *testing.T) {
			home := t.TempDir()
			path := filepath.Join(home, ".config", "awsctx", "config.json")
			linkPath := path
			for filepath.Base(linkPath) != link {
				linkPath = filepath.Dir(linkPath)
			}
			if err := os.MkdirAll(filepath.Dir(linkPath), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("missing", linkPath); err != nil {
				t.Fatal(err)
			}
			if got, err := AutoUpdate(path); err == nil {
				t.Errorf("AutoUpdate = %v, want an error", got)
			}
			for _, enable := range []bool{true, false} {
				if err := SetAutoUpdate(path, []string{"codex"}, enable); err == nil {
					t.Errorf("SetAutoUpdate(%v) succeeded", enable)
				}
			}
			if got, err := os.Readlink(linkPath); err != nil || got != "missing" {
				t.Errorf("symlink = %q, %v, want it unchanged", got, err)
			}
		})
	}
}

func TestPipedConfigDoesNotBlock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := AutoUpdate(path)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Error("AutoUpdate accepted a pipe")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("AutoUpdate waits for a pipe")
	}
}

func TestConcurrentSetAutoUpdate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "awsctx", "config.json")
	for range 20 {
		var wg sync.WaitGroup
		for _, agent := range Locations() {
			wg.Go(func() {
				if err := SetAutoUpdate(path, []string{agent}, true); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		if got, err := AutoUpdate(path); err != nil || !slices.Equal(got, Locations()) {
			t.Fatalf("lost an update: %v, %v", got, err)
		}
		if err := SetAutoUpdate(path, Locations(), false); err != nil {
			t.Fatal(err)
		}
	}
}
