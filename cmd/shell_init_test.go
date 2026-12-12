package cmd_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/lnw9jv/awsctx/cmd"
)

func lookPathOrSkip(t *testing.T, name string) string {
	t.Helper()
	path, err := exec.LookPath(name)
	if err != nil {
		if os.Getenv("AWSCTX_REQUIRE_TOOLS") == "1" {
			t.Fatalf("%s is required with AWSCTX_REQUIRE_TOOLS=1: %v", name, err)
		}
		t.Skipf("%s unavailable: %v", name, err)
	}
	return path
}

func fakeAwsctxDir(t *testing.T, script string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "awsctx"), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// TestShellInitFishTranslatesExports actually runs the wrapper under fish to
// prove it sets real shell variables, rather than just checking the source
// text. This is what would have caught the "=" vs space-separated set bug.
func TestShellInitFishTranslatesExports(t *testing.T) {
	fishPath := lookPathOrSkip(t, "fish")

	script := "echo 'export AWS_PROFILE=dev'\necho 'export AWS_DEFAULT_REGION=us-east-1'\n"
	dir := fakeAwsctxDir(t, script)

	fishScript := cmd.ShellWrapperFish + "\nawsctx\necho $AWS_PROFILE\necho $AWS_DEFAULT_REGION\n"
	c := exec.CommandContext(t.Context(), fishPath, "--no-config", "-c", fishScript)
	c.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"))
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("fish exited with error: %v\noutput:\n%s", err, out)
	}

	got := strings.TrimSpace(string(out))
	want := "dev\nus-east-1"
	if got != want {
		t.Errorf("fish wrapper did not set variables correctly\ngot:  %q\nwant: %q", got, want)
	}
}

func TestShellInitPosixRejectsCommandInjection(t *testing.T) {
	shells := []struct {
		name string
		args []string
	}{
		{name: "bash", args: []string{"--noprofile", "--norc", "-c"}},
		{name: "zsh", args: []string{"-f", "-c"}},
	}

	for _, shell := range shells {
		t.Run(shell.name, func(t *testing.T) {
			shellPath := lookPathOrSkip(t, shell.name)

			sentinel := filepath.Join(t.TempDir(), "injected")
			value := "dev; touch " + sentinel
			script := fmt.Sprintf("printf '%%s\\n' %q %q\n",
				"export AWS_PROFILE="+value,
				"export AWS_DEFAULT_REGION=us-east-1",
			)
			dir := fakeAwsctxDir(t, script)

			shellScript := cmd.ShellWrapperPosix + "\nawsctx\nprintf '%s\\n' \"$AWS_PROFILE\" \"$AWS_DEFAULT_REGION\"\n"
			args := append(shell.args, shellScript)
			c := exec.CommandContext(t.Context(), shellPath, args...)
			c.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"))
			out, err := c.CombinedOutput()
			if err != nil {
				t.Fatalf("%s exited with error: %v\noutput:\n%s", shell.name, err, out)
			}

			if got, want := strings.TrimSpace(string(out)), value+"\nus-east-1"; got != want {
				t.Errorf("shell variables = %q, want %q", got, want)
			}
			if _, err := os.Stat(sentinel); !os.IsNotExist(err) {
				t.Errorf("injected command created %s", sentinel)
			}
		})
	}
}

func TestShellInitFishAllowsOnlyAWSContextVariables(t *testing.T) {
	fishPath := lookPathOrSkip(t, "fish")

	script := "echo 'export AWS_PROFILE=dev'\n" +
		"echo 'export AWS_DEFAULT_REGION=us-east-1'\n" +
		"echo 'export AWSCTX_UNRELATED=changed'\n" +
		"echo 'unset AWSCTX_KEEP'\n"
	dir := fakeAwsctxDir(t, script)

	fishScript := cmd.ShellWrapperFish + `
set -gx AWSCTX_UNRELATED original
set -gx AWSCTX_KEEP present
awsctx
printf 'VALUES:%s|%s|%s|%s\n' "$AWSCTX_UNRELATED" "$AWSCTX_KEEP" "$AWS_PROFILE" "$AWS_DEFAULT_REGION"
`
	c := exec.CommandContext(t.Context(), fishPath, "--no-config", "-c", fishScript)
	c.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"))
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("fish exited with error: %v\noutput:\n%s", err, out)
	}

	if got := string(out); !strings.Contains(got, "VALUES:original|present|dev|us-east-1\n") {
		t.Errorf("fish changed unrelated variables; output:\n%s", got)
	}
	for _, want := range []string{"export AWSCTX_UNRELATED=changed\n", "unset AWSCTX_KEEP\n"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("fish did not preserve unsupported line %q; output:\n%s", want, out)
		}
	}
}

