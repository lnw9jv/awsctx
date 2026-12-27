//go:build integration

package main_test

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

var integrationBinary string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "awsctx-integration-*")
	if err != nil {
		fmt.Fprintf(os.Stderr, "create integration temp directory: %v\n", err)
		os.Exit(1)
	}

	integrationBinary = filepath.Join(dir, "awsctx")
	cmd := exec.Command("go", "build", "-buildvcs=false", "-o", integrationBinary, ".")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "build integration binary: %v\n", err)
		_ = os.RemoveAll(dir)
		os.Exit(1)
	}

	// Keep the developer's AWS settings and saved state out of the tests.
	for _, name := range []string{"AWS_PROFILE", "AWS_DEFAULT_PROFILE", "AWS_REGION", "AWS_DEFAULT_REGION", "AWS_ACCESS_KEY_ID", "AWSCTX_SHELL", "AWSCTX_PREVIOUS"} {
		os.Unsetenv(name)
	}
	os.Setenv("AWSCTX_STATE_DIR", filepath.Join(dir, "state"))
	os.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "xdg"))
	os.Setenv("AWS_CONFIG_FILE", filepath.Join(dir, "config"))
	os.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(dir, "credentials"))

	code := m.Run()
	if err := os.RemoveAll(dir); err != nil && code == 0 {
		fmt.Fprintf(os.Stderr, "remove integration temp directory: %v\n", err)
		code = 1
	}
	os.Exit(code)
}

func buildBinary(t *testing.T) string {
	t.Helper()
	if integrationBinary == "" {
		t.Fatal("integration binary was not built")
	}
	return integrationBinary
}

func TestInteractivePicker(t *testing.T) {
	const ptyUnavailableExitCode = 77 // reported by tests/picker.py

	missingTool := t.Skip
	if os.Getenv("AWSCTX_REQUIRE_TOOLS") == "1" {
		missingTool = t.Fatal
	}

	python, err := exec.LookPath("python3")
	if err != nil {
		missingTool("python3 is required for the picker test:", err)
		return
	}
	cmd := exec.CommandContext(t.Context(), python, "tests/picker.py", buildBinary(t))
	if out, err := cmd.CombinedOutput(); err != nil {
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok && exitErr.ExitCode() == ptyUnavailableExitCode {
			missingTool(strings.TrimSpace(string(out)))
			return
		}
		t.Fatalf("interactive picker: %v\n%s", err, out)
	}
}

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestSwitchByName(t *testing.T) {
	bin := buildBinary(t)
	cfg := writeConfig(t, "[default]\n[profile dev]\n[profile prod]\n")
	stateDir := t.TempDir()

	cmd := exec.CommandContext(t.Context(), bin, "dev")
	cmd.Env = append(os.Environ(),
		"AWS_CONFIG_FILE="+cfg,
		"AWSCTX_STATE_DIR="+stateDir,
	)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("switch failed: %v", err)
	}
	if got := strings.TrimSpace(string(out)); got != "export AWS_PROFILE=dev" {
		t.Errorf("expected 'export AWS_PROFILE=dev', got %q", got)
	}
	if got, want := stderr.String(), "Switched to profile dev\n"; got != want {
		t.Errorf("stderr = %q, want %q", got, want)
	}
}

func TestSwitchToProfileNamedLikeSubcommand(t *testing.T) {
	cfg := writeConfig(t, "[profile ls]\n")
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"profile only", []string{"-p", "ls"}, "export AWS_PROFILE=ls\n"},
		{"region first", []string{"-r", "us-east-1", "-p", "ls"}, "export AWS_PROFILE=ls\nexport AWS_DEFAULT_REGION=us-east-1\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), buildBinary(t), tt.args...)
			cmd.Env = append(os.Environ(), "AWS_CONFIG_FILE="+cfg, "AWSCTX_STATE_DIR="+t.TempDir())
			var stderr strings.Builder
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("switch to ls: %v\nstderr: %s", err, stderr.String())
			}
			if got := string(out); got != tt.want {
				t.Errorf("stdout = %q, want %q", got, tt.want)
			}
		})
	}
}

func closedReadPipe(t *testing.T) *os.File {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { writer.Close() })
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	return writer
}

func TestListWithBrokenStdout(t *testing.T) {
	cfg := writeConfig(t, "[profile dev]\n[profile prod]\n")
	cmd := exec.CommandContext(t.Context(), buildBinary(t), "ls")
	cmd.Env = append(os.Environ(), "AWS_CONFIG_FILE="+cfg, "AWSCTX_STATE_DIR="+t.TempDir())
	cmd.Stdout = closedReadPipe(t)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	err := cmd.Run()
	exitErr, ok := errors.AsType[*exec.ExitError](err)
	if !ok || exitErr.ExitCode() != 1 {
		t.Fatalf("expected exit code 1, got %v", err)
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr = %q, want empty", stderr.String())
	}
}

func TestUsageOnInvalidInputOnly(t *testing.T) {
	cfg := writeConfig(t, "[profile dev]\n")
	tests := []struct {
		name      string
		args      []string
		wantErr   string
		wantUsage bool
	}{
		{"unknown profile", []string{"nosuch"}, `Error: profile "nosuch" not found`, false},
		{"unknown flag", []string{"--bogus"}, "Error: unknown flag: --bogus", true},
		{"too many arguments", []string{"a", "b"}, "Error: accepts at most 1 arg(s)", true},
		{"unsupported shell init", []string{"shell-init", "sh"}, `Error: unsupported shell "sh"`, true},
		{"unsupported completion", []string{"completion", "sh"}, `Error: unsupported shell "sh"`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), buildBinary(t), tt.args...)
			cmd.Env = append(os.Environ(), "AWS_CONFIG_FILE="+cfg, "AWSCTX_STATE_DIR="+t.TempDir())
			var stderr strings.Builder
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			exitErr, ok := errors.AsType[*exec.ExitError](err)
			if !ok || exitErr.ExitCode() != 1 {
				t.Fatalf("expected exit code 1, got %v", err)
			}
			if len(out) != 0 {
				t.Errorf("stdout = %q, want empty", out)
			}
			if got := stderr.String(); !strings.HasPrefix(got, tt.wantErr) || strings.Contains(got, "\nUsage:") != tt.wantUsage {
				t.Errorf("stderr = %q, want error prefix %q and usage = %v", got, tt.wantErr, tt.wantUsage)
			}
		})
	}
}

func TestUnknownProfileWithBrokenStderr(t *testing.T) {
	cfg := writeConfig(t, "[profile dev]\n")
	cmd := exec.CommandContext(t.Context(), buildBinary(t), "nosuch")
	cmd.Env = append(os.Environ(), "AWS_CONFIG_FILE="+cfg, "AWSCTX_STATE_DIR="+t.TempDir())
	cmd.Stderr = closedReadPipe(t)
	out, err := cmd.Output()
	exitErr, ok := errors.AsType[*exec.ExitError](err)
	if !ok || exitErr.ExitCode() != 1 {
		t.Fatalf("expected exit code 1, got %v", err)
	}
	if len(out) != 0 {
		t.Errorf("expected empty stdout, got %q", out)
	}
}

func TestSwitchWithBrokenStderr(t *testing.T) {
	bin := buildBinary(t)
	cfg := writeConfig(t, "[profile dev]\n[profile prod]\n")
	stateDir := t.TempDir()

	cmd := exec.CommandContext(t.Context(), bin, "prod")
	cmd.Env = append(os.Environ(), "AWS_CONFIG_FILE="+cfg, "AWSCTX_STATE_DIR="+stateDir, "AWS_PROFILE=dev")
	cmd.Stderr = closedReadPipe(t)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("switch with broken stderr: %v", err)
	}
	if got, want := string(out), "export AWS_PROFILE=prod\n"; got != want {
		t.Errorf("stdout = %q, want %q", got, want)
	}
	if previous, err := os.ReadFile(filepath.Join(stateDir, "previous")); err != nil || string(previous) != "dev" {
		t.Errorf("previous profile = %q, %v; want dev", previous, err)
	}
}

