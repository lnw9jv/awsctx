package cmd

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/lnw9jv/awsctx/internal/skills"
	"github.com/spf13/cobra"
)

// doctorHome sets up a healthy environment and returns its home directory.
func doctorHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	old := bundledSkill
	bundledSkill = "bundled"
	t.Cleanup(func() { bundledSkill = old })
	for name, value := range map[string]string{
		"HOME": home, "XDG_CONFIG_HOME": "", "SHELL": "/bin/zsh", "AWSCTX_SHELL": "1",
		"AWS_PROFILE": "dev", "AWSCTX_PREVIOUS": "prod",
		"AWSCTX_STATE_DIR":            filepath.Join(home, "state"),
		"AWS_CONFIG_FILE":             filepath.Join(home, "config"),
		"AWS_SHARED_CREDENTIALS_FILE": filepath.Join(home, "credentials"),
	} {
		t.Setenv(name, value)
	}
	if err := os.Mkdir(filepath.Join(home, "state"), 0o700); err != nil {
		t.Fatal(err)
	}
	put(t, home, "config", "[profile dev]\n[profile prod]\n")
	put(t, home, "credentials", "[dev]\naws_secret_access_key = topsecret\n")
	return home
}

func put(t *testing.T, home, name, content string) {
	t.Helper()
	path := filepath.Join(home, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// tree lists every file with its size and modification time.
func tree(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		b.WriteString(fs.FormatFileInfo(info) + info.ModTime().String() + path + "\n")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func runDoctorTest(t *testing.T, home string) (string, error) {
	t.Helper()
	before := tree(t, home)
	var out strings.Builder
	c := &cobra.Command{}
	c.SetOut(&out)
	err := runDoctor(c, nil)
	if after := tree(t, home); after != before {
		t.Errorf("doctor changed files:\n%s\nwant:\n%s", after, before)
	}
	if strings.Contains(out.String(), "topsecret") || (err != nil && strings.Contains(err.Error(), "topsecret")) {
		t.Errorf("doctor printed a secret: %s, %v", out.String(), err)
	}
	return out.String(), err
}

func TestDoctorHealthy(t *testing.T) {
	home := doctorHome(t)
	put(t, home, skills.Path("codex"), "bundled")
	put(t, home, ".config/awsctx/config.json", `{"skills":{"auto_update":["codex"]}}`)
	got, err := runDoctorTest(t, home)
	const want = `awsctx doctor

Shell integration
  [OK] Shell wrapper detected

AWS configuration
  [OK] Config file readable
  [OK] Credentials file readable
  [OK] 2 profiles found
  [OK] Current profile dev exists

Environment
  [OK] No conflicting environment variables

State
  [OK] State directory accessible
  [OK] Previous profile prod exists

Agent skills
  [OK] Auto-update configuration valid
  [OK] codex skill is up to date (auto-update enabled)

10 passed, 0 warnings, 0 errors
`
	if err != nil || got != want {
		t.Errorf("doctor = %v\n%s\nwant:\n%s", err, got, want)
	}
}

func TestDoctorFindings(t *testing.T) {
	const wrong = `[default]` + "\naws_secret_access_key topsecret=1\naws_secret_access_key topsecret=2\n"
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, home string)
		fails bool
		want  []string
	}{
		{"no wrapper", func(t *testing.T, _ string) { t.Setenv("AWSCTX_SHELL", "") }, false,
			[]string{"[WARN] Shell wrapper not detected", `Run: eval "$(awsctx shell-init zsh)"`}},
		{"no wrapper in fish", func(t *testing.T, _ string) { t.Setenv("AWSCTX_SHELL", ""); t.Setenv("SHELL", "/opt/bin/fish") }, false,
			[]string{"Run: awsctx shell-init fish | source"}},
		{"unknown shell", func(t *testing.T, _ string) { t.Setenv("AWSCTX_SHELL", ""); t.Setenv("SHELL", "") }, false,
			[]string{"[WARN] Shell wrapper not detected", "[INFO] Cannot determine your shell"}},
		{"config only", func(t *testing.T, home string) { os.Remove(filepath.Join(home, "credentials")) }, false,
			[]string{"[INFO] Credentials file not found", "[OK] 2 profiles found"}},
		{"credentials only", func(t *testing.T, home string) { os.Remove(filepath.Join(home, "config")) }, false,
			[]string{"[INFO] Config file not found", "[OK] 1 profile found", "[WARN] Previous profile prod no longer exists"}},
		{"no AWS files", func(t *testing.T, home string) {
			os.Remove(filepath.Join(home, "config"))
			os.Remove(filepath.Join(home, "credentials"))
		}, true, []string{"[FAIL] No AWS config or credentials file", "1 error\n"}},
		{"malformed credentials", func(t *testing.T, home string) { put(t, home, "credentials", wrong) }, true,
			[]string{"[FAIL] AWS files cannot be parsed", "1 error\n"}},
		{"duplicate section", func(t *testing.T, home string) { put(t, home, "config", "[profile dev]\n[profile dev]\n") }, true,
			[]string{"[FAIL] AWS files cannot be parsed"}},
		{"config is a directory", func(t *testing.T, home string) { t.Setenv("AWS_CONFIG_FILE", home) }, true,
			[]string{"[FAIL] Config file cannot be read", "1 error\n"}},
		{"unreadable pipe", func(t *testing.T, home string) {
			if os.Geteuid() == 0 {
				t.Skip("root ignores file permissions")
			}
			pipe := filepath.Join(home, "pipe")
			if err := syscall.Mkfifo(pipe, 0); err != nil {
				t.Fatal(err)
			}
			t.Setenv("AWS_CONFIG_FILE", pipe)
		}, true, []string{"[FAIL] Config file cannot be read: permission denied", "1 error\n"}},
		{"unknown config path", func(t *testing.T, home string) {
			t.Setenv("AWSCTX_EMPTY", "")
			t.Setenv("AWS_CONFIG_FILE", "$AWSCTX_EMPTY")
		}, true,
			[]string{"[FAIL] Config file location is unknown", "1 error\n"}},
		{"no profiles", func(t *testing.T, home string) {
			put(t, home, "config", "")
			put(t, home, "credentials", "")
			t.Setenv("AWS_PROFILE", "")
			t.Setenv("AWSCTX_PREVIOUS", "")
		}, false, []string{"[WARN] No profiles found", "[INFO] No profile selected", "[INFO] No previous profile"}},
		{"missing profile", func(t *testing.T, _ string) { t.Setenv("AWS_PROFILE", "gone\x1b[2J") }, true,
			[]string{"[FAIL] Current profile gone [2J does not exist", "Run: awsctx ls"}},
		{"environment", func(t *testing.T, _ string) {
			t.Setenv("AWS_ACCESS_KEY_ID", "topsecret")
			t.Setenv("AWS_DEFAULT_PROFILE", "prod")
			t.Setenv("AWS_REGION", "us-east-1")
			t.Setenv("AWS_DEFAULT_REGION", "us-west-2")
		}, false, []string{"[WARN] AWS_ACCESS_KEY_ID is set", "[WARN] AWS_DEFAULT_PROFILE=prod", "[WARN] AWS_REGION=us-east-1", "3 warnings"}},
		{"no state yet", func(t *testing.T, home string) {
			os.Unsetenv("AWSCTX_PREVIOUS") // restored by doctorHome's t.Setenv
			os.Remove(filepath.Join(home, "state"))
		}, false, []string{"[INFO] State directory not created yet", "[INFO] No previous profile"}},
		{"saved previous profile", func(t *testing.T, home string) {
			os.Unsetenv("AWSCTX_PREVIOUS")
			put(t, home, "state/previous", "gone")
		}, false, []string{"[WARN] Previous profile gone no longer exists"}},
		{"state is a file", func(t *testing.T, home string) {
			os.Unsetenv("AWSCTX_PREVIOUS")
			t.Setenv("AWSCTX_STATE_DIR", filepath.Join(home, "config"))
		}, false, []string{"[WARN] State directory not accessible", "is not a directory", "1 warning,"}},
		{"read-only state", func(t *testing.T, home string) {
			if os.Geteuid() == 0 {
				t.Skip("root ignores directory permissions")
			}
			if err := os.Chmod(filepath.Join(home, "state"), 0o500); err != nil {
				t.Fatal(err)
			}
		}, false, []string{"[WARN] State directory not accessible", "permission denied", "1 warning,"}},
		{"no home", func(t *testing.T, _ string) {
			os.Unsetenv("AWSCTX_PREVIOUS")
			t.Setenv("AWSCTX_STATE_DIR", "")
			t.Setenv("HOME", "")
		}, false, []string{"[WARN] resolve previous profile directory", "[WARN] resolve home directory", "2 warnings"}},
		{"no skills", func(*testing.T, string) {}, false, []string{"[INFO] No agent skill installed"}},
		{"modified skill", func(t *testing.T, home string) { put(t, home, skills.Path("codex"), "custom") }, false,
			[]string{"[WARN] codex skill has local modifications", "awsctx skills update --agent codex --force"}},
		{"symlinked skill", func(t *testing.T, home string) {
			put(t, home, skills.Path("codex"), "")
			os.Remove(filepath.Join(home, skills.Path("codex")))
			os.Symlink(filepath.Join(home, "config"), filepath.Join(home, skills.Path("codex")))
		}, false, []string{"[WARN] codex skill cannot be read"}},
		{"removed skill with auto-update", func(t *testing.T, home string) {
			put(t, home, ".config/awsctx/config.json", `{"skills":{"auto_update":["claude-code"]}}`)
		}, false, []string{"[WARN] claude-code skill is not installed but auto-update is enabled"}},
		{"broken settings", func(t *testing.T, home string) { put(t, home, ".config/awsctx/config.json", "{") }, false,
			[]string{"[WARN] invalid awsctx config"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := doctorHome(t)
			tc.setup(t, home)
			got, err := runDoctorTest(t, home)
			if (err != nil) != tc.fails {
				t.Errorf("doctor error = %v, want failure %v", err, tc.fails)
			}
			for _, want := range tc.want {
				if !strings.Contains(got, want) {
					t.Errorf("missing %q in:\n%s", want, got)
				}
			}
		})
	}
}

func TestDoctorReadsPipedConfigOnce(t *testing.T) {
	for name, tc := range map[string]struct {
		credentials string
		want        string
	}{
		"valid credentials":     {"[dev]\n", "[OK] 2 profiles found"},
		"malformed credentials": {"[dev]\n[dev]\n", "[FAIL] AWS files cannot be parsed"},
	} {
		t.Run(name, func(t *testing.T) {
			home := doctorHome(t)
			put(t, home, "credentials", tc.credentials)
			pipe := filepath.Join(home, "pipe")
			if err := syscall.Mkfifo(pipe, 0o600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("AWS_CONFIG_FILE", pipe)
			go func() { _ = os.WriteFile(pipe, []byte("[profile dev]\n[profile prod]\n"), 0o600) }()
			var out strings.Builder
			c := &cobra.Command{}
			c.SetOut(&out)
			done := make(chan error, 1)
			go func() { done <- runDoctor(c, nil) }()
			select {
			case <-done:
				for _, want := range []string{"[OK] Config file readable", "[OK] Credentials file readable", tc.want} {
					if !strings.Contains(out.String(), want) {
						t.Errorf("missing %q in:\n%s", want, out.String())
					}
				}
			case <-time.After(5 * time.Second):
				t.Fatal("doctor waits for a second read of a piped config")
			}
		})
	}
}