func TestShellInitFishTreatsMetacharactersAsData(t *testing.T) {
	fishPath := lookPathOrSkip(t, "fish")

	tests := []struct {
		name  string
		value string
	}{
		{name: "semicolon", value: "dev; touch {sentinel}"},
		{name: "command substitution", value: "dev$(touch {sentinel})"},
		{name: "quotes and glob", value: `dev * "quoted" 'single'`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sentinel := filepath.Join(t.TempDir(), "injected")
			value := strings.ReplaceAll(tt.value, "{sentinel}", sentinel)
			script := "printf '%s\\n' \"$AWSCTX_TEST_OUTPUT\"\n"
			dir := fakeAwsctxDir(t, script)

			fishScript := cmd.ShellWrapperFish + "\nawsctx\nprintf '%s\\n' \"$AWS_PROFILE\"\n"
			c := exec.CommandContext(t.Context(), fishPath, "--no-config", "-c", fishScript)
			c.Env = append(os.Environ(),
				"PATH="+dir+":"+os.Getenv("PATH"),
				"AWSCTX_TEST_OUTPUT=export AWS_PROFILE="+value,
			)
			out, err := c.CombinedOutput()
			if err != nil {
				t.Fatalf("fish exited with error: %v\noutput:\n%s", err, out)
			}
			if got := strings.TrimSpace(string(out)); got != value {
				t.Errorf("AWS_PROFILE = %q, want %q", got, value)
			}
			if _, err := os.Stat(sentinel); !os.IsNotExist(err) {
				t.Errorf("injected command created %s", sentinel)
			}
		})
	}
}

var wrapperShells = []struct {
	name, bin string
	args      []string
	wrapper   string
}{
	{name: "bash", bin: "bash", args: []string{"--noprofile", "--norc", "-c"}, wrapper: cmd.ShellWrapperPosix},
	{name: "zsh", bin: "zsh", args: []string{"-f", "-c"}, wrapper: cmd.ShellWrapperPosix},
	{name: "fish", bin: "fish", args: []string{"--no-config", "-c"}, wrapper: cmd.ShellWrapperFish},
	// Interactive options users commonly set must not change how the wrapper reads arguments.
	{name: "zsh-globsubst", bin: "zsh", args: []string{"-f", "-o", "globsubst", "-c"}, wrapper: cmd.ShellWrapperPosix},
	{name: "bash-nocasematch", bin: "bash", args: []string{"--noprofile", "--norc", "-O", "nocasematch", "-c"}, wrapper: cmd.ShellWrapperPosix},
}

type wrapperTest struct {
	args       []string
	fakeOutput string
	wantStdout string
}

func runWrapperTests(t *testing.T, tests []wrapperTest) {
	t.Helper()
	for _, shell := range wrapperShells {
		t.Run(shell.name, func(t *testing.T) {
			shellPath := lookPathOrSkip(t, shell.bin)

			fakeScript := `printf '%s\000' "$@" >&2
printf '%s\n' "$FAKE_OUTPUT"
`
			dir := fakeAwsctxDir(t, fakeScript)

			forward := `"$@"`
			if shell.bin == "fish" {
				forward = "$argv"
			}
			script := shell.wrapper + "\nawsctx " + forward + `
printf 'PROFILE:%s REGION:%s\n' "$AWS_PROFILE" "$AWS_DEFAULT_REGION"
`
			for _, tt := range tests {
				t.Run(fmt.Sprintf("%q", tt.args), func(t *testing.T) {
					args := append(shell.args, script, "--")
					c := exec.CommandContext(t.Context(), shellPath, append(args, tt.args...)...)
					// Only the fake awsctx is on PATH. Flag parsing must not require wc.
					c.Env = append(os.Environ(),
						"PATH="+dir,
						"AWS_PROFILE=original",
						"AWS_DEFAULT_REGION=safe",
						"FAKE_OUTPUT="+tt.fakeOutput,
					)
					// NUL separates arguments even when a value contains spaces or newlines.
					var stderr strings.Builder
					c.Stderr = &stderr
					out, err := c.Output()
					if err != nil {
						t.Fatalf("%s: %v\n%s", shell.name, err, stderr.String())
					}
					gotArgs := strings.Split(strings.TrimSuffix(stderr.String(), "\x00"), "\x00")
					if !slices.Equal(gotArgs, tt.args) {
						t.Errorf("forwarded %q, want %q", gotArgs, tt.args)
					}
					if want := tt.wantStdout; string(out) != want {
						t.Errorf("got %q, want %q", out, want)
					}
				})
			}
		})
	}
}