func TestSwitchPrevious(t *testing.T) {
	bin := buildBinary(t)
	cfg := writeConfig(t, "[profile dev]\n[profile prod]\n")
	stateDir := t.TempDir()

	run := func(profile string, args ...string) string {
		cmd := exec.CommandContext(t.Context(), bin, args...)
		cmd.Env = append(os.Environ(),
			"AWS_CONFIG_FILE="+cfg,
			"AWSCTX_STATE_DIR="+stateDir,
			"AWS_PROFILE="+profile,
		)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("cmd %v failed: %v", args, err)
		}
		return strings.TrimSpace(string(out))
	}

	run("dev", "prod") // switch dev→prod, writes previous=dev
	got := run("prod", "-")
	if got != "export AWS_PROFILE=dev" {
		t.Errorf("expected 'export AWS_PROFILE=dev', got %q", got)
	}
}

func TestSwitchPreviousDeleted(t *testing.T) {
	bin := buildBinary(t)
	cfg := writeConfig(t, "[profile dev]\n")
	stateDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(stateDir, "previous"), []byte("gone"), 0o600); err != nil {
		t.Fatal(err)
	}

	cmd := exec.CommandContext(t.Context(), bin, "-")
	cmd.Env = append(os.Environ(),
		"AWS_CONFIG_FILE="+cfg,
		"AWSCTX_STATE_DIR="+stateDir,
	)
	out, err := cmd.Output()
	if err == nil {
		t.Fatal("expected error when previous profile no longer exists in config")
	}
	if len(out) != 0 {
		t.Errorf("expected empty stdout, got %q", out)
	}
}

func TestSwitchPreviousStateErrors(t *testing.T) {
	bin := buildBinary(t)
	cfg := writeConfig(t, "[profile dev]\n")
	tests := []struct {
		name      string
		setup     func(*testing.T, string)
		wantError string
	}{
		{
			name:      "missing",
			setup:     func(*testing.T, string) {},
			wantError: "no previous profile",
		},
		{
			name: "empty",
			setup: func(t *testing.T, stateDir string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(stateDir, "previous"), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			},
			wantError: "previous profile state is empty",
		},
		{
			name: "control characters",
			setup: func(t *testing.T, stateDir string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(stateDir, "previous"), []byte(" \n\t"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
			wantError: "profile contains control characters",
		},
		{
			name: "unreadable",
			setup: func(t *testing.T, stateDir string) {
				t.Helper()
				if err := os.Mkdir(filepath.Join(stateDir, "previous"), 0o700); err != nil {
					t.Fatal(err)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stateDir := t.TempDir()
			tt.setup(t, stateDir)
			cmd := exec.CommandContext(t.Context(), bin, "-")
			cmd.Env = append(os.Environ(),
				"AWS_CONFIG_FILE="+cfg,
				"AWSCTX_STATE_DIR="+stateDir,
			)
			var stdout, stderr strings.Builder
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr

			err := cmd.Run()
			if err == nil {
				t.Fatal("previous-profile state error succeeded, want error")
			}
			if stdout.Len() != 0 {
				t.Errorf("stdout = %q, want empty", stdout.String())
			}
			if tt.wantError != "" && !strings.Contains(stderr.String(), tt.wantError) {
				t.Errorf("stderr = %q, want %q", stderr.String(), tt.wantError)
			}
		})
	}
}

func TestUnset(t *testing.T) {
	bin := buildBinary(t)
	cmd := exec.CommandContext(t.Context(), bin, "-u")
	cmd.Env = os.Environ()
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("unset failed: %v", err)
	}
	got := strings.TrimSpace(string(out))
	want := "unset AWS_PROFILE\nunset AWS_DEFAULT_REGION"
	if got != want {
		t.Errorf("expected %q, got %q", want, got)
	}
	if got, want := stderr.String(), "Cleared AWS profile and region\n"; got != want {
		t.Errorf("stderr = %q, want %q", got, want)
	}
}

func TestRegionFlag(t *testing.T) {
	bin := buildBinary(t)
	cmd := exec.CommandContext(t.Context(), bin, "-r", "us-east-1")
	cmd.Env = os.Environ()
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("region flag failed: %v", err)
	}
	if got := strings.TrimSpace(string(out)); got != "export AWS_DEFAULT_REGION=us-east-1" {
		t.Errorf("expected 'export AWS_DEFAULT_REGION=us-east-1', got %q", got)
	}
	if got, want := stderr.String(), "Switched to region us-east-1\n"; got != want {
		t.Errorf("stderr = %q, want %q", got, want)
	}
}

func TestRegionFlagWithProfile(t *testing.T) {
	bin := buildBinary(t)
	cfg := writeConfig(t, "[default]\n[profile dev]\n")
	stateDir := t.TempDir()

	cmd := exec.CommandContext(t.Context(), bin, "dev", "-r", "ap-southeast-1")
	cmd.Env = append(os.Environ(),
		"AWS_CONFIG_FILE="+cfg,
		"AWSCTX_STATE_DIR="+stateDir,
	)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("region+profile failed: %v", err)
	}
	got := strings.TrimSpace(string(out))
	want := "export AWS_PROFILE=dev\nexport AWS_DEFAULT_REGION=ap-southeast-1"
	if got != want {
		t.Errorf("expected %q, got %q", want, got)
	}
	if got, want := stderr.String(), "Switched to profile dev and region ap-southeast-1\n"; got != want {
		t.Errorf("stderr = %q, want %q", got, want)
	}
}

func TestProfileFlag(t *testing.T) {
	bin := buildBinary(t)
	cfg := writeConfig(t, "[default]\n[profile dev]\n[profile prod]\n")
	stateDir := t.TempDir()

	cmd := exec.CommandContext(t.Context(), bin, "--profile", "dev")
	cmd.Env = append(os.Environ(),
		"AWS_CONFIG_FILE="+cfg,
		"AWSCTX_STATE_DIR="+stateDir,
	)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("--profile flag failed: %v", err)
	}
	if got := strings.TrimSpace(string(out)); got != "export AWS_PROFILE=dev" {
		t.Errorf("expected 'export AWS_PROFILE=dev', got %q", got)
	}
}

func TestProfileShortFlag(t *testing.T) {
	bin := buildBinary(t)
	cfg := writeConfig(t, "[default]\n[profile dev]\n[profile prod]\n")
	stateDir := t.TempDir()

	cmd := exec.CommandContext(t.Context(), bin, "-p", "prod")
	cmd.Env = append(os.Environ(),
		"AWS_CONFIG_FILE="+cfg,
		"AWSCTX_STATE_DIR="+stateDir,
	)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("-p flag failed: %v", err)
	}
	if got := strings.TrimSpace(string(out)); got != "export AWS_PROFILE=prod" {
		t.Errorf("expected 'export AWS_PROFILE=prod', got %q", got)
	}
}

func TestProfileFlagWithRegion(t *testing.T) {
	bin := buildBinary(t)
	cfg := writeConfig(t, "[default]\n[profile dev]\n")
	stateDir := t.TempDir()

	cmd := exec.CommandContext(t.Context(), bin, "--profile", "dev", "-r", "ap-southeast-1")
	cmd.Env = append(os.Environ(),
		"AWS_CONFIG_FILE="+cfg,
		"AWSCTX_STATE_DIR="+stateDir,
	)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("--profile + -r failed: %v", err)
	}
	got := strings.TrimSpace(string(out))
	want := "export AWS_PROFILE=dev\nexport AWS_DEFAULT_REGION=ap-southeast-1"
	if got != want {
		t.Errorf("expected %q, got %q", want, got)
	}
}

func TestProfileFlagPrevious(t *testing.T) {
	bin := buildBinary(t)
	cfg := writeConfig(t, "[profile dev]\n[profile prod]\n")
	stateDir := t.TempDir()

	run := func(profile string, args ...string) string {
		cmd := exec.CommandContext(t.Context(), bin, args...)
		cmd.Env = append(os.Environ(),
			"AWS_CONFIG_FILE="+cfg,
			"AWSCTX_STATE_DIR="+stateDir,
			"AWS_PROFILE="+profile,
		)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("cmd %v failed: %v", args, err)
		}
		return strings.TrimSpace(string(out))
	}

	run("dev", "prod")
	got := run("prod", "--profile", "-")
	if got != "export AWS_PROFILE=dev" {
		t.Errorf("expected 'export AWS_PROFILE=dev', got %q", got)
	}
}

