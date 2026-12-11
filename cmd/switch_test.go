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
