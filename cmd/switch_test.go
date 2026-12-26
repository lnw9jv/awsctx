package cmd

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSwitchProfileWithRegion(t *testing.T) {
	t.Setenv("AWS_PROFILE", "dev")
	t.Setenv("AWSCTX_STATE_DIR", t.TempDir())

	var stdout, stderr bytes.Buffer
	if err := switchProfile("prod", "us-east-1", []string{"dev", "prod"}, &stdout, &stderr); err != nil {
		t.Fatalf("switchProfile() error = %v", err)
	}
	if got, want := stdout.String(), "export AWS_PROFILE=prod\nexport AWS_DEFAULT_REGION=us-east-1\n"; got != want {
		t.Errorf("stdout = %q, want %q", got, want)
	}
	if got, want := stderr.String(), "Switched to profile prod and region us-east-1\n"; got != want {
		t.Errorf("stderr = %q, want %q", got, want)
	}
}

func TestSwitchProfileIgnoresStatusWriteError(t *testing.T) {
	t.Setenv("AWS_PROFILE", "dev")
	stateDir := t.TempDir()
	t.Setenv("AWSCTX_STATE_DIR", stateDir)
	var stdout bytes.Buffer
	stderr := errorWriter{err: errors.New("stderr write failed")}
	if err := switchProfile("prod", "", []string{"prod"}, &stdout, stderr); err != nil {
		t.Fatalf("switchProfile() error = %v", err)
	}
	if got, want := stdout.String(), "export AWS_PROFILE=prod\n"; got != want {
		t.Errorf("stdout = %q, want %q", got, want)
	}
	if previous, err := os.ReadFile(filepath.Join(stateDir, "previous")); err != nil || string(previous) != "dev" {
		t.Errorf("previous profile = %q, %v; want dev", previous, err)
	}
}

func TestSwitchProfileWarnsWhenPreviousCannotBeSaved(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "state-parent")
	if err := os.WriteFile(blocker, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AWSCTX_STATE_DIR", filepath.Join(blocker, "awsctx"))
	t.Setenv("AWS_PROFILE", "dev")

	var stdout, stderr bytes.Buffer
	err := switchProfile("prod", "", []string{"dev", "prod"}, &stdout, &stderr)
	if err != nil {
		t.Fatalf("switchProfile() error = %v", err)
	}
	if got, want := stdout.String(), "export AWS_PROFILE=prod\n"; got != want {
		t.Errorf("stdout = %q, want %q", got, want)
	}
	if got := stderr.String(); !strings.Contains(got, "warning: cannot save previous profile:") {
		t.Errorf("stderr = %q, want previous-profile warning", got)
	}
}

func TestSwitchProfileRejectsUnsafeValue(t *testing.T) {
	profile := "dev\nunset AWS_PROFILE"
	var stdout, stderr bytes.Buffer
	err := switchProfile(profile, "", []string{profile}, &stdout, &stderr)
	if err == nil {
		t.Fatal("switchProfile() error = nil, want unsafe-value error")
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want empty", stdout.String())
	}
}

func TestSwitchProfileRejectsUnsafeRegion(t *testing.T) {
	stateDir := t.TempDir()
	t.Setenv("AWSCTX_STATE_DIR", stateDir)
	t.Setenv("AWS_PROFILE", "dev")

	var stdout, stderr bytes.Buffer
	err := switchProfile("prod", "us-east-1\nunset AWS_PROFILE", []string{"prod"}, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "region contains control characters") {
		t.Fatalf("switchProfile() error = %v, want unsafe region error", err)
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want empty", stdout.String())
	}
	if _, err := os.Stat(filepath.Join(stateDir, "previous")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("previous state exists after region validation failed: %v", err)
	}
}

func TestSwitchProfilePropagatesOutputError(t *testing.T) {
	stateDir := t.TempDir()
	t.Setenv("AWSCTX_STATE_DIR", stateDir)
	t.Setenv("AWS_PROFILE", "dev")
	wantErr := errors.New("write failed")
	var stderr bytes.Buffer
	err := switchProfile("prod", "", []string{"prod"}, errorWriter{err: wantErr}, &stderr)
	if !errors.Is(err, wantErr) {
		t.Fatalf("switchProfile() error = %v, want %v", err, wantErr)
	}
	if _, err := os.Stat(filepath.Join(stateDir, "previous")); !os.IsNotExist(err) {
		t.Fatalf("previous state exists after output failure: %v", err)
	}
}