func TestExportedExitCodeNeedsShellWrapper(t *testing.T) {
	cfg := writeConfig(t, "[profile dev]\n[profile prod]\n")
	const exported = 10
	tests := []struct {
		name     string
		args     []string
		wrapped  bool
		wantCode int
		wantOut  string
	}{
		{"switch", []string{"prod"}, true, exported, "export AWS_PROFILE=prod\nexport AWSCTX_PREVIOUS=dev\nstatus Switched to profile prod\n"},
		{"switch to current profile", []string{"dev"}, true, exported, "export AWS_PROFILE=dev\nexport AWSCTX_PREVIOUS=\nstatus Switched to profile dev\n"},
		{"region", []string{"-r", "us-east-1"}, true, exported, "export AWS_DEFAULT_REGION=us-east-1\nstatus Switched to region us-east-1\n"},
		{"unset", []string{"-u"}, true, exported, "unset AWS_PROFILE\nunset AWS_DEFAULT_REGION\nexport AWSCTX_PREVIOUS=dev\nstatus Cleared AWS profile and region\n"},
		{"current", []string{"-c"}, true, 0, "dev\n"},
		{"unknown profile", []string{"nosuch"}, true, 1, ""},
		{"switch without wrapper", []string{"prod"}, false, 0, "export AWS_PROFILE=prod\n"},
		{"unset without wrapper", []string{"-u"}, false, 0, "unset AWS_PROFILE\nunset AWS_DEFAULT_REGION\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), buildBinary(t), tt.args...)
			cmd.Env = append(os.Environ(), "AWS_CONFIG_FILE="+cfg, "AWSCTX_STATE_DIR="+t.TempDir(), "AWS_PROFILE=dev")
			if tt.wrapped {
				cmd.Env = append(cmd.Env, "AWSCTX_SHELL=1")
			}
			out, _ := cmd.Output()
			if got := cmd.ProcessState.ExitCode(); got != tt.wantCode {
				t.Errorf("exit code = %d, want %d", got, tt.wantCode)
			}
			if string(out) != tt.wantOut {
				t.Errorf("stdout = %q, want %q", out, tt.wantOut)
			}
		})
	}
}

// runInShells runs a script after loading the real wrapper around the real binary.
func runInShells(t *testing.T, config, script, want string) {
	t.Helper()
	bin := buildBinary(t)
	for _, shell := range []struct {
		name string
		args []string
	}{
		{"bash", []string{"--noprofile", "--norc", "-c"}},
		{"zsh", []string{"-f", "-c"}},
		{"fish", []string{"--no-config", "-c"}},
	} {
		t.Run(shell.name, func(t *testing.T) {
			path, err := exec.LookPath(shell.name)
			if err != nil {
				if os.Getenv("AWSCTX_REQUIRE_TOOLS") == "1" {
					t.Fatal(err)
				}
				t.Skip(err)
			}
			wrapper, err := exec.CommandContext(t.Context(), bin, "shell-init", shell.name).Output()
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.CommandContext(t.Context(), path, append(shell.args, string(wrapper)+"\n"+script)...)
			cmd.Env = append(os.Environ(),
				"PATH="+filepath.Dir(bin)+string(os.PathListSeparator)+os.Getenv("PATH"),
				"AWS_CONFIG_FILE="+writeConfig(t, config), "AWSCTX_STATE_DIR="+t.TempDir())
			var stderr strings.Builder
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			if err != nil || string(out) != want {
				t.Errorf("got %q, err %v\nwant %q\nstderr: %s", out, err, want, stderr.String())
			}
		})
	}
}

func TestShellWrapperFollowsBinary(t *testing.T) {
	// The last profile makes completion print a line that looks like an operation.
	config := "[profile ls]\n[profile corp]\n[profile -h]\n[profile \"unset AWS_PROFILE\"]\n"
	table := "  NAME               ACCOUNT ID\n  ls                 -\n* corp               -\n  -h                 -\n  unset AWS_PROFILE  -\n"
	runInShells(t, config, `
awsctx -p ls; echo "1:$AWS_PROFILE"
awsctx -pcorp; echo "2:$AWS_PROFILE"
awsctx -c
awsctx ls
awsctx -r us-east-1 ls # rejected: ls has no -r flag
awsctx -cp -h -r __completeNoDesc -c=false -p ""; echo "3:$AWS_PROFILE"
awsctx -p -h; echo "4:$AWS_PROFILE"
awsctx -r us-east-1 -p ls; echo "5:$AWS_PROFILE $AWS_DEFAULT_REGION"
awsctx nosuch; echo "6:$AWS_PROFILE"
awsctx -uh=false; echo "7:$AWS_PROFILE$AWS_DEFAULT_REGION"
`, "1:ls\n2:corp\ncorp\n"+table+
		"-\nls\ncorp\n-h\nunset AWS_PROFILE\n:4\n3:corp\n"+
		"4:-h\n5:ls us-east-1\n6:ls\n7:\n")
}

func TestPreviousProfileIsPerShell(t *testing.T) {
	config := "[profile alpha]\n[profile beta]\n[profile gamma]\n[profile delta]\n"
	runInShells(t, config, `
awsctx alpha
awsctx beta
env -u AWSCTX_PREVIOUS -u AWSCTX_SHELL AWS_PROFILE=gamma awsctx delta # another terminal
awsctx -; echo "$AWS_PROFILE"
awsctx -; echo "$AWS_PROFILE"
awsctx -u; echo "none:$AWS_PROFILE"
awsctx -; echo "$AWS_PROFILE"
`, "export AWS_PROFILE=delta\nalpha\nbeta\nnone:\nbeta\n")
}

