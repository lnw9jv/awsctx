package cmd

import (
	"fmt"
	"io"
	"os"
	"strings"
	"unicode"
)

// exitExported tells the shell wrapper to apply stdout instead of printing it.
const exitExported = 10

// exported records that stdout carries shell operations.
var exported bool

// inShellWrapper reports whether the wrapper from shell-init started this process.
func inShellWrapper() bool {
	return os.Getenv("AWSCTX_SHELL") == "1"
}

// writeExports writes operations for the shell wrapper to apply.
func writeExports(w io.Writer, output string) error {
	if err := writeOutput(w, output); err != nil {
		return err
	}
	exported = true
	return nil
}

func writeOutput(w io.Writer, output string) error {
	n, err := io.WriteString(w, output)
	if err != nil {
		return fmt.Errorf("write output: %w", err)
	}
	if n != len(output) {
		return fmt.Errorf("write output: %w", io.ErrShortWrite)
	}
	return nil
}

// formatStatusLines encodes best-effort status output for shell wrappers so they
// print it on stderr only after all environment changes succeed.
func formatStatusLines(msg string) string {
	if !inShellWrapper() || msg == "" {
		return ""
	}
	var b strings.Builder
	for _, line := range strings.Split(strings.TrimSuffix(msg, "\n"), "\n") {
		b.WriteString("status ")
		b.WriteString(stripControl(line))
		b.WriteByte('\n')
	}
	return b.String()
}

// stripControl replaces control characters, which could forge lines or terminal output.
func stripControl(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}

// Status is best-effort because the shell exports have already been written.
func writeStatus(w io.Writer, message string) {
	_, _ = io.WriteString(w, message)
}

func statusMessage(profile, region string, cleared bool) string {
	switch {
	case cleared:
		return "Cleared AWS profile and region\n"
	case profile != "" && region != "":
		return fmt.Sprintf("Switched to profile %s and region %s\n", profile, region)
	case profile != "":
		return fmt.Sprintf("Switched to profile %s\n", profile)
	default:
		return fmt.Sprintf("Switched to region %s\n", region)
	}
}

// environmentNotes reports variables that AWS tools prefer over the selected profile or region.
func environmentNotes(profile, region string) string {
	var notes string
	if profile != "" && os.Getenv("AWS_ACCESS_KEY_ID") != "" {
		notes = "warning: AWS_ACCESS_KEY_ID is set and overrides AWS_PROFILE\n"
	}
	if other := os.Getenv("AWS_DEFAULT_PROFILE"); profile != "" && other != "" && other != profile {
		notes += fmt.Sprintf("warning: AWS_DEFAULT_PROFILE=%s is set and some AWS SDKs prefer it over AWS_PROFILE\n", other)
	}
	awsRegion, defaultRegion := os.Getenv("AWS_REGION"), os.Getenv("AWS_DEFAULT_REGION")
	switch {
	case region != "" && awsRegion != "" && awsRegion != region:
		notes += fmt.Sprintf("warning: AWS_REGION=%s is set and overrides AWS_DEFAULT_REGION\n", awsRegion)
	case region != "":
	case awsRegion != "":
		notes += fmt.Sprintf("Keeping region %s from AWS_REGION\n", awsRegion)
	case defaultRegion != "":
		notes += fmt.Sprintf("Keeping region %s from AWS_DEFAULT_REGION\n", defaultRegion)
	}
	return notes
}

// remainingNote reports variables that still select credentials, a profile or a region after --unset.
func remainingNote() string {
	var names []string
	for _, name := range []string{"AWS_ACCESS_KEY_ID", "AWS_DEFAULT_PROFILE", "AWS_REGION"} {
		if os.Getenv(name) != "" {
			names = append(names, name)
		}
	}
	if names == nil {
		return ""
	}
	return "warning: still set and used by AWS tools: " + strings.Join(names, ", ") + "\n"
}

func validateExportValue(name, value string) error {
	if strings.IndexFunc(value, unicode.IsControl) >= 0 {
		return fmt.Errorf("%s contains control characters", name)
	}
	return nil
}
