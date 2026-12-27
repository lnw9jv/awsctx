package cmd

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// TestMain keeps the developer's AWS settings and saved state out of the tests.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "awsctx-cmd-*")
	if err != nil {
		panic(err)
	}
	for _, name := range []string{"AWS_PROFILE", "AWS_DEFAULT_PROFILE", "AWS_REGION", "AWS_DEFAULT_REGION", "AWS_ACCESS_KEY_ID", "AWSCTX_SHELL", "AWSCTX_PREVIOUS"} {
		os.Unsetenv(name)
	}
	os.Setenv("AWSCTX_STATE_DIR", filepath.Join(dir, "state"))
	os.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "xdg"))
	os.Setenv("AWS_CONFIG_FILE", filepath.Join(dir, "config"))
	os.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(dir, "credentials"))
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

type errorWriter struct {
	err error
}

func (w errorWriter) Write([]byte) (int, error) {
	return 0, w.err
}

func TestShellCommandsRejectUnsupportedShellInRunE(t *testing.T) {
	for _, c := range []*cobra.Command{completionCmd, shellInitCmd} {
		var stdout bytes.Buffer
		c.SetOut(&stdout)
		t.Cleanup(func() { c.SetOut(nil) })
		// Call RunE directly to bypass validateShellArg, as a caller adding to ValidArgs would.
		if err := c.RunE(c, []string{"sh"}); err == nil || !strings.Contains(err.Error(), `unsupported shell "sh"`) {
			t.Errorf("%s RunE(sh) error = %v, want unsupported shell", c.Name(), err)
		}
		if stdout.Len() != 0 {
			t.Errorf("%s RunE(sh) stdout = %q, want empty", c.Name(), stdout.String())
		}
	}
}

func resetRootFlags(t *testing.T) {
	t.Helper()
	oldUnset, oldCurrent := unsetFlag, currentFlag
	oldRegion, oldProfile := regionFlag, profileFlag
	t.Cleanup(func() {
		unsetFlag, currentFlag = oldUnset, oldCurrent
		regionFlag, profileFlag = oldRegion, oldProfile
	})
	unsetFlag, currentFlag = false, false
	regionFlag, profileFlag = "", ""
}

func TestRootUsesCommandOutputWriter(t *testing.T) {
	resetRootFlags(t)
	unsetFlag = true

	var stdout bytes.Buffer
	testCmd := &cobra.Command{}
	testCmd.SetOut(&stdout)
	testCmd.SetErr(&bytes.Buffer{})
	if err := rootCmd.RunE(testCmd, nil); err != nil {
		t.Fatalf("root RunE() error = %v", err)
	}
	if got, want := stdout.String(), "unset AWS_PROFILE\nunset AWS_DEFAULT_REGION\n"; got != want {
		t.Errorf("command stdout = %q, want %q", got, want)
	}
}

func TestRootPropagatesOutputError(t *testing.T) {
	resetRootFlags(t)
	unsetFlag = true

	wantErr := errors.New("write failed")
	var stderr bytes.Buffer
	testCmd := &cobra.Command{}
	testCmd.SetOut(errorWriter{err: wantErr})
	testCmd.SetErr(&stderr)
	err := rootCmd.RunE(testCmd, nil)
	if !errors.Is(err, wantErr) {
		t.Fatalf("root RunE() error = %v, want %v", err, wantErr)
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr = %q, want empty", stderr.String())
	}
}

func TestRootIgnoresStatusWriteError(t *testing.T) {
	resetRootFlags(t)
	tests := []struct {
		name   string
		unset  bool
		region string
		stdout string
	}{
		{name: "unset", unset: true, stdout: "unset AWS_PROFILE\nunset AWS_DEFAULT_REGION\n"},
		{name: "region", region: "us-east-1", stdout: "export AWS_DEFAULT_REGION=us-east-1\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			unsetFlag, regionFlag = tt.unset, tt.region
			var stdout bytes.Buffer
			testCmd := &cobra.Command{}
			testCmd.SetOut(&stdout)
			testCmd.SetErr(errorWriter{err: errors.New("stderr write failed")})
			if err := rootCmd.RunE(testCmd, nil); err != nil {
				t.Fatalf("root RunE() error = %v", err)
			}
			if got := stdout.String(); got != tt.stdout {
				t.Errorf("stdout = %q, want %q", got, tt.stdout)
			}
		})
	}
}