func TestPreviousProfileInNewShell(t *testing.T) {
	config := "[profile alpha]\n[profile beta]\n[profile gamma]\n[profile delta]\n"
	// "env awsctx" runs the binary without the wrapper, like another terminal.
	const otherTerminal = "env -u AWSCTX_PREVIOUS AWS_PROFILE=gamma awsctx delta\n"
	const otherOutput = "export AWS_PROFILE=delta\n"
	tests := []struct{ name, script, want string }{
		{"not switched yet", otherTerminal + `awsctx -; echo "$AWS_PROFILE"`, otherOutput + "gamma\n"},
		{"first switch", "awsctx alpha\n" + otherTerminal + `awsctx - || echo none; echo "$AWS_PROFILE"`,
			otherOutput + "none\nalpha\n"},
		{"first switch keeps the current profile", "export AWS_PROFILE=alpha\nawsctx alpha\n" + otherTerminal + `awsctx - || echo none; echo "$AWS_PROFILE"`,
			otherOutput + "none\nalpha\n"},
		{"second switch", "awsctx alpha\nawsctx beta\nawsctx beta\n" + otherTerminal + `awsctx -; echo "$AWS_PROFILE"`,
			otherOutput + "alpha\n"},
		{"switch after unset", "awsctx alpha\nawsctx -u\nawsctx beta\n" + otherTerminal + `awsctx -; echo "$AWS_PROFILE"`,
			otherOutput + "alpha\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { runInShells(t, config, tt.script, tt.want) })
	}
}

func TestShellWrapperSucceedsWhenNothingToUnset(t *testing.T) {
	// The first -u ends by exporting AWSCTX_PREVIOUS. The second ends by unsetting a missing variable.
	runInShells(t, "", "awsctx -u && echo one\nawsctx -u && echo two", "one\ntwo\n")
}

func TestFishUnsetKeepsUniversalVariables(t *testing.T) {
	fish, err := exec.LookPath("fish")
	if err != nil {
		if os.Getenv("AWSCTX_REQUIRE_TOOLS") == "1" {
			t.Fatal(err)
		}
		t.Skip(err)
	}
	bin := buildBinary(t)
	cfg := writeConfig(t, "[profile dev]\n[profile prod]\n")
	const report = `
echo "rc=$status profile=$AWS_PROFILE region=$AWS_DEFAULT_REGION"
set -qU AWS_PROFILE; and echo "universal profile"
set -qU AWS_DEFAULT_REGION; and echo "universal region"
true`
	const profileWarning = "warning: AWS_PROFILE=prod is still set by a fish universal variable. To remove it from all shells: set -eU AWS_PROFILE\n"
	const shadowedProfileWarning = "warning: AWS_PROFILE is set by a fish universal variable. To remove it from all shells: set -eU AWS_PROFILE\n"
	const regionWarning = "warning: AWS_DEFAULT_REGION=eu-west-1 is still set by a fish universal variable. To remove it from all shells: set -eU AWS_DEFAULT_REGION\n"
	tests := []struct{ name, script, want, warnings string }{
		{"hidden by a switch", "set -Ux AWS_PROFILE prod; awsctx dev; awsctx -u",
			"rc=1 profile=dev region=\nuniversal profile\n", shadowedProfileWarning},
		{"only universal", "set -Ux AWS_PROFILE prod; set -Ux AWS_DEFAULT_REGION eu-west-1; awsctx -u",
			"rc=1 profile=prod region=eu-west-1\nuniversal profile\nuniversal region\n", profileWarning + regionWarning},
		{"profile only, region cleared", "set -Ux AWS_PROFILE prod; awsctx dev -r us-east-1; awsctx -u",
			"rc=1 profile=dev region=us-east-1\nuniversal profile\n", shadowedProfileWarning},
		{"not exported", "set -U AWS_PROFILE prod; awsctx dev; awsctx -u",
			"rc=0 profile=prod region=\nuniversal profile\n", ""},
		{"no universal", "awsctx dev -r us-east-1; awsctx -u", "rc=0 profile= region=\n", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Universal variables are saved in the config directory. --no-config would disable them.
			home := t.TempDir()
			cmd := exec.CommandContext(t.Context(), fish, "-c", "awsctx shell-init fish | source; "+tt.script+report)
			cmd.Env = append(os.Environ(), "HOME="+home, "XDG_CONFIG_HOME="+home, "XDG_DATA_HOME="+home, "XDG_CACHE_HOME="+home,
				"PATH="+filepath.Dir(bin)+string(os.PathListSeparator)+os.Getenv("PATH"),
				"AWS_CONFIG_FILE="+cfg, "AWSCTX_STATE_DIR="+t.TempDir())
			var stderr strings.Builder
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			if err != nil || string(out) != tt.want {
				t.Errorf("got %q, err %v, want %q\nstderr: %s", out, err, tt.want, stderr.String())
			}
			gotStderr := stderr.String()
			if strings.HasPrefix(gotStderr, "Switched to profile ") {
				_, gotStderr, _ = strings.Cut(gotStderr, "\n")
			}
			wantStderr := tt.warnings
			if wantStderr == "" {
				wantStderr = "Cleared AWS profile and region\n"
			}
			if gotStderr != wantStderr {
				t.Errorf("stderr = %q, want %q", gotStderr, wantStderr)
			}
		})
	}
}

func TestFishLocalShadowingFailsSwitchAndUnset(t *testing.T) {
	fish, err := exec.LookPath("fish")
	if err != nil {
		if os.Getenv("AWSCTX_REQUIRE_TOOLS") == "1" {
			t.Fatal(err)
		}
		t.Skip(err)
	}
	bin := buildBinary(t)
	cfg := writeConfig(t, "[profile qa]\n[profile dev]\n[profile prod]\n")
	stateDir := t.TempDir()

	script := `
awsctx shell-init fish | source
awsctx qa
awsctx dev -r us-east-1
begin
  set -lx AWS_DEFAULT_REGION us-west-2
  awsctx prod -r us-east-1
  set -l region_rc $status
  echo "region_rc=$region_rc"
end
echo "after_region active=$AWS_PROFILE region=$AWS_DEFAULT_REGION previous=$AWSCTX_PREVIOUS"
begin
  set -lx AWS_PROFILE prod
  awsctx qa
  set -l switch_rc $status
  echo "switch_rc=$switch_rc current=$(awsctx -c)"
  awsctx -u
  set -l unset_rc $status
  echo "unset_rc=$unset_rc current=$(awsctx -c)"
end
echo "after_unset active=$AWS_PROFILE region=$AWS_DEFAULT_REGION previous=$AWSCTX_PREVIOUS"
`
	cmd := exec.CommandContext(t.Context(), fish, "--no-config", "-c", script)
	cmd.Env = append(os.Environ(),
		"PATH="+filepath.Dir(bin)+string(os.PathListSeparator)+os.Getenv("PATH"),
		"AWS_CONFIG_FILE="+cfg,
		"AWSCTX_STATE_DIR="+stateDir,
	)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("fish exited with error: %v\nstdout: %s\nstderr: %s", err, out, stderr.String())
	}
	want := "region_rc=1\n" +
		"after_region active=dev region=us-east-1 previous=qa\n" +
		"switch_rc=1 current=prod\n" +
		"unset_rc=1 current=prod\n" +
		"after_unset active=dev region=us-east-1 previous=qa\n"
	if string(out) != want {
		t.Errorf("stdout = %q, want %q", out, want)
	}
	for _, warn := range []string{
		"warning: AWS_DEFAULT_REGION is shadowed by a fish local variable. It was not changed.\n",
		"warning: AWS_PROFILE is shadowed by a fish local variable. It was not changed.\n",
		"warning: AWS_PROFILE=prod is still set by a fish local variable.\n",
	} {
		if !strings.Contains(stderr.String(), warn) {
			t.Errorf("stderr = %q, want warning %q", stderr.String(), warn)
		}
	}
	if strings.Count(stderr.String(), "Switched to profile") != 2 || strings.Contains(stderr.String(), "Cleared AWS profile and region") {
		t.Errorf("stderr printed status for failed switch/unset: %q", stderr.String())
	}
	if prev, err := os.ReadFile(filepath.Join(stateDir, "previous")); err != nil || string(prev) != "qa" {
		t.Errorf("shared previous = %q, %v; want qa", prev, err)
	}
}

func TestFailedWrapperSwitchPreservesSharedPrevious(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		if os.Getenv("AWSCTX_REQUIRE_TOOLS") == "1" {
			t.Fatal(err)
		}
		t.Skip(err)
	}
	bin := buildBinary(t)
	cfg := writeConfig(t, "[profile qa]\n[profile dev]\n[profile prod]\n")

	tests := []struct{ name, readonly, cmd, want string }{
		{"readonly profile", "readonly AWS_PROFILE", "awsctx prod", "rc=1 active=dev region= previous=qa\n"},
		{"readonly region", "readonly AWS_DEFAULT_REGION=us-east-1", "awsctx prod -r us-west-2", "rc=1 active=dev region=us-east-1 previous=qa\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stateDir := t.TempDir()
			script := `
eval "$(awsctx shell-init bash)"
awsctx qa
awsctx dev
` + tt.readonly + `
` + tt.cmd + ` && exit 1
echo "rc=$? active=$AWS_PROFILE region=$AWS_DEFAULT_REGION previous=$AWSCTX_PREVIOUS"
`
			cmd := exec.CommandContext(t.Context(), bash, "--noprofile", "--norc", "-c", script)
			cmd.Env = append(os.Environ(),
				"PATH="+filepath.Dir(bin)+string(os.PathListSeparator)+os.Getenv("PATH"),
				"AWS_CONFIG_FILE="+cfg,
				"AWSCTX_STATE_DIR="+stateDir,
			)
			var stderr strings.Builder
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("bash exited with error: %v\nstdout: %s\nstderr: %s", err, out, stderr.String())
			}
			if string(out) != tt.want {
				t.Errorf("stdout = %q, want %q", out, tt.want)
			}
			if strings.Count(stderr.String(), "Switched to profile") != 2 {
				t.Errorf("stderr printed status for failed switch: %q", stderr.String())
			}
			if prev, err := os.ReadFile(filepath.Join(stateDir, "previous")); err != nil || string(prev) != "qa" {
				t.Errorf("shared previous = %q, %v; want qa", prev, err)
			}
		})
	}
}

