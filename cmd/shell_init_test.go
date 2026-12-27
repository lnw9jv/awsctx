package cmd_test

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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

// fakeAwsctxDir answers every call with script, except that skill updates always fail:
// they must not change the result of a switch.
func fakeAwsctxDir(t *testing.T, script string) string {
	t.Helper()
	script = "[ \"$1 $2\" != \"skills __update\" ] || exit 1\n" + script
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

	script := "echo 'export AWS_PROFILE=dev'\necho 'export AWS_DEFAULT_REGION=us-east-1'\nexit 10\n"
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
			script := fmt.Sprintf("printf '%%s\\n' %q %q\nexit 10\n",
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
		"echo 'unset AWSCTX_KEEP'\nexit 10\n"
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
			script := "printf '%s\\n' \"$AWSCTX_TEST_OUTPUT\"\nexit 10\n"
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

// The binary alone decides what to apply, so arguments must never change the outcome.
func TestShellInitAppliesOnlyExportedExitCode(t *testing.T) {
	const unchanged = "PROFILE:original REGION:safe PREVIOUS:older\n"
	tests := []struct {
		name     string
		args     []string
		output   string
		exitCode string
		want     string
		saveArgs []string
	}{
		{"profile", []string{"dev"}, "export AWS_PROFILE=dev", "10",
			"RC:0 PROFILE:dev REGION:safe PREVIOUS:older\n", nil},
		{"profile, region and previous", []string{"-p", "team dev"},
			"export AWS_PROFILE=team dev\nexport AWS_DEFAULT_REGION=us-east-1\nexport AWSCTX_PREVIOUS=my old\nstatus Switched to profile team dev", "10",
			"RC:0 PROFILE:team dev REGION:us-east-1 PREVIOUS:my old\n",
			[]string{"__save-previous", "--", "my old"}},
		{"flag-like status line", []string{"dev"},
			"export AWS_PROFILE=dev\nstatus -e", "10",
			"RC:0 PROFILE:dev REGION:safe PREVIOUS:older\n", nil},
		{"flag-like previous", []string{"dev"},
			"export AWS_PROFILE=dev\nexport AWSCTX_PREVIOUS=-e", "10",
			"RC:0 PROFILE:dev REGION:safe PREVIOUS:-e\n",
			[]string{"__save-previous", "--", "-e"}},
		{"empty previous skips save", []string{"dev"},
			"export AWS_PROFILE=dev\nexport AWSCTX_PREVIOUS=", "10",
			"RC:0 PROFILE:dev REGION:safe PREVIOUS:\n", nil},
		{"unset", []string{"-u"}, "unset AWS_PROFILE\nunset AWS_DEFAULT_REGION", "10",
			"RC:0 PROFILE: REGION: PREVIOUS:older\n", nil},
		{"flags that look like output", []string{"-c", "-h", "ls", "a\nb", ""}, "export AWS_PROFILE=dev", "10",
			"RC:0 PROFILE:dev REGION:safe PREVIOUS:older\n", nil},
		{"text that looks like exports", []string{"dev"}, "export AWS_PROFILE=hijacked\n\nunset AWS_DEFAULT_REGION", "0",
			"export AWS_PROFILE=hijacked\n\nunset AWS_DEFAULT_REGION\nRC:0 " + unchanged, nil},
		{"no output", []string{"ls"}, "", "0", "RC:0 " + unchanged, nil},
		{"failure", []string{"dev"}, "export AWS_PROFILE=hijacked", "3",
			"export AWS_PROFILE=hijacked\nRC:3 " + unchanged, nil},
	}
	for _, shell := range wrapperShells {
		t.Run(shell.name, func(t *testing.T) {
			shellPath := lookPathOrSkip(t, shell.bin)
			dir := fakeAwsctxDir(t, `if [ "$1" = __save-previous ]; then
  printf '%s\000' "$@" >&2
  exit 0
fi
[ "$AWSCTX_SHELL" = 1 ] || exit 99
printf '%s\000' "$@" >&2
[ -z "$FAKE_OUTPUT" ] || printf '%s\n' "$FAKE_OUTPUT"
exit "$FAKE_EXIT"`)

			forward, status := `"$@"`, "$?"
			if shell.bin == "fish" {
				forward, status = "$argv", "$status"
			}
			script := shell.wrapper + "\nawsctx " + forward + `
printf 'RC:%s PROFILE:%s REGION:%s PREVIOUS:%s\n' "` + status + `" "$AWS_PROFILE" "$AWS_DEFAULT_REGION" "$AWSCTX_PREVIOUS"
`
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					args := append(slices.Clone(shell.args), script, "--")
					c := exec.CommandContext(t.Context(), shellPath, append(args, tt.args...)...)
					// Only the fake awsctx is on PATH. The wrapper must not need other tools.
					c.Env = append(os.Environ(),
						"PATH="+dir,
						"AWS_PROFILE=original",
						"AWS_DEFAULT_REGION=safe",
						"AWSCTX_PREVIOUS=older",
						"FAKE_OUTPUT="+tt.output,
						"FAKE_EXIT="+tt.exitCode,
					)
					// NUL separates arguments even when a value contains spaces or newlines.
					var stderr strings.Builder
					c.Stderr = &stderr
					out, err := c.Output()
					if err != nil {
						t.Fatalf("%s: %v\n%s", shell.name, err, stderr.String())
					}
					gotStderr := stderr.String()
					if tt.name == "profile, region and previous" {
						const wantMsg = "Switched to profile team dev\n"
						if !strings.HasPrefix(gotStderr, strings.Join(tt.args, "\x00")+"\x00"+wantMsg) {
							t.Errorf("stderr = %q, want %q after args", gotStderr, wantMsg)
						}
						gotStderr = strings.Replace(gotStderr, wantMsg, "", 1)
					} else if tt.name == "flag-like status line" {
						const wantMsg = "-e\n"
						if !strings.HasSuffix(gotStderr, wantMsg) {
							t.Errorf("stderr = %q, want suffix %q", gotStderr, wantMsg)
						}
						gotStderr = strings.TrimSuffix(gotStderr, wantMsg)
					}
					gotArgs := strings.Split(strings.TrimSuffix(gotStderr, "\x00"), "\x00")
					wantArgs := append(slices.Clone(tt.args), tt.saveArgs...)
					if !slices.Equal(gotArgs, wantArgs) {
						t.Errorf("forwarded %q, want %q", gotArgs, wantArgs)
					}
					if string(out) != tt.want {
						t.Errorf("got %q, want %q", out, tt.want)
					}
				})
			}
		})
	}
}

