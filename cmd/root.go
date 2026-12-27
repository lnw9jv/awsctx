package cmd

import (
	"errors"
	"fmt"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"syscall"

	awscfg "github.com/lnw9jv/awsctx/internal/aws"
	"github.com/lnw9jv/awsctx/internal/picker"
	"github.com/spf13/cobra"
)

var (
	unsetFlag   bool
	currentFlag bool
	regionFlag  string
	profileFlag string
)

// regionPattern and allDigits match botocore's validate_region_name (RE2 has no lookahead).
var (
	regionPattern = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)
	allDigits     = regexp.MustCompile(`^[0-9]+$`)
)

var rootCmd = &cobra.Command{
	Use:   "awsctx [profile]",
	Short: "Switch AWS profiles",
	Long: "awsctx — switch AWS_PROFILE like kubectx.\n" +
		"Run 'awsctx shell-init zsh|bash|fish' to set up shell integration.\n" +
		"If a profile name matches a subcommand, use -p <name> even when other flags come first.",
	Args: validateRootArgs,
	PersistentPreRun: func(cmd *cobra.Command, args []string) {
		// Argument validation has passed. Execute reports runtime errors without usage.
		// A subcommand with its own PersistentPreRun replaces this hook: set the same flags there.
		cmd.SilenceErrors = true
		cmd.SilenceUsage = true
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		stdout := cmd.OutOrStdout()
		if unsetFlag {
			msg := statusMessage("", "", true) + remainingNote()
			if err := writeExports(stdout, "unset AWS_PROFILE\nunset AWS_DEFAULT_REGION\n"+previousExport("")+formatStatusLines(msg)); err != nil {
				return err
			}
			if !inShellWrapper() {
				savePreviousProfile(replacedProfile(""), cmd.ErrOrStderr())
				writeStatus(cmd.ErrOrStderr(), msg)
			}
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
			var err error
			if target, err = previousProfile(); err != nil {
				return err
			}
		}
		if target == "" && regionFlag != "" {
			msg := statusMessage("", regionFlag, false) + environmentNotes("", regionFlag)
			output, err := regionExport(regionFlag)
			if err != nil {
				return err
			}
			if err := writeExports(stdout, output+formatStatusLines(msg)); err != nil {
				return err
			}
			if !inShellWrapper() {
				writeStatus(cmd.ErrOrStderr(), msg)
			}
			return nil
		}
		if target != "" {
			return switchProfile(target, regionFlag, nil, stdout, cmd.ErrOrStderr())
		}
		profiles, err := awscfg.LoadProfiles(awscfg.ConfigPath(), awscfg.CredentialsPath())
		if err != nil {
			return err
		}
		selected, err := picker.Pick(profiles, os.Getenv("AWS_PROFILE"))
		if err != nil {
			return err
		}
		return switchProfile(selected, regionFlag, profiles, stdout, cmd.ErrOrStderr())
	},
	PostRun: func(cmd *cobra.Command, args []string) {
		// The shell wrapper runs "skills __update" itself once it has applied the switch.
		if !currentFlag && !inShellWrapper() {
			autoUpdateSkills(cmd.ErrOrStderr())
		}
	},
}

func validateRootArgs(cmd *cobra.Command, args []string) error {
	if err := cobra.MaximumNArgs(1)(cmd, args); err != nil {
		return err
	}
	hasProfile := cmd.Flags().Changed("profile")
	hasCurrent := currentFlag
	hasUnset := unsetFlag
	hasRegion := cmd.Flags().Changed("region")
	hasPositional := len(args) == 1

	if hasPositional && hasProfile {
		return fmt.Errorf("profile cannot be set by both argument and --profile")
	}
	if hasCurrent && (hasPositional || hasProfile || hasUnset || hasRegion) {
		return fmt.Errorf("--current cannot be combined with profile, --profile, --unset, or --region")
	}
	if hasUnset && (hasPositional || hasProfile || hasRegion) {
		return fmt.Errorf("--unset cannot be combined with profile, --profile, or --region")
	}
	// Report flag conflicts before value checks, so one fix is enough.
	if hasPositional && args[0] == "" {
		return fmt.Errorf("profile cannot be empty")
	}
	if hasProfile && profileFlag == "" {
		return fmt.Errorf("--profile cannot be empty")
	}
	if hasRegion && regionFlag == "" {
		return fmt.Errorf("--region cannot be empty")
	}
	if hasRegion && !regionPattern.MatchString(regionFlag) {
		return fmt.Errorf("invalid region %q: use letters, digits, and inner hyphens, up to 63 characters (e.g. us-east-1)", regionFlag)
	}
	if hasRegion && allDigits.MatchString(regionFlag) {
		return fmt.Errorf("invalid region %q: region cannot be all digits", regionFlag)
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
	if exported && inShellWrapper() {
		os.Exit(exitExported)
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
		profiles, err := awscfg.LoadProfiles(awscfg.ConfigPath(), awscfg.CredentialsPath())
		if err != nil {
			return nil, cobra.ShellCompDirectiveError
		}
		completions := []string{"-\tSwitch to previous profile"}
		for _, p := range profiles {
			// Cobra trims spaces and cuts at tabs, which could complete to a different profile.
			// "-" already means the previous profile.
			if p != "-" && strings.TrimSpace(p) == p && validateExportValue("profile", p) == nil {
				completions = append(completions, p+"\tAWS Profile")
			}
		}
		return completions, cobra.ShellCompDirectiveNoFileComp
	})
}