func TestShellWrapperIgnoresStatusWriteError(t *testing.T) {
	// A closed stderr must not stop a script or skip saving the shared previous profile.
	runInShells(t, "[profile qa]\n[profile dev]\n", `
[ -n "$FISH_VERSION" ] || set -e
awsctx qa
awsctx dev 2>&-
echo "active=$AWS_PROFILE previous=$AWSCTX_PREVIOUS"
cat "$AWSCTX_STATE_DIR/previous"; echo
awsctx -u 2>&-
echo "cleared=$AWS_PROFILE"
`, "active=dev previous=qa\nqa\ncleared=\n")
}

func TestCredentialsOnlyWithoutHome(t *testing.T) {
	cmd := exec.CommandContext(t.Context(), buildBinary(t), "legacy")
	cmd.Env = append(os.Environ(), "HOME=", "AWS_CONFIG_FILE=",
		"AWS_SHARED_CREDENTIALS_FILE="+writeConfig(t, "[legacy]\n"))
	out, err := cmd.Output()
	if err != nil || string(out) != "export AWS_PROFILE=legacy\n" {
		t.Errorf("got %q, err %v", out, err)
	}
}

func TestProfileFlagCompletion(t *testing.T) {
	bin := buildBinary(t)
	cfg := writeConfig(t, "[default]\n[profile dev]\n[profile prod]\n")

	for _, flag := range []string{"--profile", "-p"} {
		t.Run(flag, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), bin, "__complete", flag, "")
			cmd.Env = append(os.Environ(), "AWS_CONFIG_FILE="+cfg)
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("completion for %s failed: %v", flag, err)
			}
			got := string(out)
			for _, want := range []string{"dev", "prod", "-"} {
				if !strings.Contains(got, want) {
					t.Errorf("completion for %s: expected %q in output, got:\n%s", flag, want, got)
				}
			}
		})
	}
}

func TestProfileFlagCompletionOmitsAlteredNames(t *testing.T) {
	// Cobra trims spaces and cuts at tabs, so these names would complete to another profile.
	// "-" always means the previous profile, so it appears once.
	credentials := writeConfig(t, "[-]\n[ sp]\n[sp]\n[dev ]\n[a\tb]\n[   ]\n[team dev]\n")
	for command, want := range map[string]string{
		"__complete":       "-\tSwitch to previous profile\nsp\tAWS Profile\nteam dev\tAWS Profile\n:4\n",
		"__completeNoDesc": "-\nsp\nteam dev\n:4\n",
	} {
		t.Run(command, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), buildBinary(t), command, "-p", "")
			cmd.Env = append(os.Environ(), "AWS_SHARED_CREDENTIALS_FILE="+credentials)
			out, err := cmd.Output()
			if err != nil || string(out) != want {
				t.Errorf("got %q, err %v, want %q", out, err, want)
			}
		})
	}
}

func TestPositionalArgNoCompletion(t *testing.T) {
	bin := buildBinary(t)
	cfg := writeConfig(t, "[profile dev]\n[profile prod]\n")

	cmd := exec.CommandContext(t.Context(), bin, "__complete", "")
	cmd.Env = append(os.Environ(), "AWS_CONFIG_FILE="+cfg)
	out, _ := cmd.Output()
	got := string(out)
	for _, unwanted := range []string{"dev", "prod"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("positional completion should not list profiles, got %q in output:\n%s", unwanted, got)
		}
	}
}

func TestList(t *testing.T) {
	bin := buildBinary(t)
	cfg := writeConfig(t, "[default]\nsso_account_id = 111122223333\n\n[profile dev]\nsso_account_id = 444455556666\n\n[profile prod]\n")

	cmd := exec.CommandContext(t.Context(), bin, "list-profile")
	cmd.Env = append(os.Environ(),
		"AWS_CONFIG_FILE="+cfg,
		"AWS_PROFILE=dev",
	)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("list failed: %v", err)
	}
	got := string(out)
	if !strings.Contains(got, "* dev") {
		t.Errorf("current profile not marked with *, got:\n%s", got)
	}
	if !strings.Contains(got, "111122223333") {
		t.Errorf("expected default account ID in output, got:\n%s", got)
	}
	if !strings.Contains(got, "444455556666") {
		t.Errorf("expected dev account ID in output, got:\n%s", got)
	}
	if !strings.Contains(got, "-") {
		t.Errorf("expected '-' for prod (no account ID), got:\n%s", got)
	}
}

func TestListAlias(t *testing.T) {
	bin := buildBinary(t)
	cfg := writeConfig(t, "[profile dev]\n[profile prod]\n")

	cmd := exec.CommandContext(t.Context(), bin, "ls")
	cmd.Env = append(os.Environ(), "AWS_CONFIG_FILE="+cfg)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("ls alias failed: %v", err)
	}
	got := string(out)
	for _, want := range []string{"dev", "prod"} {
		if !strings.Contains(got, want) {
			t.Errorf("ls alias: expected %q in output, got:\n%s", want, got)
		}
	}
}

func TestListNoCurrentMark(t *testing.T) {
	bin := buildBinary(t)
	cfg := writeConfig(t, "[profile dev]\n[profile prod]\n")

	cmd := exec.CommandContext(t.Context(), bin, "list-profile")
	cmd.Env = append(os.Environ(),
		"AWS_CONFIG_FILE="+cfg,
		"AWS_PROFILE=",
	)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("list failed: %v", err)
	}
	if strings.Contains(string(out), "*") {
		t.Errorf("expected no '*' marker when no profile active, got:\n%s", out)
	}
}

func TestCurrent(t *testing.T) {
	bin := buildBinary(t)
	cmd := exec.CommandContext(t.Context(), bin, "-c")
	cmd.Env = append(os.Environ(), "AWS_PROFILE=staging")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("current failed: %v", err)
	}
	if got := strings.TrimSpace(string(out)); got != "staging" {
		t.Errorf("expected 'staging', got %q", got)
	}
}

func TestRejectsAmbiguousRootArguments(t *testing.T) {
	bin := buildBinary(t)
	cfg := writeConfig(t, "[profile dev]\n[profile prod]\n")

	tests := []struct {
		name string
		args []string
	}{
		{name: "positional and profile flag", args: []string{"dev", "--profile", "prod"}},
		{name: "current and region", args: []string{"--current", "--region", "us-east-1"}},
		{name: "current and unset", args: []string{"--current", "--unset"}},
		{name: "unset and region", args: []string{"--unset", "--region", "us-east-1"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), bin, tt.args...)
			cmd.Env = append(os.Environ(),
				"AWS_CONFIG_FILE="+cfg,
				"AWSCTX_STATE_DIR="+t.TempDir(),
			)
			out, err := cmd.Output()
			if err == nil {
				t.Fatalf("awsctx %v succeeded, want error", tt.args)
			}
			if len(out) != 0 {
				t.Errorf("stdout = %q, want empty", out)
			}
		})
	}
}

func TestCompletionRejectsUnsupportedShell(t *testing.T) {
	bin := buildBinary(t)
	cmd := exec.CommandContext(t.Context(), bin, "completion", "powershell")
	out, err := cmd.Output()
	if err == nil {
		t.Fatal("unsupported completion shell succeeded, want error")
	}
	if len(out) != 0 {
		t.Errorf("stdout = %q, want empty", out)
	}
}

func TestRegionRejectsControlCharacters(t *testing.T) {
	bin := buildBinary(t)
	cmd := exec.CommandContext(t.Context(), bin, "--region", "us-east-1\nunset AWS_PROFILE")
	out, err := cmd.Output()
	if err == nil {
		t.Fatal("region with control characters succeeded, want error")
	}
	if len(out) != 0 {
		t.Errorf("stdout = %q, want empty", out)
	}
}

func TestFalseBooleanFlagsDoNotConflict(t *testing.T) {
	bin := buildBinary(t)
	for _, flag := range []string{"--current=false", "--unset=false"} {
		t.Run(flag, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), bin, flag, "--region", "us-east-1")
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("awsctx %s failed: %v", flag, err)
			}
			if got, want := strings.TrimSpace(string(out)), "export AWS_DEFAULT_REGION=us-east-1"; got != want {
				t.Errorf("stdout = %q, want %q", got, want)
			}
		})
	}
}