func TestShellInitPosixFailsWhenVariableIsReadonly(t *testing.T) {
	const exports = "'export AWS_PROFILE=dev' 'export AWS_DEFAULT_REGION=new' 'export AWSCTX_PREVIOUS=prod' 'status Switched to profile dev'"
	const unsets = "'unset AWS_PROFILE' 'unset AWS_DEFAULT_REGION' 'export AWSCTX_PREVIOUS=prod' 'status Cleared AWS profile and region'"
	tests := []struct{ readonly, operations string }{
		{"AWS_PROFILE", exports},
		{"AWS_DEFAULT_REGION", exports},
		{"AWSCTX_PREVIOUS", exports},
		{"AWS_PROFILE", unsets},
		{"AWS_DEFAULT_REGION", unsets},
	}
	for _, shell := range wrapperShells {
		if shell.bin == "fish" {
			continue // fish has no readonly user variables
		}
		t.Run(shell.name, func(t *testing.T) {
			shellPath := lookPathOrSkip(t, shell.bin)
			for _, tt := range tests {
				t.Run(tt.readonly+" "+tt.operations[1:6], func(t *testing.T) {
					savedFile := filepath.Join(t.TempDir(), "saved")
					dir := fakeAwsctxDir(t, `if [ "$1" = __save-previous ]; then
  printf '%s' "$3" > "`+savedFile+`"
  exit 0
fi
printf '%s\n' `+tt.operations+`; exit 10`)
					script := shell.wrapper + `
export AWS_PROFILE=prod AWS_DEFAULT_REGION=old AWSCTX_PREVIOUS=older
readonly ` + tt.readonly + `
awsctx dev && exit 0
printf '%s/%s/%s\n' "$AWS_PROFILE" "$AWS_DEFAULT_REGION" "$AWSCTX_PREVIOUS"
exit 1
`
					want := "prod/old/older\n"
					c := exec.CommandContext(t.Context(), shellPath, append(slices.Clone(shell.args), script)...)
					c.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"))
					var stderr strings.Builder
					c.Stderr = &stderr
					out, err := c.Output()
					if err == nil || string(out) != want {
						t.Errorf("got %q, err %v, want %q and a failure", out, err, want)
					}
					if strings.Contains(stderr.String(), "Switched to profile") || strings.Contains(stderr.String(), "Cleared AWS profile") {
						t.Errorf("stderr printed success status on failure: %q", stderr.String())
					}
					if _, statErr := os.Stat(savedFile); !errors.Is(statErr, os.ErrNotExist) {
						t.Errorf("__save-previous was called on readonly failure: %v", statErr)
					}
				})
			}
		})
	}
}