func TestRootRegionOnlyRejectsUnsafeRegion(t *testing.T) {
	resetRootFlags(t)
	regionFlag = "us-east-1\n"
	var stdout bytes.Buffer
	testCmd := &cobra.Command{}
	testCmd.SetOut(&stdout)
	err := rootCmd.RunE(testCmd, nil)
	if err == nil || !strings.Contains(err.Error(), "region contains control characters") {
		t.Fatalf("root RunE() error = %v, want unsafe region error", err)
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want empty", stdout.String())
	}
}

func TestValidateRootArgsRegionFormat(t *testing.T) {
	resetRootFlags(t)
	tests := []struct {
		region  string
		wantErr string
	}{
		{"-h", "use letters"},
		{"--help", "use letters"},
		{" us-east-1", "use letters"},
		{"us-east-1 ls", "use letters"},
		{"us-east-", "use letters"},
		{"us-east-1\n", "use letters"},
		{"123", "cannot be all digits"},
		{strings.Repeat("a", 64), "use letters"},
		{"US-EAST-1", ""},
		{"us--east-1", ""},
		{"RegionOne", ""},
		{"a", ""},
		{strings.Repeat("a", 63), ""},
		{"us-east-1", ""},
		{"ap-southeast-7", ""},
		{"us-gov-west-1", ""},
		{"us-iso-east-1", ""},
	}
	for _, tt := range tests {
		t.Run(tt.region, func(t *testing.T) {
			var stdout bytes.Buffer
			testCmd := &cobra.Command{}
			testCmd.SetOut(&stdout)
			testCmd.Flags().StringVar(&regionFlag, "region", "", "")
			if err := testCmd.Flags().Set("region", tt.region); err != nil {
				t.Fatal(err)
			}
			err := validateRootArgs(testCmd, nil)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("validateRootArgs() error = %v, want error containing %q", err, tt.wantErr)
				}
			} else if err != nil {
				t.Errorf("validateRootArgs() error = %v, want nil", err)
			}
			if stdout.Len() != 0 {
				t.Errorf("stdout = %q, want empty", stdout.String())
			}
		})
	}
}

