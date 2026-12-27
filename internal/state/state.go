package state

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ErrNoPrevious means no profile switch has been saved yet.
var ErrNoPrevious = errors.New("no previous profile")

func DefaultDir() (string, error) {
	if d := os.Getenv("AWSCTX_STATE_DIR"); d != "" {
		return d, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve previous profile directory: %w (set AWSCTX_STATE_DIR to override)", err)
	}
	if !filepath.IsAbs(home) {
		return "", fmt.Errorf("resolve previous profile directory: home %q is not absolute (set AWSCTX_STATE_DIR to override)", home)
	}
	return filepath.Join(home, ".cache", "awsctx"), nil
}

func previousPath(dir string) string {
	return filepath.Join(dir, "previous")
}

func SetPrevious(dir, profile string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// Replace only after the complete value is written, so readers never see a
	// truncated profile. CreateTemp uses 0600 and the same filesystem as previous.
	f, err := os.CreateTemp(dir, ".previous-*")
	if err != nil {
		return fmt.Errorf("create previous profile: %w", err)
	}
	defer os.Remove(f.Name())
	if _, err := f.WriteString(profile); err != nil {
		_ = f.Close()
		return fmt.Errorf("write previous profile: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close previous profile: %w", err)
	}
	if err := os.Rename(f.Name(), previousPath(dir)); err != nil {
		return fmt.Errorf("replace previous profile: %w", err)
	}
	return nil
}

func GetPrevious(dir string) (string, error) {
	b, err := os.ReadFile(previousPath(dir))
	if os.IsNotExist(err) {
		return "", fmt.Errorf("%w — switch profiles first", ErrNoPrevious)
	}
	if err != nil {
		return "", err
	}
	// Spaces can be part of a profile name, so return the value as saved.
	profile := string(b)
	if profile == "" {
		return "", errors.New("previous profile state is empty")
	}
	return profile, nil
}