func TestShellInitPassesThroughNonSwitchOutput(t *testing.T) {
	commands := [][]string{
		{"--current"},
		{"--current=1"},
		{"-v"},
		{"-uh"},
		{"-uv"},
		{"-hp", "x"},
		{"-hv=false"},
		{"-vh=0"},
		{"-hc=false"},
		{"--version=true"},
		{"--help=1"},
		{"__complete", "--profile", ""},
		{"__completeNoDesc", "-c=false", "-p", ""},
		{"ls", "-c=false"},
		{"-c=false", "__complete", "-p", ""},
		{"-r", "us-east-1", "ls"},
		{"-c=false", "help"},
		{"-r", "us-east-1", "list-profile"},
		{"-p", "x", "completion", "zsh"},
		{"-u=false", "shell-init", "fish"},
		{"-cc"},
		{"-cu=false"},
		{"-u-c"},
		{"-cc=false", "-c"},
		{"-c", "-pc=false"},
		{"-uc"},
		{"-ctest.x"},
		{"-ctest.c=false"},
		{"-test.p", "-c"},
		{"-ptest.c", "-h"},
		{"-cp", "__complete", "-c=false", "-p", ""},
		{"-cr", "__completeNoDesc", "-c=false", "-p", ""},
		{"-cp", "-p", "-r", "__completeNoDesc", "-c=false", "-p", ""},
		{"-cp", "--profile", "--region", "__complete", "-c=false", "-p", ""},
		{"-pcorp", "-c"},
		{"-r", "us-east-1", "-c"},
		{"-p", "dev", "-h"},
		{"-p", "team dev", "-h"},
	}
	const output = "export AWS_DEFAULT_REGION=hijacked"
	var tests []wrapperTest
	for _, args := range commands {
		tests = append(tests, wrapperTest{
			args:       args,
			fakeOutput: output,
			wantStdout: output + "\nPROFILE:original REGION:safe\n",
		})
	}
	runWrapperTests(t, tests)
}

func runBashWrapper(t *testing.T, fakeScript, script string) string {
	t.Helper()
	bash := lookPathOrSkip(t, "bash")
	dir := fakeAwsctxDir(t, fakeScript)
	c := exec.CommandContext(t.Context(), bash, "--noprofile", "--norc", "-c", cmd.ShellWrapperPosix+"\n"+script)
	c.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"))
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("bash: %v\n%s", err, out)
	}
	return string(out)
}

func TestShellInitPosixRestoresNocasematch(t *testing.T) {
	out := runBashWrapper(t, `printf '%s\n' 'export AWS_PROFILE=Ls'`, `
shopt -s nocasematch; awsctx Ls; shopt -q nocasematch && echo on
shopt -u nocasematch; awsctx Ls; shopt -q nocasematch || echo off
`)
	if out != "on\noff\n" {
		t.Fatalf("nocasematch not restored: got %q", out)
	}
}

func TestShellInitBashKeepsNocasematchDuringCommand(t *testing.T) {
	// Observe the option before the wrapper can run any cleanup.
	out := runBashWrapper(t, `kill -USR1 "$PPID"`, `
shopt -s nocasematch
trap 'shopt -q nocasematch && echo on' USR1
awsctx --help
`)
	if out != "on\n" {
		t.Fatalf("nocasematch during command: got %q", out)
	}
}

func TestShellInitBashMatchesProtocolCaseExactly(t *testing.T) {
	out := runBashWrapper(t, `printf '%s\n' 'unset aws_profile' 'export aws_default_region=changed'`, `
shopt -s nocasematch
export AWS_PROFILE=original AWS_DEFAULT_REGION=safe
awsctx dev
printf '%s/%s\n' "$AWS_PROFILE" "$AWS_DEFAULT_REGION"
`)
	if want := "unset aws_profile\nexport aws_default_region=changed\noriginal/safe\n"; out != want {
		t.Fatalf("got %q, want %q", out, want)
	}
}

