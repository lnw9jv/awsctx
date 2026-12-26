package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	awscfg "github.com/lnw9jv/awsctx/internal/aws"
	"github.com/lnw9jv/awsctx/internal/state"
	"github.com/spf13/cobra"
)

// switchProfile writes the exports before saving the previous profile.
// A nil profiles slice loads the profile list from the AWS config.
func switchProfile(profile, region string, profiles []string, stdout, stderr io.Writer) error {
	output, err := profileExport(profile, profiles)
	if err != nil {
		return err
	}
	if region != "" {
		regionLine, err := regionExport(region)
		if err != nil {
			return err
		}
		output += regionLine
	}
	msg := statusMessage(profile, region, false) + environmentNotes(profile, region)
	output += previousExport(profile) + formatStatusLines(msg)
	if err := writeExports(stdout, output); err != nil {
		return err
	}
	if !inShellWrapper() {
		savePreviousProfile(replacedProfile(profile), stderr)
		writeStatus(stderr, msg)
	}
	return nil
}

func regionExport(region string) (string, error) {
	if err := validateExportValue("region", region); err != nil {
		return "", err
	}
	return "export AWS_DEFAULT_REGION=" + region + "\n", nil
}

func profileExport(profile string, profiles []string) (string, error) {
	if err := validateExportValue("profile", profile); err != nil {
		return "", err
	}
	if profiles == nil {
		var err error
		if profiles, err = awscfg.LoadProfiles(awscfg.ConfigPath(), awscfg.CredentialsPath()); err != nil {
			return "", err
		}
	}
	if !slices.Contains(profiles, profile) {
		paths := slices.DeleteFunc([]string{awscfg.ConfigPath(), awscfg.CredentialsPath()}, func(p string) bool { return p == "" })
		return "", fmt.Errorf("profile %q not found in %s", profile, strings.Join(paths, " or "))
	}
	return fmt.Sprintf("export AWS_PROFILE=%s\n", profile), nil
}

// replacedProfile returns the current profile when switching to next replaces it, or "".
func replacedProfile(next string) string {
	if current := os.Getenv("AWS_PROFILE"); current != next {
		return current
	}
	return ""
}

// previousExport lets each shell remember its own previous profile. The state file is
// shared by all shells and only serves shells that have not switched yet, so a first
// switch with nothing to remember exports an empty value to stop using the file.
func previousExport(next string) string {
	if !inShellWrapper() {
		return ""
	}
	previous := replacedProfile(next)
	if _, switched := os.LookupEnv("AWSCTX_PREVIOUS"); previous == "" && switched {
		return "" // keep the remembered profile
	}
	if validateExportValue("previous profile", previous) != nil {
		previous = ""
	}
	return "export AWSCTX_PREVIOUS=" + previous + "\n"
}

func previousProfile() (string, error) {
	if previous, switched := os.LookupEnv("AWSCTX_PREVIOUS"); switched {
		if previous == "" {
			return "", errors.New("no previous profile in this shell — switch profiles first")
		}
		return previous, nil
	}
	dir, err := state.DefaultDir()
	if err != nil {
		return "", err
	}
	return state.GetPrevious(dir)
}

// savePreviousCmd lets the shell wrappers persist the fallback previous profile
// only after applying the environment changes succeeds.
var savePreviousCmd = &cobra.Command{
	Use:    "__save-previous <profile>",
	Hidden: true,
	Args:   cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		savePreviousProfile(args[0], cmd.ErrOrStderr())
	},
}

func savePreviousProfile(previous string, stderr io.Writer) {
	if previous == "" {
		return
	}

	dir, err := state.DefaultDir()
	if err == nil {
		err = state.SetPrevious(dir, previous)
	}
	if err != nil {
		writeStatus(stderr, fmt.Sprintf("warning: cannot save previous profile: %v\n", err))
	}
}

func init() {
	rootCmd.AddCommand(savePreviousCmd)
}
