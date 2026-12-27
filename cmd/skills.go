package cmd

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/lnw9jv/awsctx/internal/skills"
	"github.com/spf13/cobra"
)

// bundledSkill is the SKILL.md embedded in the binary.
var bundledSkill string

// RegisterSkills makes the skill embedded in the CLI available offline.
func RegisterSkills(skill string) {
	bundledSkill = skill
	skillsCmd := &cobra.Command{
		Use:   "skills",
		Short: "Manage the awsctx agent skill",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmd.Help()
		},
	}
	skillsCmd.AddCommand(skillsInstallCmd(), skillsStatusCmd(), skillsUpdateCmd())
	// Not a top-level command: that would hide a profile of the same name.
	skillsCmd.AddCommand(&cobra.Command{
		Use:    "__update",
		Hidden: true,
		Args:   cobra.NoArgs,
		Run: func(cmd *cobra.Command, args []string) {
			autoUpdateSkills(cmd.ErrOrStderr())
		},
	})
	rootCmd.AddCommand(skillsCmd)
}

func addAgentFlag(cmd *cobra.Command, agent *string) {
	cmd.Flags().StringVar(agent, "agent", "codex", "Target agent ("+strings.Join(skills.Agents(), ", ")+")")
	_ = cmd.RegisterFlagCompletionFunc("agent", cobra.FixedCompletions(
		skills.Agents(), cobra.ShellCompDirectiveNoFileComp,
	))
}

// agentHome checks the agent and returns the home directory.
func agentHome(agent string) (string, error) {
	if skills.Location(agent) == "" {
		return "", fmt.Errorf("unsupported agent %q (choose from %s)", agent, strings.Join(skills.Agents(), ", "))
	}
	return skills.Home()
}

func skillsInstallCmd() *cobra.Command {
	var agent string
	cmd := &cobra.Command{
		Use:   "install",
		Short: "Install the bundled skill for the current user",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			home, err := agentHome(agent)
			if err != nil {
				return err
			}
			if err := skills.Install(home, agent, bundledSkill); err != nil {
				return fmt.Errorf("install %s skill: %w", agent, err)
			}
			return writeOutput(cmd.OutOrStdout(), filepath.Join(home, skills.Path(agent))+"\n")
		},
	}
	addAgentFlag(cmd, &agent)
	return cmd
}

func skillsStatusCmd() *cobra.Command {
	var agent string
	var all bool
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Compare installed skills with the bundled one",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			home, err := agentHome(agent)
			if err != nil {
				return err
			}
			enabled, configErr := autoUpdateLocations()
			errs := []error{configErr}
			check := func(agent string) (skills.Status, string) {
				status, err := skills.Inspect(home, agent, bundledSkill)
				if err != nil {
					errs = append(errs, fmt.Errorf("check %s skill: %w", agent, err))
				}
				auto := "Disabled"
				switch {
				case configErr != nil:
					auto = "Unknown"
				case slices.Contains(enabled, skills.Location(agent)):
					auto = "Enabled"
				case status == skills.NotInstalled:
					auto = "-"
				}
				return status, auto
			}

			var output strings.Builder
			if all {
				table := tabwriter.NewWriter(&output, 0, 0, 4, ' ', 0)
				fmt.Fprintln(table, "AGENT\tSTATUS\tAUTO-UPDATE")
				// Check a shared skill once, so its error is reported once.
				rows := map[string]string{}
				for _, agent := range skills.Locations() {
					status, auto := check(agent)
					rows[agent] = fmt.Sprintf("%s\t%s", status, auto)
				}
				for _, agent := range skills.Agents() {
					fmt.Fprintf(table, "%s\t%s\n", agent, rows[skills.Location(agent)])
				}
				_ = table.Flush() // strings.Builder never fails
			} else {
				status, auto := check(agent)
				fmt.Fprintf(&output, "Agent:        %s\nPath:         %s\nStatus:       %s\nAuto-update:  %s\n", agent, homePath(agent), status, auto)
			}
			if err := writeOutput(cmd.OutOrStdout(), output.String()); err != nil {
				return err
			}
			return errors.Join(errs...)
		},
	}
	addAgentFlag(cmd, &agent)
	cmd.Flags().BoolVar(&all, "all", false, "Check every supported agent")
	cmd.MarkFlagsMutuallyExclusive("all", "agent")
	return cmd
}

