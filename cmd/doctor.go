package cmd

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	awscfg "github.com/lnw9jv/awsctx/internal/aws"
	"github.com/lnw9jv/awsctx/internal/skills"
	"github.com/lnw9jv/awsctx/internal/state"
	"github.com/spf13/cobra"
)

var doctorCmd = &cobra.Command{
	Use:   "doctor",
	Short: "Check the local awsctx setup",
	Long: "Check shell integration, AWS files, environment variables, state and agent skills.\n" +
		"It changes nothing and does not contact AWS, so it cannot tell whether credentials are still valid.",
	Args: cobra.NoArgs,
	RunE: runDoctor,
}

// report collects the findings of all checks.
type report struct {
	out                      strings.Builder
	passed, warnings, errors int
}

func (r *report) section(name string) { r.out.WriteString("\n" + name + "\n") }

func (r *report) line(level, message string) {
	r.out.WriteString("  [" + level + "] " + stripControl(message) + "\n")
}

func (r *report) ok(message string)   { r.passed++; r.line("OK", message) }
func (r *report) info(message string) { r.line("INFO", message) }
func (r *report) warn(message string) { r.warnings++; r.line("WARN", message) }
func (r *report) fail(message string) { r.errors++; r.line("FAIL", message) }
func (r *report) hint(command string) { r.out.WriteString("         Run: " + command + "\n") }

func runDoctor(cmd *cobra.Command, args []string) error {
	r := &report{}
	r.out.WriteString("awsctx doctor\n")
	checkShell(r)
	profiles, loaded := checkAWSFiles(r)
	checkEnvironment(r)
	checkState(r, profiles, loaded)
	checkSkills(r)
	fmt.Fprintf(&r.out, "\n%d passed, %s, %s\n", r.passed, count(r.warnings, "warning"), count(r.errors, "error"))
	if err := writeOutput(cmd.OutOrStdout(), r.out.String()); err != nil {
		return err
	}
	if r.errors > 0 {
		return fmt.Errorf("doctor found %s", count(r.errors, "error"))
	}
	return nil
}

func count(n int, noun string) string {
	if n != 1 {
		noun += "s"
	}
	return fmt.Sprintf("%d %s", n, noun)
}

func checkShell(r *report) {
	r.section("Shell integration")
	if inShellWrapper() {
		r.ok("Shell wrapper detected")
		return
	}
	r.warn("Shell wrapper not detected")
	switch shell := filepath.Base(os.Getenv("SHELL")); shell {
	case "bash", "zsh":
		r.hint(`eval "$(awsctx shell-init ` + shell + `)"`)
	case "fish":
		r.hint("awsctx shell-init fish | source")
	default:
		r.info("Cannot determine your shell, see: awsctx shell-init --help")
	}
}

// checkAWSFiles returns the profile names and whether they could be loaded.
func checkAWSFiles(r *report) ([]string, bool) {
	r.section("AWS configuration")
	configPath, credentialsPath := awscfg.ConfigPath(), awscfg.CredentialsPath()
	profiles, loadErr := awscfg.LoadProfiles(configPath, credentialsPath)
	failures := r.errors
	for _, file := range []struct{ name, path string }{{"Config", configPath}, {"Credentials", credentialsPath}} {
		var err error
		if info, statErr := os.Stat(file.path); statErr == nil && !info.Mode().IsRegular() && !info.IsDir() {
			const read = 4
			err = syscall.Access(file.path, read) // a pipe cannot be read twice
		} else if file.path != "" {
			_, err = os.ReadFile(file.path)
		}
		switch {
		case file.path == "" && loadErr != nil:
			r.fail(file.name + " file location is unknown")
		case file.path == "":
			r.info(file.name + " file location is unknown")
		case errors.Is(err, fs.ErrNotExist):
			r.info(file.name + " file not found")
		case err != nil:
			r.fail(fmt.Sprintf("%s file cannot be read: %v", file.name, err))
		default:
			r.ok(file.name + " file readable")
		}
	}
	if loadErr != nil {
		switch {
		case r.errors > failures: // already reported above
		case errors.Is(loadErr, fs.ErrNotExist):
			r.fail("No AWS config or credentials file")
		default:
			// Parse errors quote the file, which may hold a misplaced secret.
			r.fail("AWS files cannot be parsed (details may quote the file)")
			r.hint("awsctx ls")
		}
		return nil, false
	}
	if len(profiles) == 0 {
		r.warn("No profiles found")
	} else {
		r.ok(count(len(profiles), "profile") + " found")
	}
	switch current := os.Getenv("AWS_PROFILE"); {
	case current == "":
		r.info("No profile selected")
	case slices.Contains(profiles, current):
		r.ok("Current profile " + current + " exists")
	default:
		r.fail("Current profile " + current + " does not exist")
		r.hint("awsctx ls")
	}
	return profiles, true
}