func TestEmptyStringFlagsFail(t *testing.T) {
	bin := buildBinary(t)
	cfg := writeConfig(t, "[profile dev]\n")
	tests := []struct {
		name string
		args []string
	}{
		{name: "profile", args: []string{"--profile", "", "--region", "us-east-1"}},
		{name: "region", args: []string{"--profile", "dev", "--region", ""}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), bin, tt.args...)
			cmd.Env = append(os.Environ(), "AWS_CONFIG_FILE="+cfg)
			out, err := cmd.Output()
			if err == nil {
				t.Fatalf("awsctx %v succeeded, want empty-value error", tt.args)
			}
			if len(out) != 0 {
				t.Errorf("stdout = %q, want empty", out)
			}
		})
	}
}

func TestEmptyPositionalProfileFails(t *testing.T) {
	bin := buildBinary(t)
	cfg := writeConfig(t, "[profile dev]\n")
	cmd := exec.CommandContext(t.Context(), bin, "")
	cmd.Env = append(os.Environ(),
		"AWS_CONFIG_FILE="+cfg,
		"AWSCTX_STATE_DIR="+t.TempDir(),
	)
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	if err == nil {
		t.Fatal("empty positional profile succeeded, want error")
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want empty", stdout.String())
	}
	if !strings.Contains(stderr.String(), "profile cannot be empty") {
		t.Errorf("stderr = %q, want empty-profile error", stderr.String())
	}
}

func TestSkillBashSwitch(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		if os.Getenv("AWSCTX_REQUIRE_TOOLS") == "1" {
			t.Fatal(err)
		}
		t.Skip(err)
	}
	doc, err := os.ReadFile("skills/awsctx/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, found := strings.Cut(string(doc), "```bash\n")
	script, _, closed := strings.Cut(rest, "\n```")
	if !found || !closed {
		t.Fatal("missing Bash example")
	}
	cfg := writeConfig(t, "[profile dev]\n[profile old]\n[profile \"team dev\"]\n[profile \"ops $HOME *; $(echo test)\"]\n")
	for _, tc := range []struct {
		name, profile, setup string
		success              bool
	}{
		{"real wrapper", "dev", "", true},
		{"spaces", "team dev", "", true},
		{"shell metacharacters", "ops $HOME *; $(echo test)", "", true},
		{"empty profile", "", "", false},
		{"init fails after output", "dev", `awsctx() { command awsctx "$@"; return 1; }`, false},
		{"empty init", "dev", `awsctx() { :; }`, false},
		{"wrong profile", "dev", `awsctx() { echo 'awsctx() { export AWS_PROFILE=old; }'; }`, false},
		{"switch fails", "dev", `awsctx() { echo 'awsctx() { export AWS_PROFILE=dev; return 1; }'; }`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), "bash", "-c", tc.setup+"\n"+script+"\necho reached:\"$AWS_PROFILE\"", "skill", tc.profile)
			cmd.Env = append(os.Environ(), "PATH="+filepath.Dir(buildBinary(t))+":"+os.Getenv("PATH"),
				"AWS_PROFILE=old", "AWS_CONFIG_FILE="+cfg, "AWSCTX_STATE_DIR="+t.TempDir())
			out, err := cmd.CombinedOutput()
			if (err == nil) != tc.success || strings.Contains(string(out), "reached:") != tc.success ||
				(tc.success && !strings.HasSuffix(string(out), "reached:"+tc.profile+"\n")) {
				t.Fatalf("unexpected script result: %v\n%s", err, out)
			}
		})
	}
}

func TestSkillsInstall(t *testing.T) {
	want, err := os.ReadFile("skills/awsctx/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	run := func(t *testing.T, home string, success bool, args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), buildBinary(t), append([]string{"skills", "install"}, args...)...)
		cmd.Env = append(os.Environ(), "HOME="+home, "AWSCTX_SHELL=1")
		if out, err := cmd.CombinedOutput(); (err == nil) != success {
			t.Fatalf("install %v: %v\n%s", args, err, out)
		}
	}
	run(t, home, false, "--agent", "unknown")
	run(t, home, false, "extra")
	run(t, "relative", false)
	run(t, "", false)
	for agent, dir := range map[string]string{
		"": ".agents", "codex": ".agents", "claude-code": ".claude",
		"antigravity": ".gemini/config", "continue": ".continue",
		"cline": ".agents", "cursor": ".agents", "gemini-cli": ".agents",
		"github-copilot": ".agents", "kiro-cli": ".agents", "opencode": ".agents",
		"roo": ".agents", "windsurf": ".agents",
	} {
		t.Run("install-"+agent, func(t *testing.T) {
			home := t.TempDir()
			var args []string
			if agent != "" {
				args = []string{"--agent", agent}
			}
			path := filepath.Join(home, dir, "skills", "awsctx", "SKILL.md")
			run(t, home, true, args...)
			run(t, home, true, args...)
			if got, err := os.ReadFile(path); err != nil || string(got) != string(want) {
				t.Fatalf("bundled skill mismatch at %s: %v", path, err)
			}
			if err := os.WriteFile(path, []byte("custom"), 0o600); err != nil {
				t.Fatal(err)
			}
			run(t, home, false, args...)
			if got, err := os.ReadFile(path); err != nil || string(got) != "custom" {
				t.Fatalf("custom skill changed at %s: %v", path, err)
			}
		})
	}
	other := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(other, ".agents")); err != nil {
		t.Fatal(err)
	}
	run(t, other, false)
	if files, err := os.ReadDir(outside); err != nil || len(files) != 0 {
		t.Fatalf("unexpected writes outside home: %v, %v", files, err)
	}
}

func TestSkillsCommand(t *testing.T) {
	for _, tc := range []struct {
		args string
		code int
		want string
	}{
		{"skills", 0, "Available Commands:"},
		{"skills --help", 0, "Available Commands:"},
		{"skills instal", 1, "unknown command"},
		{"skills typo install", 1, "unknown command"},
	} {
		t.Run(tc.args, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), buildBinary(t), strings.Fields(tc.args)...)
			cmd.Env = append(os.Environ(), "HOME="+t.TempDir())
			out, err := cmd.CombinedOutput()
			if cmd.ProcessState.ExitCode() != tc.code || !strings.Contains(string(out), tc.want) {
				t.Fatalf("want exit %d and %q, got %v\n%s", tc.code, tc.want, err, out)
			}
		})
	}
}

func TestSkillsAgentCompletion(t *testing.T) {
	for _, command := range []string{"__complete", "__completeNoDesc"} {
		t.Run(command, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), buildBinary(t), command, "skills", "install", "--agent", "")
			cmd.Env = append(os.Environ(), "HOME="+t.TempDir())
			const want = "antigravity\nclaude-code\ncline\ncodex\ncontinue\ncursor\ngemini-cli\ngithub-copilot\nkiro-cli\nopencode\nroo\nwindsurf\n:4\n"
			if out, err := cmd.Output(); err != nil || string(out) != want {
				t.Errorf("got %q, err %v, want %q", out, err, want)
			}
		})
	}
}

// skillHome runs the binary with its own home directory.
type skillHome struct {
	t    *testing.T
	home string
	env  []string
}

func newSkillHome(t *testing.T) skillHome {
	home := t.TempDir()
	return skillHome{t, home, append(os.Environ(), "HOME="+home, "XDG_CONFIG_HOME=",
		"AWSCTX_STATE_DIR="+filepath.Join(home, "state"), "AWS_CONFIG_FILE="+writeConfig(t, "[profile dev]\n"))}
}

func (h skillHome) run(code int, args ...string) (stdout, stderr string) {
	h.t.Helper()
	cmd := exec.CommandContext(h.t.Context(), buildBinary(h.t), args...)
	cmd.Env = h.env
	var out, errOut strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errOut
	_ = cmd.Run()
	if got := cmd.ProcessState.ExitCode(); got != code {
		h.t.Fatalf("awsctx %q: exit %d, want %d\nstdout: %s\nstderr: %s", args, got, code, out.String(), errOut.String())
	}
	return out.String(), errOut.String()
}