func TestShellInitFishAvoidsGroupsOnlyOption(t *testing.T) {
	// string match --groups-only (-g) needs fish 3.4; without it -c detection fails on older fish.
	groupsOnly := regexp.MustCompile(`\bstring match([ \t]+--?[a-zA-Z-]+)*[ \t]+(--groups-only|-[a-zA-Z]*g[a-zA-Z]*)([ \t\n]|$)`)
	for _, tt := range []struct {
		command string
		want    bool
	}{
		{"string match --regex", false},
		{"string match -q --regex -- text", false},
		{"string match -rg -- text", true},
		{"string match -q -g -- text", true},
		{"string match --regex --groups-only", true},
	} {
		if groupsOnly.MatchString(tt.command) != tt.want {
			t.Errorf("groups-only detection for %q: want %t", tt.command, tt.want)
		}
	}
	if groupsOnly.MatchString(cmd.ShellWrapperFish) {
		t.Error("fish wrapper uses string match --groups-only, which fish < 3.4 lacks")
	}
}

func TestShellInitAppliesExplicitSelections(t *testing.T) {
	tests := []struct {
		args                            []string
		output, wantProfile, wantRegion string
	}{
		{[]string{"--", "--current"}, "export AWS_PROFILE=--current", "--current", "safe"},
		{[]string{"-p", "team dev"}, "export AWS_PROFILE=team dev", "team dev", "safe"},
		{[]string{"-p", "ls"}, "export AWS_PROFILE=ls", "ls", "safe"},
		{[]string{"-p", "-c"}, "export AWS_PROFILE=-c", "-c", "safe"},
		{[]string{"-p", "-h"}, "export AWS_PROFILE=-h", "-h", "safe"},
		{[]string{"--profile", "-h"}, "export AWS_PROFILE=-h", "-h", "safe"},
		{[]string{"-r", "-v"}, "export AWS_DEFAULT_REGION=-v", "original", "-v"},
		{[]string{"--region", "--version"}, "export AWS_DEFAULT_REGION=--version", "original", "--version"},
		{[]string{"-r", "us-east-1", "-p", "ls"}, "export AWS_PROFILE=ls\nexport AWS_DEFAULT_REGION=us-east-1", "ls", "us-east-1"},
		{[]string{"-pcorp"}, "export AWS_PROFILE=corp", "corp", "safe"},
		// A positional profile containing c is not a short-flag group.
		{[]string{"corp"}, "export AWS_PROFILE=corp", "corp", "safe"},
		// Cobra matches subcommands case-sensitively, so Ls is a profile.
		{[]string{"Ls"}, "export AWS_PROFILE=Ls", "Ls", "safe"},
		{[]string{"-r", "us-east-1", "Ls"}, "export AWS_PROFILE=Ls\nexport AWS_DEFAULT_REGION=us-east-1", "Ls", "us-east-1"},
		{[]string{"-cc=false"}, "export AWS_PROFILE=picked", "picked", "safe"},
		{[]string{"-uc=false"}, "unset AWS_PROFILE\nunset AWS_DEFAULT_REGION", "", ""},
		{[]string{"-test.c", "dev"}, "export AWS_PROFILE=dev", "dev", "safe"},
		{[]string{"-utest.c"}, "unset AWS_PROFILE\nunset AWS_DEFAULT_REGION", "", ""},
		{[]string{"-utest.\nc"}, "unset AWS_PROFILE\nunset AWS_DEFAULT_REGION", "", ""},
		{[]string{"-test.hv", "dev"}, "export AWS_PROFILE=dev", "dev", "safe"},
		{[]string{"-uh=false"}, "unset AWS_PROFILE\nunset AWS_DEFAULT_REGION", "", ""},
		{[]string{"-uv=0"}, "unset AWS_PROFILE\nunset AWS_DEFAULT_REGION", "", ""},
		{[]string{"-uhh=F"}, "unset AWS_PROFILE\nunset AWS_DEFAULT_REGION", "", ""},
		{[]string{"-h", "-v", "--help=false", "--version=false", "-u"}, "unset AWS_PROFILE\nunset AWS_DEFAULT_REGION", "", ""},
		{[]string{"-phv"}, "export AWS_PROFILE=hv", "hv", "safe"},
		{[]string{"-cp", "-p", "-c=false"}, "export AWS_PROFILE=-p", "-p", "safe"},
		{[]string{"-cp", "-h", "--current=F"}, "export AWS_PROFILE=-h", "-h", "safe"},
		{[]string{"-cr", "-r", "-c=false"}, "export AWS_DEFAULT_REGION=grouped", "original", "grouped"},
		{[]string{"-c", "-cc=0"}, "export AWS_PROFILE=picked", "picked", "safe"},
	}
	var cases []wrapperTest
	for _, tt := range tests {
		cases = append(cases, wrapperTest{
			args:       tt.args,
			fakeOutput: tt.output,
			wantStdout: fmt.Sprintf("PROFILE:%s REGION:%s\n", tt.wantProfile, tt.wantRegion),
		})
	}
	runWrapperTests(t, cases)
}
