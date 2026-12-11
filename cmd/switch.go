package cmd

import (
	"fmt"
	"io"
	"os"
	"slices"

	awscfg "github.com/lnw9jv/awsctx/internal/aws"
	"github.com/lnw9jv/awsctx/internal/state"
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
	if err := writeOutput(stdout, output); err != nil {
		return err
	}
	savePreviousProfile(profile, stderr)
	writeStatus(stderr, statusMessage(profile, region, false))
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
		if profiles, err = awscfg.LoadProfiles(awscfg.ConfigPath()); err != nil {
			return "", err
		}
	}
	if !slices.Contains(profiles, profile) {
		return "", fmt.Errorf("profile %q not found in %s", profile, awscfg.ConfigPath())
	}
	return fmt.Sprintf("export AWS_PROFILE=%s\n", profile), nil
}

func savePreviousProfile(profile string, stderr io.Writer) {
	current := os.Getenv("AWS_PROFILE")
	if current == "" || current == profile {
		return
	}

	dir, err := state.DefaultDir()
	if err == nil {
		err = state.SetPrevious(dir, current)
	}
	if err != nil {
		writeStatus(stderr, fmt.Sprintf("warning: cannot save previous profile: %v\n", err))
	}
}