func (h skillHome) path(dir string) string {
	return filepath.Join(h.home, dir, "skills", "awsctx", "SKILL.md")
}

func (h skillHome) write(dir, content string) {
	h.t.Helper()
	if err := os.MkdirAll(filepath.Dir(h.path(dir)), 0o755); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(h.path(dir), []byte(content), 0o644); err != nil {
		h.t.Fatal(err)
	}
}

func (h skillHome) want(dir, content string) {
	h.t.Helper()
	if got, err := os.ReadFile(h.path(dir)); err != nil || string(got) != content {
		h.t.Errorf("%s skill = %.40q, %v, want %.40q", dir, got, err, content)
	}
}

func readSkill(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestSkillsStatus(t *testing.T) {
	h := newSkillHome(t)
	if out, _ := h.run(0, "skills", "status"); out != "Agent:        codex\nPath:         ~/.agents/skills/awsctx/SKILL.md\nStatus:       Not installed\nAuto-update:  -\n" {
		t.Errorf("status = %q", out)
	}
	if files, err := os.ReadDir(h.home); err != nil || len(files) != 0 {
		t.Errorf("status wrote to home: %v, %v", files, err)
	}
	h.run(0, "skills", "install")
	h.run(0, "skills", "update", "--auto")
	h.write(".claude", readSkill(t, "tests/skill-v0.1.0.md"))
	h.write(".continue", "custom")
	out, _ := h.run(0, "skills", "status", "--all")
	var got []string
	for line := range strings.Lines(out) {
		got = append(got, strings.Join(strings.Fields(line), " "))
	}
	want := []string{
		"AGENT STATUS AUTO-UPDATE", "antigravity Not installed -", "claude-code Outdated Disabled",
		"cline Up to date Enabled", "codex Up to date Enabled", "continue Modified Disabled",
		"cursor Up to date Enabled", "gemini-cli Up to date Enabled", "github-copilot Up to date Enabled",
		"kiro-cli Up to date Enabled", "opencode Up to date Enabled", "roo Up to date Enabled", "windsurf Up to date Enabled",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("status --all =\n%s", out)
	}

	if err := os.Mkdir(filepath.Join(h.home, ".gemini"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/", filepath.Join(h.home, ".gemini", "config")); err != nil {
		t.Fatal(err)
	}
	out, stderr := h.run(1, "skills", "status", "--all")
	if !strings.Contains(out, "windsurf") || !strings.Contains(stderr, "antigravity") {
		t.Errorf("status with an unsafe path = %q, %q", out, stderr)
	}
	h.env = append(h.env, "HOME=relative")
	h.run(1, "skills", "status")
}

func TestSkillsUpdate(t *testing.T) {
	bundled, old := readSkill(t, "skills/awsctx/SKILL.md"), readSkill(t, "tests/skill-v0.1.0.md")
	h := newSkillHome(t)
	if _, stderr := h.run(1, "skills", "update", "--agent", "claude-code"); !strings.Contains(stderr, "awsctx skills install --agent claude-code") {
		t.Errorf("missing skill error = %q", stderr)
	}
	if out, _ := h.run(0, "skills", "update", "--all"); !strings.Contains(out, "No installed") {
		t.Errorf("update --all without skills = %q", out)
	}
	h.write(".agents", old)
	if out, _ := h.run(0, "skills", "update", "--agent", "cursor"); out != "Updated awsctx skill for cursor\n~/.agents/skills/awsctx/SKILL.md\n" {
		t.Errorf("update = %q", out)
	}
	h.want(".agents", bundled)
	if out, _ := h.run(0, "skills", "update"); out != "awsctx skill for codex is already up to date\n" {
		t.Errorf("second update = %q", out)
	}
	h.write(".agents", "custom")
	if _, stderr := h.run(1, "skills", "update"); !strings.Contains(stderr, "--force") {
		t.Errorf("modified skill error = %q", stderr)
	}
	h.want(".agents", "custom")

	h.write(".claude", old)
	h.write(".continue", bundled)
	out, _ := h.run(1, "skills", "update", "--all")
	if want := "[UPDATED]  ~/.claude/skills/awsctx/SKILL.md\n[SKIPPED]  ~/.agents/skills/awsctx/SKILL.md (modified)\n[CURRENT]  ~/.continue/skills/awsctx/SKILL.md\n\n1 updated, 1 current, 1 skipped, 0 failed\n"; out != want {
		t.Errorf("update --all = %q, want %q", out, want)
	}
	h.want(".claude", bundled)
	h.want(".agents", "custom")
	h.run(0, "skills", "update", "--force")
	h.want(".agents", bundled)
	if _, err := os.Stat(filepath.Join(h.home, ".config")); !os.IsNotExist(err) {
		t.Errorf("manual update created a config: %v", err)
	}
}

func TestSharedSkillErrorIsReportedOnce(t *testing.T) {
	h := newSkillHome(t)
	if err := os.Symlink(t.TempDir(), filepath.Join(h.home, ".agents")); err != nil {
		t.Fatal(err)
	}
	out, stderr := h.run(1, "skills", "status", "--all")
	if strings.Count(out, "Error") != 9 || strings.Count(stderr, "path escapes") != 1 {
		t.Errorf("status --all = %q, %q, want 9 rows and one error", out, stderr)
	}
}

func TestSkillsUpdateAllPartialFailure(t *testing.T) {
	h := newSkillHome(t)
	if err := os.Symlink(t.TempDir(), filepath.Join(h.home, ".agents")); err != nil {
		t.Fatal(err)
	}
	// One location before and one after the failing one.
	for _, dir := range []string{".claude", ".continue"} {
		h.write(dir, readSkill(t, "tests/skill-v0.1.0.md"))
	}
	out, _ := h.run(1, "skills", "update", "--all", "--auto")
	if !strings.HasPrefix(out, "Auto-update enabled for claude-code, continue\n") ||
		!strings.Contains(out, "[FAILED]   ~/.agents/skills/awsctx/SKILL.md") ||
		!strings.HasSuffix(out, "\n2 updated, 0 current, 0 skipped, 1 failed\n") {
		t.Errorf("update --all --auto = %q", out)
	}
	for _, dir := range []string{".claude", ".continue"} {
		h.want(dir, readSkill(t, "skills/awsctx/SKILL.md"))
	}
	config := readSkill(t, filepath.Join(h.home, ".config", "awsctx", "config.json"))
	if strings.Contains(config, "codex") || !strings.Contains(config, "continue") {
		t.Errorf("config = %s", config)
	}
}

func TestSkillsFlagConflicts(t *testing.T) {
	h := newSkillHome(t)
	h.run(0, "skills", "install")
	for _, args := range []string{
		"status --all --agent codex", "status --agent unknown", "status extra",
		"update --all --agent codex", "update --all --force", "update --auto --force",
		"update --auto=false --force", "update --agent unknown", "update --auto=false --agent unknown", "update extra",
	} {
		h.run(1, append([]string{"skills"}, strings.Fields(args)...)...)
	}
	for _, command := range []string{"status", "update"} {
		if out, _ := h.run(0, "__complete", "skills", command, "--agent", "c"); !strings.Contains(out, "claude-code\n") {
			t.Errorf("%s --agent completion = %q", command, out)
		}
	}
}

func TestAutoUpdateSettings(t *testing.T) {
	bundled, old := readSkill(t, "skills/awsctx/SKILL.md"), readSkill(t, "tests/skill-v0.1.0.md")
	h := newSkillHome(t)
	config := filepath.Join(h.home, ".config", "awsctx", "config.json")
	enabled := func(want bool, agent string) {
		t.Helper()
		if out, _ := h.run(0, "skills", "status", "--agent", agent); strings.Contains(out, "Enabled") != want {
			t.Errorf("%s auto-update enabled != %v:\n%s", agent, want, out)
		}
	}
	// Nothing is enabled unless the skill ends up current.
	h.run(1, "skills", "update", "--auto")
	h.write(".agents", "custom")
	h.run(1, "skills", "update", "--auto")
	h.run(0, "skills", "update", "--auto=false")
	if _, err := os.Stat(config); !os.IsNotExist(err) {
		t.Errorf("config exists: %v", err)
	}

	h.write(".agents", old)
	h.run(0, "skills", "update", "--auto=true", "--agent", "cursor")
	h.want(".agents", bundled)
	enabled(true, "codex")
	h.run(0, "skills", "update")
	enabled(true, "codex")
	h.write(".agents", old)
	h.run(0, "skills", "update", "--auto=false")
	h.want(".agents", old) // disabling leaves the skill alone
	enabled(false, "cursor")

	h.write(".claude", old)
	h.write(".continue", "custom")
	h.run(1, "skills", "update", "--auto", "--all")
	h.want(".claude", bundled)
	enabled(true, "codex")
	enabled(true, "claude-code")
	enabled(false, "continue")
	h.run(0, "skills", "update", "--auto=false", "--all")
	enabled(false, "codex")
	enabled(false, "claude-code")
}

func TestAutoUpdateOnSwitch(t *testing.T) {
	bundled, old := readSkill(t, "skills/awsctx/SKILL.md"), readSkill(t, "tests/skill-v0.1.0.md")
	h := newSkillHome(t)
	h.run(0, "skills", "install")
	h.write(".claude", old)
	h.run(0, "dev")
	h.want(".claude", old) // disabled by default
	h.run(0, "skills", "update", "--auto")
	h.env = append(h.env, "AWSCTX_PREVIOUS=dev")

	for _, args := range []string{"-c", "ls", "doctor", "skills status", "shell-init bash", "completion bash",
		"__complete -p d", "__save-previous dev", "--help", "--version"} {
		h.write(".agents", old)
		h.run(0, strings.Fields(args)...)
		h.want(".agents", old)
	}
	for _, args := range []string{"missing", "dev extra", "-r bad_region"} {
		h.run(1, strings.Fields(args)...)
		h.want(".agents", old)
	}
	for _, args := range []string{"dev", "-p dev", "-", "-u", "-r us-east-1"} {
		h.write(".agents", old)
		if _, stderr := h.run(0, strings.Fields(args)...); strings.Contains(stderr, "skill") {
			t.Errorf("successful auto-update is not silent: %q", stderr)
		}
		h.want(".agents", bundled)
		h.want(".claude", old)
	}

	if err := os.Remove(h.path(".agents")); err != nil {
		t.Fatal(err)
	}
	if _, stderr := h.run(0, "dev"); stderr != "Switched to profile dev\n" {
		t.Errorf("stderr with a removed skill = %q", stderr)
	}
	if _, err := os.Stat(h.path(".agents")); !os.IsNotExist(err) {
		t.Errorf("auto-update reinstalled the skill: %v", err)
	}
}

func TestAutoUpdateWaitsForWrapper(t *testing.T) {
	bundled, old := readSkill(t, "skills/awsctx/SKILL.md"), readSkill(t, "tests/skill-v0.1.0.md")
	for shell, tc := range map[string]struct{ init, block string }{
		"bash": {`eval "$(awsctx shell-init bash)"`, "readonly AWS_DEFAULT_REGION=us-east-1"},
		"zsh":  {`eval "$(awsctx shell-init zsh)"`, "readonly AWS_DEFAULT_REGION=us-east-1"},
		"fish": {"awsctx shell-init fish | source", "set -l AWS_DEFAULT_REGION us-east-1"},
	} {
		t.Run(shell, func(t *testing.T) {
			if _, err := exec.LookPath(shell); err != nil {
				if os.Getenv("AWSCTX_REQUIRE_TOOLS") == "1" {
					t.Fatal(err)
				}
				t.Skip(err)
			}
			h := newSkillHome(t)
			h.run(0, "skills", "install")
			h.run(0, "skills", "update", "--auto")
			run := func(script string) (string, error) {
				cmd := exec.CommandContext(t.Context(), shell, "-c", tc.init+"\n"+script)
				cmd.Env = append(h.env[:len(h.env):len(h.env)], "PATH="+filepath.Dir(buildBinary(t))+":"+os.Getenv("PATH"))
				out, err := cmd.CombinedOutput()
				return string(out), err
			}
			h.write(".agents", old)
			if out, err := run(tc.block + "\nawsctx -r us-west-2"); err == nil {
				t.Errorf("blocked switch succeeded: %s", out)
			}
			h.want(".agents", old)
			if out, err := run("awsctx -c; awsctx ls"); err != nil {
				t.Errorf("read-only commands: %v\n%s", err, out)
			}
			h.want(".agents", old)
			if out, err := run("awsctx -r us-west-2"); err != nil || out != "Switched to region us-west-2\n" {
				t.Errorf("switch = %q, %v", out, err)
			}
			h.want(".agents", bundled)
		})
	}
}

// A top-level command would hide a profile of the same name, and binaries without
// the command would switch to that profile.
func TestHiddenUpdateIsNotAProfileName(t *testing.T) {
	h := newSkillHome(t)
	h.env = append(h.env, "AWS_CONFIG_FILE="+writeConfig(t, "[profile __update-skills]\n[profile __update]\n"))
	for _, profile := range []string{"__update-skills", "__update"} {
		if out, _ := h.run(0, profile); out != "export AWS_PROFILE="+profile+"\n" {
			t.Errorf("awsctx %s = %q", profile, out)
		}
	}
	if out, _ := h.run(0, "skills", "--help"); strings.Contains(out, "__update") {
		t.Errorf("skills help shows the hidden command:\n%s", out)
	}
}

func TestAutoUpdateFailureKeepsSwitch(t *testing.T) {
	h := newSkillHome(t)
	h.run(0, "skills", "install")
	h.run(0, "skills", "update", "--auto")
	config := filepath.Join(h.home, ".config", "awsctx", "config.json")
	check := func(want string) {
		t.Helper()
		stdout, stderr := h.run(0, "dev")
		if stdout != "export AWS_PROFILE=dev\n" || !strings.Contains(stderr, "Switched to profile dev\nwarning: ") || !strings.Contains(stderr, want) {
			t.Errorf("direct switch = %q, %q", stdout, stderr)
		}
		wrapped := h
		wrapped.env = append(wrapped.env[:len(wrapped.env):len(wrapped.env)], "AWSCTX_SHELL=1")
		stdout, stderr = wrapped.run(10, "dev")
		if stderr != "" || strings.Contains(stdout, want) {
			t.Errorf("wrapped switch = %q, %q, want the update left to the wrapper", stdout, stderr)
		}
		for line := range strings.Lines(stdout) {
			if !strings.HasPrefix(line, "export ") && !strings.HasPrefix(line, "status ") {
				t.Errorf("unexpected protocol line %q", line)
			}
		}
		for _, shell := range []string{"bash", "zsh", "fish"} {
			if _, err := exec.LookPath(shell); err != nil {
				if os.Getenv("AWSCTX_REQUIRE_TOOLS") == "1" {
					t.Fatal(err)
				}
				continue
			}
			init := `eval "$(awsctx shell-init ` + shell + `)"`
			if shell == "fish" {
				init = "awsctx shell-init fish | source"
			}
			cmd := exec.CommandContext(t.Context(), shell, "-c", init+"\nawsctx dev && echo \"profile=$AWS_PROFILE\"")
			cmd.Env = append(h.env[:len(h.env):len(h.env)], "PATH="+filepath.Dir(buildBinary(t))+":"+os.Getenv("PATH"))
			var errOut strings.Builder
			cmd.Stderr = &errOut
			if out, err := cmd.Output(); err != nil || string(out) != "profile=dev\n" || !strings.Contains(errOut.String(), want) {
				t.Errorf("%s: %q, %v, stderr %q", shell, out, err, errOut.String())
			}
		}
	}
	h.write(".agents", "custom")
	check("local modifications")
	h.want(".agents", "custom")
	if err := os.WriteFile(config, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	check("invalid awsctx config")
	if got := readSkill(t, config); got != "{broken" {
		t.Errorf("config = %q", got)
	}
}