func TestSwitchProfileReportsOverridingEnvironment(t *testing.T) {
	const keyWarning = "warning: AWS_ACCESS_KEY_ID is set and overrides AWS_PROFILE\n"
	tests := []struct {
		name   string
		region string
		env    map[string]string
		want   string
	}{
		{name: "clean", want: "Switched to profile prod\n"},
		{name: "access key", env: map[string]string{"AWS_ACCESS_KEY_ID": "AKIAEXAMPLE"},
			want: "Switched to profile prod\n" + keyWarning},
		{name: "other default profile", env: map[string]string{"AWS_DEFAULT_PROFILE": "dev"},
			want: "Switched to profile prod\nwarning: AWS_DEFAULT_PROFILE=dev is set and some AWS SDKs prefer it over AWS_PROFILE\n"},
		{name: "same default profile", env: map[string]string{"AWS_DEFAULT_PROFILE": "prod"},
			want: "Switched to profile prod\n"},
		{name: "kept default region", env: map[string]string{"AWS_DEFAULT_REGION": "us-west-2"},
			want: "Switched to profile prod\nKeeping region us-west-2 from AWS_DEFAULT_REGION\n"},
		{name: "AWS_REGION wins over default region", env: map[string]string{"AWS_REGION": "eu-west-1", "AWS_DEFAULT_REGION": "us-west-2"},
			want: "Switched to profile prod\nKeeping region eu-west-1 from AWS_REGION\n"},
		{name: "new region replaces default region", region: "us-east-1", env: map[string]string{"AWS_DEFAULT_REGION": "us-west-2"},
			want: "Switched to profile prod and region us-east-1\n"},
		{name: "new region hidden by AWS_REGION", region: "us-east-1", env: map[string]string{"AWS_REGION": "eu-west-1"},
			want: "Switched to profile prod and region us-east-1\nwarning: AWS_REGION=eu-west-1 is set and overrides AWS_DEFAULT_REGION\n"},
		{name: "new region equals AWS_REGION", region: "us-east-1", env: map[string]string{"AWS_REGION": "us-east-1"},
			want: "Switched to profile prod and region us-east-1\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for name, value := range tt.env {
				t.Setenv(name, value)
			}
			var stdout, stderr bytes.Buffer
			if err := switchProfile("prod", tt.region, []string{"prod"}, &stdout, &stderr); err != nil {
				t.Fatal(err)
			}
			if got := stderr.String(); got != tt.want {
				t.Errorf("stderr = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSwitchProfileNotFoundNamesSearchedFiles(t *testing.T) {
	credentials := filepath.Join(t.TempDir(), "credentials")
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", credentials)
	for _, tt := range []struct{ name, home, config, want string }{
		{"both files", "/home/me", "/aws/config", `profile "nosuch" not found in /aws/config or ` + credentials},
		{"no config path", "", "", `profile "nosuch" not found in ` + credentials},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("HOME", tt.home)
			t.Setenv("AWS_CONFIG_FILE", tt.config)
			err := switchProfile("nosuch", "", []string{"dev"}, &bytes.Buffer{}, &bytes.Buffer{})
			if err == nil || err.Error() != tt.want {
				t.Errorf("switchProfile() error = %v, want %s", err, tt.want)
			}
		})
	}
}

func TestPreviousExportNeverKeepsStaleValue(t *testing.T) {
	// A current profile that cannot be exported must not leave an older one in place.
	t.Setenv("AWSCTX_SHELL", "1")
	t.Setenv("AWSCTX_PREVIOUS", "older")
	t.Setenv("AWS_PROFILE", "bad\nname")
	if got, want := previousExport("prod"), "export AWSCTX_PREVIOUS=\n"; got != want {
		t.Errorf("previousExport() = %q, want %q", got, want)
	}
}

func TestSwitchProfileDefersSavingPreviousForWrapper(t *testing.T) {
	stateDir := t.TempDir()
	t.Setenv("AWSCTX_STATE_DIR", stateDir)
	t.Setenv("AWSCTX_SHELL", "1")
	t.Setenv("AWS_PROFILE", "dev")

	var stdout, stderr bytes.Buffer
	if err := switchProfile("prod", "", []string{"dev", "prod"}, &stdout, &stderr); err != nil {
		t.Fatalf("switchProfile() error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(stateDir, "previous")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("previous state was written before wrapper applied exports: %v", err)
	}
	if got, want := stdout.String(), "export AWS_PROFILE=prod\nexport AWSCTX_PREVIOUS=dev\nstatus Switched to profile prod\n"; got != want {
		t.Errorf("stdout = %q, want %q", got, want)
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr = %q, want empty until wrapper applies exports", stderr.String())
	}
}