func skillsUpdateCmd() *cobra.Command {
	var agent string
	var all, force, auto bool
	cmd := &cobra.Command{
		Use:   "update",
		Short: "Update installed skills to the bundled version",
		Long: "Update installed skills to the version bundled with this binary.\n" +
			"With --auto, later profile and region switches also update the skill after awsctx is upgraded.\n" +
			"Skills with local modifications are never updated without --force.",
		Example: "  awsctx skills update --all\n" +
			"  awsctx skills update --auto --agent claude-code\n" +
			"  awsctx skills update --auto=false",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			home, err := agentHome(agent)
			if err != nil {
				return err
			}
			agents := []string{agent}
			if all {
				agents = skills.Locations()
			}
			stdout := cmd.OutOrStdout()
			if cmd.Flags().Changed("auto") && !auto {
				if err := setAutoUpdate(agents, false); err != nil {
					return err
				}
				return writeOutput(stdout, "Auto-update disabled for "+strings.Join(agents, ", ")+"\n")
			}

			var output string
			var current []string
			var updateErr error
			if all {
				output, current, updateErr = updateAllSkills(home)
			} else {
				if output, err = updateSkill(home, agent, force); err != nil {
					return err
				}
				current = agents
			}
			// Enable only skills that are now current, so a refused one does not warn on every switch.
			if auto && len(current) > 0 {
				if err := setAutoUpdate(current, true); err != nil {
					updateErr = errors.Join(updateErr, err)
				} else {
					output = "Auto-update enabled for " + strings.Join(current, ", ") + "\n" + output
				}
			}
			if err := writeOutput(stdout, output); err != nil {
				return err
			}
			return updateErr
		},
	}
	addAgentFlag(cmd, &agent)
	cmd.Flags().BoolVar(&all, "all", false, "Update every installed skill")
	cmd.Flags().BoolVar(&force, "force", false, "Overwrite local modifications")
	cmd.Flags().BoolVar(&auto, "auto", false, "Enable automatic updates, or disable them with --auto=false")
	cmd.MarkFlagsMutuallyExclusive("all", "agent")
	cmd.MarkFlagsMutuallyExclusive("all", "force")
	cmd.MarkFlagsMutuallyExclusive("auto", "force")
	return cmd
}

func updateSkill(home, agent string, force bool) (string, error) {
	status, err := skills.Update(home, agent, bundledSkill, force)
	switch {
	case errors.Is(err, skills.ErrNotInstalled):
		return "", fmt.Errorf("%w, run 'awsctx skills install --agent %s'", err, agent)
	case errors.Is(err, skills.ErrModified):
		return "", fmt.Errorf("%w, run 'awsctx skills update --agent %s --force' to overwrite it", err, agent)
	case err != nil:
		return "", fmt.Errorf("update %s skill: %w", agent, err)
	case status == skills.UpToDate:
		return fmt.Sprintf("awsctx skill for %s is already up to date\n", agent), nil
	}
	return fmt.Sprintf("Updated awsctx skill for %s\n%s\n", agent, homePath(agent)), nil
}

// updateAllSkills updates each installed skill once and returns the report and the
// locations that are now current.
func updateAllSkills(home string) (string, []string, error) {
	var rows string
	var current []string
	var updated, skipped, failed int
	for _, agent := range skills.Locations() {
		status, err := skills.Update(home, agent, bundledSkill, false)
		switch {
		case errors.Is(err, skills.ErrNotInstalled):
			continue
		case errors.Is(err, skills.ErrModified):
			skipped++
			rows += "[SKIPPED]  " + homePath(agent) + " (modified)\n"
			continue
		case err != nil:
			failed++
			rows += fmt.Sprintf("[FAILED]   %s (%v)\n", homePath(agent), err)
			continue
		case status == skills.UpToDate:
			rows += "[CURRENT]  " + homePath(agent) + "\n"
		default:
			updated++
			rows += "[UPDATED]  " + homePath(agent) + "\n"
		}
		current = append(current, agent)
	}
	if rows == "" {
		return "No installed awsctx skills found, run 'awsctx skills install'\n", nil, nil
	}
	rows += fmt.Sprintf("\n%d updated, %d current, %d skipped, %d failed\n", updated, len(current)-updated, skipped, failed)
	if skipped+failed > 0 {
		return rows, current, errors.New("some skills were not updated")
	}
	return rows, current, nil
}

func homePath(agent string) string { return "~/" + skills.Path(agent) }

func autoUpdateLocations() ([]string, error) {
	path, err := skills.ConfigPath()
	if err != nil {
		return nil, err
	}
	return skills.AutoUpdate(path)
}

func setAutoUpdate(agents []string, enable bool) error {
	path, err := skills.ConfigPath()
	if err != nil {
		return err
	}
	return skills.SetAutoUpdate(path, agents, enable)
}

// autoUpdateSkills runs after a successful switch. Problems are only warnings, and
// successful updates are silent.
func autoUpdateSkills(stderr io.Writer) {
	path, err := skills.ConfigPath()
	if err != nil {
		return // no place to have enabled it
	}
	var notes string
	enabled, err := skills.AutoUpdate(path)
	if err != nil {
		notes = fmt.Sprintf("warning: skill auto-update skipped: %v\n", err)
	}
	if len(enabled) > 0 {
		home, err := skills.Home()
		if err != nil {
			notes = fmt.Sprintf("warning: skill auto-update skipped: %v\n", err)
			enabled = nil
		}
		for _, agent := range enabled {
			if _, err := skills.Update(home, agent, bundledSkill, false); err != nil && !errors.Is(err, skills.ErrNotInstalled) {
				notes += fmt.Sprintf("warning: %s skill not updated: %v, run 'awsctx skills status --agent %s'\n", agent, err, agent)
			}
		}
	}
	writeStatus(stderr, notes)
}
