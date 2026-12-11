package cmd

import (
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	awscfg "github.com/lnw9jv/awsctx/internal/aws"
	"github.com/lnw9jv/awsctx/internal/picker"
	"github.com/lnw9jv/awsctx/internal/state"
	"github.com/spf13/cobra"
)

var (
	unsetFlag   bool
	currentFlag bool
	regionFlag  string
	profileFlag string
)

var rootCmd = &cobra.Command{
	Use:   "awsctx [profile]",
	Short: "Switch AWS profiles",
	Long:  "awsctx — switch AWS_PROFILE like kubectx.\nRun 'awsctx shell-init zsh|bash|fish' to set up shell integration.",
	Args:  validateRootArgs,
	PersistentPreRun: func(cmd *cobra.Command, args []string) {
		// Argument validation has passed. Execute reports runtime errors without usage.
		// A subcommand with its own PersistentPreRun replaces this hook: set the same flags there.
		cmd.SilenceErrors = true
		cmd.SilenceUsage = true
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		stdout := cmd.OutOrStdout()
		if unsetFlag {
			if err := writeOutput(stdout, "unset AWS_PROFILE\nunset AWS_DEFAULT_REGION\n"); err != nil {
				return err
			}
			writeStatus(cmd.ErrOrStderr(), statusMessage("", "", true))
			return nil
		}
		if currentFlag {
			profile := os.Getenv("AWS_PROFILE")
			if profile == "" {
				profile = "none"
			}
			return writeOutput(stdout, profile+"\n")
		}
		target := profileFlag
		if len(args) == 1 {
			target = args[0]
		}
		if target == "-" {
			dir, err := state.DefaultDir()
			if err != nil {
				return err
			}
			prev, err := state.GetPrevious(dir)
			if err != nil {
				return err
			}
			target = prev
		}
		if target == "" && regionFlag != "" {
			output, err := regionExport(regionFlag)
			if err != nil {
				return err
			}
			if err := writeOutput(stdout, output); err != nil {
				return err
			}
			writeStatus(cmd.ErrOrStderr(), statusMessage("", regionFlag, false))
			return nil
		}
		if target != "" {
			return switchProfile(target, regionFlag, nil, stdout, cmd.ErrOrStderr())
		}
		profiles, err := awscfg.LoadProfiles(awscfg.ConfigPath())
		if err != nil {
			return err
		}
		selected, err := picker.Pick(profiles, os.Getenv("AWS_PROFILE"))
		if err != nil {
			return err
		}
		return switchProfile(selected, regionFlag, profiles, stdout, cmd.ErrOrStderr())
	},
}

func validateRootArgs(cmd *cobra.Command, args []string) error {
	if err := cobra.MaximumNArgs(1)(cmd, args); err != nil {
		return err
	}
	if len(args) == 1 && args[0] == "" {
		return fmt.Errorf("profile cannot be empty")
	}

	hasProfile := cmd.Flags().Changed("profile")
	hasCurrent := currentFlag
	hasUnset := unsetFlag
	hasRegion := cmd.Flags().Changed("region")
	hasPositional := len(args) == 1

	if hasProfile && profileFlag == "" {
		return fmt.Errorf("--profile cannot be empty")
	}
	if hasRegion && regionFlag == "" {
		return fmt.Errorf("--region cannot be empty")
	}
	if hasRegion {
		if err := validateExportValue("region", regionFlag); err != nil {
			return err
		}
	}
	if hasPositional && hasProfile {
		return fmt.Errorf("profile cannot be set by both argument and --profile")
	}
	if hasCurrent && (hasPositional || hasProfile || hasUnset || hasRegion) {
		return fmt.Errorf("--current cannot be combined with profile, --profile, --unset, or --region")
	}
	if hasUnset && (hasPositional || hasProfile || hasRegion) {
		return fmt.Errorf("--unset cannot be combined with profile, --profile, or --region")
	}
	return nil
}

func Execute(version string) {
	// Handle closed output pipes as write errors, including during Cobra error reporting.
	signal.Ignore(syscall.SIGPIPE)
	rootCmd.Version = version
	if cmd, err := rootCmd.ExecuteC(); err != nil {
		// Cobra has already reported errors raised before PersistentPreRun.
		if cmd.SilenceErrors && !errors.Is(err, syscall.EPIPE) {
			writeStatus(cmd.ErrOrStderr(), "Error: "+err.Error()+"\n")
		}
		os.Exit(1)
	}
}

func init() {
	rootCmd.Flags().BoolVarP(&unsetFlag, "unset", "u", false, "Unset AWS_PROFILE and AWS_DEFAULT_REGION")
	rootCmd.Flags().BoolVarP(&currentFlag, "current", "c", false, "Print current AWS profile")
	rootCmd.Flags().StringVarP(&regionFlag, "region", "r", "", "Set AWS_DEFAULT_REGION")
	rootCmd.Flags().StringVarP(&profileFlag, "profile", "p", "", "AWS profile to switch to")
	_ = rootCmd.RegisterFlagCompletionFunc("region", func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		return AWSRegions, cobra.ShellCompDirectiveNoFileComp
	})
	_ = rootCmd.RegisterFlagCompletionFunc("profile", func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		profiles, err := awscfg.LoadProfiles(awscfg.ConfigPath())
		if err != nil {
			return nil, cobra.ShellCompDirectiveError
		}
		completions := []string{"-\tSwitch to previous profile"}
		for _, p := range profiles {
			completions = append(completions, p+"\tAWS Profile")
		}
		return completions, cobra.ShellCompDirectiveNoFileComp
	})
}
