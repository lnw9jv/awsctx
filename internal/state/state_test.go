package state_test

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/lnw9jv/awsctx/internal/state"
)

func TestDefaultDirWithoutHome(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("AWSCTX_STATE_DIR", "")
	if _, err := os.UserHomeDir(); err == nil {
		t.Skip("platform can resolve a home directory without HOME")
	}

	if dir, err := state.DefaultDir(); dir != "" || err == nil {
		t.Fatalf("DefaultDir() = %q, %v; want no directory and an error", dir, err)
	}

	stateDir := t.TempDir()
	t.Setenv("AWSCTX_STATE_DIR", stateDir)
	if dir, err := state.DefaultDir(); dir != stateDir || err != nil {
		t.Fatalf("DefaultDir() = %q, %v; want %q, nil", dir, err, stateDir)
	}
}

func TestDefaultDirWithRelativeHome(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not resolve home from HOME")
	}
	t.Setenv("HOME", ".")
	t.Setenv("AWSCTX_STATE_DIR", "")
	if dir, err := state.DefaultDir(); dir != "" || err == nil || !strings.Contains(err.Error(), "not absolute") {
		t.Errorf("DefaultDir() = %q, %v; want no directory and a relative home error", dir, err)
	}

	t.Setenv("AWSCTX_STATE_DIR", "state")
	if dir, err := state.DefaultDir(); dir != "state" || err != nil {
		t.Errorf("DefaultDir() = %q, %v; want state, nil", dir, err)
	}
}

func TestPreviousReplacementKeepsOpenReadersIntact(t *testing.T) {
	dir := t.TempDir()
	if err := state.SetPrevious(dir, "development"); err != nil {
		t.Fatal(err)
	}
	reader, err := os.Open(filepath.Join(dir, "previous"))
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if err := state.SetPrevious(dir, "prod"); err != nil {
		t.Fatal(err)
	}
	old, err := io.ReadAll(reader)
	if err != nil || string(old) != "development" {
		t.Fatalf("existing reader = %q, %v; want development", old, err)
	}
	if got, err := state.GetPrevious(dir); err != nil || got != "prod" {
		t.Fatalf("new reader = %q, %v; want prod", got, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("state directory = %v, %v; want only previous", entries, err)
	}
}

func TestPreviousFailedReplacementCleansTemporaryFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "previous")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := state.SetPrevious(dir, "prod"); err == nil {
		t.Fatal("expected error replacing a directory")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || !entries[0].IsDir() {
		t.Fatalf("state directory = %v, %v; want original directory only", entries, err)
	}
}

func TestPreviousRoundtrip(t *testing.T) {
	// " dev " and "dev" are different AWS profiles, and [   ] in the credentials file is one too.
	for _, profile := range []string{"dev", " dev ", "   "} {
		dir := t.TempDir()
		if err := state.SetPrevious(dir, profile); err != nil {
			t.Fatal(err)
		}
		prev, err := state.GetPrevious(dir)
		if err != nil {
			t.Fatal(err)
		}
		if prev != profile {
			t.Errorf("GetPrevious() = %q, want %q", prev, profile)
		}
	}
}

func TestPreviousNotExist(t *testing.T) {
	_, err := state.GetPrevious(t.TempDir())
	if err == nil {
		t.Fatal("expected error when no previous profile")
	}
}

func TestPreviousEmpty(t *testing.T) {
	dir := t.TempDir()
	if err := state.SetPrevious(dir, ""); err != nil {
		t.Fatal(err)
	}

	_, err := state.GetPrevious(dir)
	if err == nil {
		t.Fatal("GetPrevious() error = nil, want empty-state error")
	}
	if !strings.Contains(err.Error(), "previous profile state is empty") {
		t.Errorf("GetPrevious() error = %q, want empty-state error", err)
	}
}
