package skills

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"
)

type config struct {
	Skills *skillsConfig `json:"skills,omitzero"`
}

type skillsConfig struct {
	AutoUpdate []string `json:"auto_update,omitzero"`
}

// ConfigPath returns the settings file. As in the XDG specification, a relative
// XDG_CONFIG_HOME is ignored.
func ConfigPath() (string, error) {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(dir) {
		home, err := Home()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "awsctx", "config.json"), nil
}

// isMissing also covers a parent that is a file, where no config can exist.
func isMissing(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

// checkSymlinks returns an error if a missing path is behind a symlink without a target:
// its settings are unknown, not absent.
func checkSymlinks(path string) error {
	for ; ; path = filepath.Dir(path) {
		if _, err := os.Lstat(path); err != nil {
			continue // ends at the root directory at the latest
		}
		if _, err := os.Stat(path); err != nil {
			return fmt.Errorf("read awsctx config: symlink without a target: %w", err)
		}
		return nil
	}
}

// AutoUpdate returns the locations with automatic updates enabled. A missing file means none.
func AutoUpdate(path string) ([]string, error) {
	info, err := os.Stat(path)
	if isMissing(err) {
		return nil, checkSymlinks(path)
	}
	if err != nil {
		return nil, fmt.Errorf("read awsctx config: %w", err)
	}
	// Opening a pipe would block the profile switch that triggered this read.
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("invalid awsctx config %s: not a regular file", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read awsctx config: %w", err)
	}
	var c config
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("invalid awsctx config %s: %w", path, err)
	}
	// Unmarshal ignores unknown and repeated keys and null. Saving would drop them, so
	// accept only what encodes back to the same JSON.
	var compact bytes.Buffer
	_ = json.Compact(&compact, data) // Unmarshal has checked the syntax
	if encoded, err := json.Marshal(c); err != nil || !bytes.Equal(encoded, compact.Bytes()) {
		return nil, fmt.Errorf("invalid awsctx config %s: unknown, repeated or null settings", path)
	}
	if c.Skills == nil {
		return nil, nil
	}
	var locations []string
	for _, agent := range c.Skills.AutoUpdate {
		location := Location(agent)
		if location == "" {
			return nil, fmt.Errorf("invalid awsctx config %s: unsupported agent %q", path, agent)
		}
		locations = append(locations, location)
	}
	slices.Sort(locations)
	return slices.Compact(locations), nil
}

// SetAutoUpdate enables or disables automatic updates for the agents' locations.
// It leaves an invalid file alone and does not create one just to disable updates.
func SetAutoUpdate(path string, agents []string, enable bool) error {
	dir := filepath.Dir(path)
	if enable {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("save awsctx config: %w", err)
		}
	} else if _, err := os.Stat(path); isMissing(err) {
		return checkSymlinks(path)
	}
	// Saving replaces config.json, so lock a separate file. NFS on Linux needs it open for writing.
	lock, err := os.OpenFile(filepath.Join(dir, "config.lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return fmt.Errorf("lock awsctx config: %w", err)
	}
	defer lock.Close() // also releases the lock
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return fmt.Errorf("lock awsctx config: %w", err)
	}

	old, err := AutoUpdate(path)
	if err != nil {
		return err
	}
	locations := slices.Clone(old)
	for _, agent := range agents {
		location := Location(agent)
		locations = slices.DeleteFunc(locations, func(l string) bool { return l == location })
		if enable {
			locations = append(locations, location)
		}
	}
	slices.Sort(locations)
	if slices.Equal(old, locations) {
		return nil
	}
	data, err := json.MarshalIndent(config{&skillsConfig{locations}}, "", "  ")
	if err != nil {
		return fmt.Errorf("save awsctx config: %w", err)
	}
	if err := writeFile(path, append(data, '\n')); err != nil {
		return fmt.Errorf("save awsctx config: %w", err)
	}
	return nil
}

func writeFile(path string, data []byte) error {
	// Keep a config symlinked from a dotfiles directory.
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".config-*") // mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(data)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