func TestShellInitFishFailsWhenShadowedByLocalVariable(t *testing.T) {
	fishPath := lookPathOrSkip(t, "fish")

	const exports = "'export AWS_PROFILE=dev' 'export AWS_DEFAULT_REGION=new' 'export AWSCTX_PREVIOUS=prod' 'status Switched to profile dev'"
	const unsets = "'unset AWS_PROFILE' 'unset AWS_DEFAULT_REGION' 'export AWSCTX_PREVIOUS=prod' 'status Cleared AWS profile and region'"
	tests := []struct {
		name       string
		setup      string
		operations string
		wantRC     string
		wantGlobal string
		wantLocal  string
		wantWarn   string
		wantSaved  string
	}{
		{
			name:       "export AWS_PROFILE shadowed by exported local",
			setup:      "set -lx AWS_PROFILE prod",
			operations: exports,
			wantRC:     "1",
			wantGlobal: "g_prof/g_reg/g_prev",
			wantLocal:  "prod/g_reg/g_prev",
			wantWarn:   "warning: AWS_PROFILE is shadowed by a fish local variable. It was not changed.\n",
		},
		{
			name:       "export AWS_PROFILE shadowed by unexported local",
			setup:      "set -l AWS_PROFILE prod",
			operations: exports,
			wantRC:     "1",
			wantGlobal: "g_prof/g_reg/g_prev",
			wantLocal:  "prod/g_reg/g_prev",
			wantWarn:   "warning: AWS_PROFILE is shadowed by a fish local variable. It was not changed.\n",
		},
		{
			name:       "export AWS_DEFAULT_REGION shadowed by exported local",
			setup:      "set -lx AWS_DEFAULT_REGION old",
			operations: exports,
			wantRC:     "1",
			wantGlobal: "g_prof/g_reg/g_prev",
			wantLocal:  "g_prof/old/g_prev",
			wantWarn:   "warning: AWS_DEFAULT_REGION is shadowed by a fish local variable. It was not changed.\n",
		},
		{
			name:       "export AWSCTX_PREVIOUS shadowed by exported local",
			setup:      "set -lx AWSCTX_PREVIOUS older",
			operations: exports,
			wantRC:     "1",
			wantGlobal: "g_prof/g_reg/g_prev",
			wantLocal:  "g_prof/g_reg/older",
			wantWarn:   "warning: AWSCTX_PREVIOUS is shadowed by a fish local variable. It was not changed.\n",
		},
		{
			name:       "unset AWS_PROFILE shadowed by exported local",
			setup:      "set -lx AWS_PROFILE prod",
			operations: unsets,
			wantRC:     "1",
			wantGlobal: "g_prof/g_reg/g_prev",
			wantLocal:  "prod/g_reg/g_prev",
			wantWarn:   "warning: AWS_PROFILE=prod is still set by a fish local variable.\n",
		},
		{
			name:       "unset both shadowed by exported locals",
			setup:      "set -lx AWS_PROFILE prod; set -lx AWS_DEFAULT_REGION old",
			operations: unsets,
			wantRC:     "1",
			wantGlobal: "g_prof/g_reg/g_prev",
			wantLocal:  "prod/old/g_prev",
			wantWarn: "warning: AWS_PROFILE=prod is still set by a fish local variable.\n" +
				"warning: AWS_DEFAULT_REGION=old is still set by a fish local variable.\n",
		},
		{
			name:       "unset AWSCTX_PREVIOUS shadowed by exported local",
			setup:      "set -lx AWSCTX_PREVIOUS older",
			operations: unsets,
			wantRC:     "1",
			wantGlobal: "g_prof/g_reg/g_prev",
			wantLocal:  "g_prof/g_reg/older",
			wantWarn:   "warning: AWSCTX_PREVIOUS is shadowed by a fish local variable. It was not changed.\n",
		},
		{
			name:       "unset ignores unexported local",
			setup:      "set -l AWS_PROFILE prod",
			operations: unsets,
			wantRC:     "0",
			wantGlobal: "//prod",
			wantLocal:  "prod//prod",
			wantWarn:   "Cleared AWS profile and region\n",
			wantSaved:  "prod",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			savedFile := filepath.Join(t.TempDir(), "saved")
			dir := fakeAwsctxDir(t, `if [ "$1" = __save-previous ]; then
  printf '%s' "$3" > "`+savedFile+`"
  exit 0
fi
printf '%s\n' `+tt.operations+`; exit 10`)
			script := cmd.ShellWrapperFish + `
set -gx AWS_PROFILE g_prof
set -gx AWS_DEFAULT_REGION g_reg
set -gx AWSCTX_PREVIOUS g_prev
set -e AWSCTX_SHELL
begin
  set -l out caller_out
  set -l rc caller_rc
  set -l line caller_line
  set -l kv caller_kv
  set -l name caller_name
  set -l prev caller_prev
  set -l blocked caller_blocked
  set -l msgs caller_msgs
  ` + tt.setup + `
  awsctx dev
  set -l got_rc $status
  printf 'RC:%s LOCAL:%s/%s/%s CALLER:%s/%s/%s/%s/%s/%s/%s/%s SHELL:%s\n' \
    "$got_rc" "$AWS_PROFILE" "$AWS_DEFAULT_REGION" "$AWSCTX_PREVIOUS" \
    "$out" "$rc" "$line" "$kv" "$name" "$prev" "$blocked" "$msgs" "$AWSCTX_SHELL"
end
printf 'GLOBAL:%s/%s/%s\n' "$AWS_PROFILE" "$AWS_DEFAULT_REGION" "$AWSCTX_PREVIOUS"
`
			c := exec.CommandContext(t.Context(), fishPath, "--no-config", "-c", script)
			c.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"))
			var stderr strings.Builder
			c.Stderr = &stderr
			out, err := c.Output()
			if err != nil {
				t.Fatalf("fish exited with error: %v\noutput:\n%s\nstderr:\n%s", err, out, stderr.String())
			}
			wantOut := fmt.Sprintf(
				"RC:%s LOCAL:%s CALLER:caller_out/caller_rc/caller_line/caller_kv/caller_name/caller_prev/caller_blocked/caller_msgs SHELL:\nGLOBAL:%s\n",
				tt.wantRC, tt.wantLocal, tt.wantGlobal,
			)
			if string(out) != wantOut {
				t.Errorf("stdout = %q, want %q", out, wantOut)
			}
			if stderr.String() != tt.wantWarn {
				t.Errorf("stderr = %q, want %q", stderr.String(), tt.wantWarn)
			}
			gotSaved, statErr := os.ReadFile(savedFile)
			if tt.wantSaved == "" {
				if !errors.Is(statErr, os.ErrNotExist) {
					t.Errorf("__save-previous saved %q, want not called", gotSaved)
				}
			} else if statErr != nil || string(gotSaved) != tt.wantSaved {
				t.Errorf("__save-previous saved %q, %v; want %q", gotSaved, statErr, tt.wantSaved)
			}
		})
	}
}

func TestShellInitBashMatchesProtocolCaseExactly(t *testing.T) {
	bash := lookPathOrSkip(t, "bash")
	dir := fakeAwsctxDir(t, `printf '%s\n' 'unset aws_profile' 'export aws_default_region=changed' 'STATUS ignored'; exit 10`)
	c := exec.CommandContext(t.Context(), bash, "--noprofile", "--norc", "-c", cmd.ShellWrapperPosix+`
shopt -s nocasematch
export AWS_PROFILE=original AWS_DEFAULT_REGION=safe
awsctx dev
printf '%s/%s\n' "$AWS_PROFILE" "$AWS_DEFAULT_REGION"
`)
	c.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"))
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("bash: %v\n%s", err, out)
	}
	if want := "unset aws_profile\nexport aws_default_region=changed\nSTATUS ignored\noriginal/safe\n"; string(out) != want {
		t.Fatalf("got %q, want %q", out, want)
	}
}