func TestValidateRootArgsReportsConflictsFirst(t *testing.T) {
	tests := []struct {
		name    string
		set     func()
		region  string
		args    []string
		wantErr string
	}{
		{"unset with bad region", func() { unsetFlag = true }, "us-east-", nil, "--unset cannot be combined"},
		{"current with bad region", func() { currentFlag = true }, "us-east-", nil, "--current cannot be combined"},
		{"unset with empty region", func() { unsetFlag = true }, "", nil, "--unset cannot be combined"},
		{"unset with empty profile", func() { unsetFlag = true }, "us-east-1", []string{""}, "--unset cannot be combined"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetRootFlags(t)
			tt.set()
			testCmd := &cobra.Command{}
			testCmd.Flags().StringVar(&regionFlag, "region", "", "")
			if err := testCmd.Flags().Set("region", tt.region); err != nil {
				t.Fatal(err)
			}
			err := validateRootArgs(testCmd, tt.args)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("validateRootArgs() error = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestRootDoesNotSavePreviousWhenOutputFails(t *testing.T) {
	resetRootFlags(t)
	configPath := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(configPath, []byte("[profile dev]\n[profile prod]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stateDir := t.TempDir()
	t.Setenv("AWS_CONFIG_FILE", configPath)
	t.Setenv("AWSCTX_STATE_DIR", stateDir)
	t.Setenv("AWS_PROFILE", "dev")

	wantErr := errors.New("write failed")
	var stderr bytes.Buffer
	testCmd := &cobra.Command{}
	testCmd.SetOut(errorWriter{err: wantErr})
	testCmd.SetErr(&stderr)
	err := rootCmd.RunE(testCmd, []string{"prod"})
	if !errors.Is(err, wantErr) {
		t.Fatalf("root RunE() error = %v, want %v", err, wantErr)
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr = %q, want empty", stderr.String())
	}
	if _, err := os.Stat(filepath.Join(stateDir, "previous")); !os.IsNotExist(err) {
		t.Fatalf("previous state exists after output failure: %v", err)
	}
}

func TestRootSwitchWithoutHome(t *testing.T) {
	resetRootFlags(t)
	t.Setenv("HOME", "")
	t.Setenv("AWSCTX_STATE_DIR", "")
	if _, err := os.UserHomeDir(); err == nil {
		t.Skip("platform can resolve a home directory without HOME")
	}

	dir := t.TempDir()
	t.Chdir(dir)
	configPath := filepath.Join(dir, "config")
	if err := os.WriteFile(configPath, []byte("[profile dev]\n[profile prod]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AWS_CONFIG_FILE", configPath)
	t.Setenv("AWS_PROFILE", "dev")

	var stdout, stderr bytes.Buffer
	testCmd := &cobra.Command{}
	testCmd.SetOut(&stdout)
	testCmd.SetErr(&stderr)
	t.Run("previous", func(t *testing.T) {
		err := rootCmd.RunE(testCmd, []string{"-"})
		if err == nil || !strings.Contains(err.Error(), "resolve previous profile directory") {
			t.Errorf("root RunE() error = %v, want a state directory error", err)
		}
		if got := stdout.String(); got != "" {
			t.Errorf("stdout = %q, want empty", got)
		}
	})
	stdout.Reset()
	stderr.Reset()
	t.Run("named profile", func(t *testing.T) {
		if err := rootCmd.RunE(testCmd, []string{"prod"}); err != nil {
			t.Fatalf("root RunE() error = %v", err)
		}
		if got, want := stdout.String(), "export AWS_PROFILE=prod\n"; got != want {
			t.Errorf("stdout = %q, want %q", got, want)
		}
		if got := stderr.String(); !strings.Contains(got, "warning: cannot save previous profile:") {
			t.Errorf("stderr = %q, want previous-profile warning", got)
		}
		if _, err := os.Stat(filepath.Join(dir, ".cache", "awsctx", "previous")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("previous state in the working directory: %v", err)
		}
	})
}

func TestUnsetSavesPreviousProfile(t *testing.T) {
	resetRootFlags(t)
	unsetFlag = true
	stateDir := t.TempDir()
	t.Setenv("AWSCTX_STATE_DIR", stateDir)
	t.Setenv("AWS_PROFILE", "dev")

	testCmd := &cobra.Command{}
	testCmd.SetOut(&bytes.Buffer{})
	testCmd.SetErr(&bytes.Buffer{})
	if err := rootCmd.RunE(testCmd, nil); err != nil {
		t.Fatal(err)
	}
	if previous, err := os.ReadFile(filepath.Join(stateDir, "previous")); err != nil || string(previous) != "dev" {
		t.Errorf("previous profile = %q, %v; want dev", previous, err)
	}
}

func TestUnsetReportsRemainingEnvironment(t *testing.T) {
	resetRootFlags(t)
	unsetFlag = true
	run := func() string {
		var stderr bytes.Buffer
		testCmd := &cobra.Command{}
		testCmd.SetOut(&bytes.Buffer{})
		testCmd.SetErr(&stderr)
		if err := rootCmd.RunE(testCmd, nil); err != nil {
			t.Fatal(err)
		}
		return stderr.String()
	}

	t.Setenv("AWS_DEFAULT_REGION", "us-west-2") // cleared, so not reported
	if got, want := run(), "Cleared AWS profile and region\n"; got != want {
		t.Errorf("stderr = %q, want %q", got, want)
	}
	t.Setenv("AWS_ACCESS_KEY_ID", "AKIAEXAMPLE")
	t.Setenv("AWS_DEFAULT_PROFILE", "dev")
	t.Setenv("AWS_REGION", "eu-west-1")
	want := "Cleared AWS profile and region\n" +
		"warning: still set and used by AWS tools: AWS_ACCESS_KEY_ID, AWS_DEFAULT_PROFILE, AWS_REGION\n"
	if got := run(); got != want {
		t.Errorf("stderr = %q, want %q", got, want)
	}
}

func TestRegionOnlyWarnsAboutAWSRegion(t *testing.T) {
	resetRootFlags(t)
	regionFlag = "us-east-1"
	t.Setenv("AWS_REGION", "eu-west-1")

	var stderr bytes.Buffer
	testCmd := &cobra.Command{}
	testCmd.SetOut(&bytes.Buffer{})
	testCmd.SetErr(&stderr)
	if err := rootCmd.RunE(testCmd, nil); err != nil {
		t.Fatal(err)
	}
	want := "Switched to region us-east-1\nwarning: AWS_REGION=eu-west-1 is set and overrides AWS_DEFAULT_REGION\n"
	if got := stderr.String(); got != want {
		t.Errorf("stderr = %q, want %q", got, want)
	}
}