func checkEnvironment(r *report) {
	r.section("Environment")
	warnings := r.warnings
	for note := range strings.Lines(environmentNotes(os.Getenv("AWS_PROFILE"), os.Getenv("AWS_DEFAULT_REGION"))) {
		if message, ok := strings.CutPrefix(note, "warning: "); ok {
			r.warn(strings.TrimSuffix(message, "\n"))
		}
	}
	if r.warnings == warnings {
		r.ok("No conflicting environment variables")
	}
}

func checkState(r *report, profiles []string, loaded bool) {
	r.section("State")
	dir, dirErr := state.DefaultDir()
	if dirErr != nil {
		r.warn(dirErr.Error())
	} else if dirErr = accessDir(dir); errors.Is(dirErr, fs.ErrNotExist) {
		r.info("State directory not created yet")
	} else if dirErr != nil {
		r.warn(fmt.Sprintf("State directory not accessible: %v", dirErr))
	} else {
		r.ok("State directory accessible")
	}

	previous, err := previousProfile()
	switch {
	case errors.Is(err, state.ErrNoPrevious):
		r.info("No previous profile")
	case err != nil && dirErr != nil: // already reported above
	case err != nil:
		r.warn(fmt.Sprintf("Previous profile cannot be read: %v", err))
	case !loaded:
		r.info("Previous profile " + previous + " not checked")
	case slices.Contains(profiles, previous):
		r.ok("Previous profile " + previous + " exists")
	default:
		r.warn("Previous profile " + previous + " no longer exists")
	}
}

// accessDir checks that dir can be read and written, without creating a file.
func accessDir(dir string) error {
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", dir)
	}
	const readWriteSearch = 7
	if err := syscall.Access(dir, readWriteSearch); err != nil {
		return fmt.Errorf("%s: %w", dir, err)
	}
	return nil
}

func checkSkills(r *report) {
	r.section("Agent skills")
	home, err := skills.Home()
	if err != nil {
		r.warn(err.Error())
		return
	}
	enabled, configErr := autoUpdateLocations()
	if configErr != nil {
		r.warn(configErr.Error())
	} else {
		r.ok("Auto-update configuration valid")
	}
	found := false
	for _, agent := range skills.Locations() {
		auto := slices.Contains(enabled, agent)
		status, err := skills.Inspect(home, agent, bundledSkill)
		if status == skills.NotInstalled && !auto {
			continue
		}
		found = true
		switch status {
		case skills.UpToDate:
			setting := "disabled"
			if auto {
				setting = "enabled"
			}
			if configErr != nil {
				setting = "unknown"
			}
			r.ok(agent + " skill is up to date (auto-update " + setting + ")")
		case skills.Outdated:
			r.warn(agent + " skill is outdated")
			r.hint("awsctx skills update --agent " + agent)
		case skills.Modified:
			r.warn(agent + " skill has local modifications or an unknown version")
			r.info("To overwrite it: awsctx skills update --agent " + agent + " --force")
		case skills.NotInstalled:
			r.warn(agent + " skill is not installed but auto-update is enabled")
			r.hint("awsctx skills install --agent " + agent)
		default:
			r.warn(fmt.Sprintf("%s skill cannot be read: %v", agent, err))
		}
	}
	if !found {
		r.info("No agent skill installed (optional), see: awsctx skills install --help")
	}
}

func init() {
	rootCmd.AddCommand(doctorCmd)
}
