package cmd

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"
)

// RegisterSkills makes the skill embedded in the CLI available offline.
func RegisterSkills(skill string) {
	dirs := map[string]string{
		"antigravity":    ".gemini/config",
		"claude-code":    ".claude",
		"cline":          ".agents",
		"codex":          ".agents",
		"continue":       ".continue",
		"cursor":         ".agents",
		"gemini-cli":     ".agents",
		"github-copilot": ".agents",
		"kiro-cli":       ".agents",
		"opencode":       ".agents",
		"roo":            ".agents",
		"windsurf":       ".agents",
	}
	agents := slices.Sorted(maps.Keys(dirs))
	choices := strings.Join(agents, ", ")
	var agent string
	skills := &cobra.Command{
		Use:   "skills",
		Short: "Manage the awsctx agent skill",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmd.Help()
		},
	}
	install := &cobra.Command{
		Use:   "install",
		Short: "Install the bundled skill for the current user",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, ok := dirs[agent]
			if !ok {
				return fmt.Errorf("unsupported agent %q (choose from %s)", agent, choices)
			}
			home, err := os.UserHomeDir()
			if err != nil {
				return fmt.Errorf("resolve home directory: %w", err)
			}
			if !filepath.IsAbs(home) {
				return errors.New("home directory must be absolute")
			}
			path := filepath.Join(dir, "skills", "awsctx", "SKILL.md")
			if err := installSkill(home, path, skill); err != nil {
				return fmt.Errorf("install %s skill: %w", agent, err)
			}
			return writeOutput(cmd.OutOrStdout(), filepath.Join(home, path)+"\n")
		},
	}
	install.Flags().StringVar(&agent, "agent", "codex", "Target agent ("+choices+")")
	_ = install.RegisterFlagCompletionFunc("agent", cobra.FixedCompletions(
		agents, cobra.ShellCompDirectiveNoFileComp,
	))
	skills.AddCommand(install)
	rootCmd.AddCommand(skills)
}

func installSkill(home, path, skill string) error {
	root, err := os.OpenRoot(home)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := root.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, os.ErrExist) {
		info, err := root.Lstat(path)
		if err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			data, err := root.ReadFile(path)
			if err != nil {
				return err
			}
			if string(data) == skill {
				return nil
			}
		}
		return fmt.Errorf("%s already exists, move it aside before installing", path)
	}
	if err != nil {
		return err
	}
	_, writeErr := f.WriteString(skill)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		_ = root.Remove(path)
		return err
	}
	return nil
}
