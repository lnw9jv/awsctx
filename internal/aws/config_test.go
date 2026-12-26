package aws_test

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/lnw9jv/awsctx/internal/aws"
)

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadProfilesWithoutConfigPath(t *testing.T) {
	t.Setenv("AWS_CONFIG_FILE", "")
	_, err := aws.LoadProfiles("", "")
	if err == nil || !strings.Contains(err.Error(), "set AWS_CONFIG_FILE or an absolute home directory") {
		t.Fatalf("expected config path guidance, got %v", err)
	}
}

func TestLoadProfilesWithOverrideExpandedToEmpty(t *testing.T) {
	t.Setenv("AWSCTX_TEST_EMPTY", "")
	t.Setenv("AWS_CONFIG_FILE", "$AWSCTX_TEST_EMPTY")
	_, err := aws.LoadProfiles(aws.ConfigPath(), "")
	if err == nil || !strings.Contains(err.Error(), "AWS_CONFIG_FILE expands to an empty path") {
		t.Fatalf("expected empty expansion error, got %v", err)
	}
}

func TestConfigPathExpandsOverride(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("home", home)
	t.Setenv("AWSCTX_TEST_DIR", home)
	t.Setenv("AWSCTX_TEST_TILDE", "~")
	t.Setenv("AWSCTX_TEST_EMPTY", "")
	t.Setenv("AWSCTX_TEST_UNSET", "")
	if err := os.Unsetenv("AWSCTX_TEST_UNSET"); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(home, "cfg")
	tests := []struct {
		name string
		path string
		want string
	}{
		{"tilde prefix", "~/cfg", config},
		{"tilde alone", "~", home},
		{"variable", "$AWSCTX_TEST_DIR" + string(filepath.Separator) + "cfg", config},
		{"braced variable before tilde", "${AWSCTX_TEST_TILDE}/cfg", config},
		{"unset variable", "$AWSCTX_TEST_UNSET/cfg", "$AWSCTX_TEST_UNSET/cfg"},
		{"unset braced variable", "${AWSCTX_TEST_UNSET}/cfg", "${AWSCTX_TEST_UNSET}/cfg"},
		{"literal dollars", "$$/cfg", "$$/cfg"},
		{"unclosed brace", "${AWSCTX_TEST_UNSET/cfg", "${AWSCTX_TEST_UNSET/cfg"},
		{"set empty variable", "$AWSCTX_TEST_EMPTY/cfg", "/cfg"},
		{"named user", "~other/cfg", "~other/cfg"},
		{"dot-dot kept", "~/link/../cfg", home + "/link/../cfg"},
		{"absolute path", config, config},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("AWS_CONFIG_FILE", tt.path)
			if got := aws.ConfigPath(); got != tt.want {
				t.Errorf("ConfigPath() = %q, want %q", got, tt.want)
			}
			t.Setenv("AWS_SHARED_CREDENTIALS_FILE", tt.path)
			if got := aws.CredentialsPath(); got != tt.want {
				t.Errorf("CredentialsPath() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestConfigPathWithRelativeHome(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not resolve home from HOME")
	}
	t.Setenv("HOME", ".")
	t.Setenv("AWS_CONFIG_FILE", "")
	if path := aws.ConfigPath(); path != "" {
		t.Errorf("ConfigPath() = %q, want empty", path)
	}

	t.Setenv("AWS_CONFIG_FILE", "config")
	if path := aws.ConfigPath(); path != "config" {
		t.Errorf("ConfigPath() = %q, want config", path)
	}
}

func TestLoadProfiles(t *testing.T) {
	path := writeConfig(t, "[default]\n[profile dev]\n[profile prod]\n")

	profiles, err := aws.LoadProfiles(path, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(profiles) != 3 {
		t.Fatalf("expected 3 profiles, got %d: %v", len(profiles), profiles)
	}
	found := map[string]bool{}
	for _, p := range profiles {
		found[p] = true
	}
	for _, want := range []string{"default", "dev", "prod"} {
		if !found[want] {
			t.Errorf("missing profile %q in %v", want, profiles)
		}
	}
}

func TestLoadProfilesNoDefault(t *testing.T) {
	path := writeConfig(t, "[profile staging]\n[profile prod]\n")

	profiles, err := aws.LoadProfiles(path, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(profiles) != 2 {
		t.Fatalf("expected 2 profiles, got %d: %v", len(profiles), profiles)
	}
}

func TestLoadProfileDetails(t *testing.T) {
	path := writeConfig(t, "[default]\nsso_account_id = 111111111111\n\n[profile dev]\nsso_account_id = 222222222222\n\n[profile prod]\naccount_id = 333333333333\n\n[profile staging]\n")

	profiles, err := aws.LoadProfileDetails(path, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(profiles) != 4 {
		t.Fatalf("expected 4 profiles, got %d: %v", len(profiles), profiles)
	}

	byName := map[string]aws.Profile{}
	for _, p := range profiles {
		byName[p.Name] = p
	}

	cases := []struct{ name, wantID string }{
		{"default", "111111111111"},
		{"dev", "222222222222"},
		{"prod", "333333333333"},
		{"staging", ""},
	}
	for _, tc := range cases {
		p, ok := byName[tc.name]
		if !ok {
			t.Errorf("missing profile %q", tc.name)
			continue
		}
		if p.AccountID != tc.wantID {
			t.Errorf("profile %q: got AccountID %q, want %q", tc.name, p.AccountID, tc.wantID)
		}
	}
}

func TestLoadProfileDetails_RoleARN(t *testing.T) {
	path := writeConfig(t, "[profile prod]\nrole_arn = arn:aws:iam::123456789012:role/MyRole\nsource_profile = default\n")

	profiles, err := aws.LoadProfileDetails(path, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(profiles) != 1 {
		t.Fatalf("expected 1 profile, got %d", len(profiles))
	}
	if profiles[0].AccountID != "123456789012" {
		t.Errorf("expected account ID from role_arn, got %q", profiles[0].AccountID)
	}
}

func TestLoadProfileDetails_IgnoresNonProfileSections(t *testing.T) {
	// An [sso-session] block (with its own sso_account_id) sits between two real
	// profiles: it must not become a profile, and the scanner must not carry its
	// keys over to the profile that follows.
	path := writeConfig(t, "[default]\nsso_account_id = 111111111111\n\n"+
		"[sso-session my-sso]\nsso_account_id = 999999999999\nsso_region = us-east-1\n\n"+
		"[profile dev]\nsso_account_id = 222222222222\n")

	profiles, err := aws.LoadProfileDetails(path, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(profiles) != 2 {
		t.Fatalf("expected 2 profiles (sso-session ignored), got %d: %v", len(profiles), profiles)
	}

	byName := map[string]aws.Profile{}
	for _, p := range profiles {
		byName[p.Name] = p
	}
	if _, ok := byName["my-sso"]; ok {
		t.Error("[sso-session my-sso] must not be returned as a profile")
	}
	if byName["default"].AccountID != "111111111111" {
		t.Errorf("default: got %q, want 111111111111", byName["default"].AccountID)
	}
	if byName["dev"].AccountID != "222222222222" {
		t.Errorf("dev: got %q, want 222222222222 (must not inherit sso-session keys)", byName["dev"].AccountID)
	}
}

func TestLoadProfileDetails_SkipsComments(t *testing.T) {
	path := writeConfig(t, "# a hash comment\n; a semicolon comment\n[profile dev]\n"+
		"# inside the section\nsso_account_id = 222222222222\n; trailing comment\n")

	profiles, err := aws.LoadProfileDetails(path, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(profiles) != 1 {
		t.Fatalf("expected 1 profile, got %d: %v", len(profiles), profiles)
	}
	if profiles[0].Name != "dev" || profiles[0].AccountID != "222222222222" {
		t.Errorf("got %+v, want {dev 222222222222}", profiles[0])
	}
}

func TestLoadProfileDetails_AccountKeyOrder(t *testing.T) {
	const role, sso = "role_arn = arn:aws:iam::111111111111:role/R\n", "sso_account_id = 222222222222\n"
	const awsAccount, account = "aws_account_id = 333333333333\n", "account_id = 444444444444\n"
	tests := []struct{ name, keys, want string }{
		{"role first", account + awsAccount + sso + role, "111111111111"},
		{"role without account", "role_arn = R\n" + sso, "222222222222"},
		{"sso second", account + awsAccount + sso, "222222222222"},
		{"aws_account_id third", account + awsAccount, "333333333333"},
		{"account_id last", account, "444444444444"},
		{"uppercase key", "SSO_ACCOUNT_ID = 222222222222\n" + account, "222222222222"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := aws.LoadProfileDetails(writeConfig(t, "[profile dev]\n"+tt.keys), "")
			if err != nil {
				t.Fatal(err)
			}
			if want := []aws.Profile{{Name: "dev", AccountID: tt.want}}; !slices.Equal(got, want) {
				t.Errorf("got %+v, want %+v", got, want)
			}
		})
	}
}

func TestLoadProfileDetails_SectionHeaders(t *testing.T) {
	// Each header follows a profile with its own account, which must stay untouched.
	tests := []struct{ header, want string }{
		{"[profile dev] # work", "dev"},
		{"[profile dev]; work", "dev"},
		{`[profile "my team"]`, "my team"},
		{`[profile 'my team']`, "my team"},
		{"[profile\tdev]", "dev"},
		{`[profile team\ dev]`, "team dev"},
		{`[profile "a"b]`, "ab"},
		{`[profile "a\"b"]`, `a"b`},
		{`[profile "a\b"]`, `a\b`},
		{`[profile a\b]`, "ab"},
		{`[profile " dev "]`, " dev "},
		{"[profile dev[blue]]", "dev[blue]"},
		{"[profile dev[blue]] # work", "dev[blue]"},
		{"[profile a]b]", "a]b"},
		{"[profile dev] work", "dev"},
	}
	for _, tt := range tests {
		t.Run(tt.header, func(t *testing.T) {
			path := writeConfig(t, "[profile alpha]\nsso_account_id = 111111111111\n"+tt.header+"\nsso_account_id = 222222222222\n")
			got, err := aws.LoadProfileDetails(path, "")
			if err != nil {
				t.Fatal(err)
			}
			want := []aws.Profile{{Name: "alpha", AccountID: "111111111111"}, {Name: tt.want, AccountID: "222222222222"}}
			if !slices.Equal(got, want) {
				t.Errorf("got %+v, want %+v", got, want)
			}
		})
	}
}

func TestCredentialsPathDefault(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", "")
	if got, want := aws.CredentialsPath(), filepath.Join(home, ".aws", "credentials"); got != want {
		t.Errorf("CredentialsPath() = %q, want %q", got, want)
	}
}

func TestLoadProfilesIncludesCredentialsFile(t *testing.T) {
	config := writeConfig(t, "[default]\n[profile dev]\n")
	// Credentials sections are plain profile names, without the "profile " prefix.
	credentials := writeConfig(t, "[default]\naws_access_key_id = x\n[dev]\n[legacy] # old\n[profile odd]\n[red[1]] ; note\n")
	missing := filepath.Join(t.TempDir(), "missing")

	tests := []struct {
		name, config, credentials string
		want                      []string
	}{
		{"both files", config, credentials, []string{"default", "dev", "legacy", "profile odd", "red[1]"}},
		{"no credentials file", config, missing, []string{"default", "dev"}},
		{"no config file", missing, credentials, []string{"default", "dev", "legacy", "profile odd", "red[1]"}},
		{"no config path", "", credentials, []string{"default", "dev", "legacy", "profile odd", "red[1]"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("AWS_CONFIG_FILE", "")
			got, err := aws.LoadProfiles(tt.config, tt.credentials)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("LoadProfiles() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestLoadProfileDetails_CredentialsKeysOverrideConfig(t *testing.T) {
	const roleARN = "role_arn = arn:aws:iam::222222222222:role/R\n"
	tests := []struct{ name, config, credentials, want string }{
		{"only in credentials", "region = us-east-1\n", roleARN, "222222222222"},
		{"same key in both", "role_arn = arn:aws:iam::111111111111:role/R\n", roleARN, "222222222222"},
		{"only in config", "account_id = 111111111111\n", "aws_access_key_id = x\n", "111111111111"},
		// Keys merge one by one, so the usual order of account keys still applies.
		{"role in credentials", "sso_account_id = 111111111111\n", roleARN, "222222222222"},
		{"role in config", roleARN, "aws_account_id = 111111111111\n", "222222222222"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := aws.LoadProfileDetails(writeConfig(t, "[profile dev]\n"+tt.config), writeConfig(t, "[dev]\n"+tt.credentials))
			if err != nil {
				t.Fatal(err)
			}
			if want := []aws.Profile{{Name: "dev", AccountID: tt.want}}; !slices.Equal(got, want) {
				t.Errorf("got %+v, want %+v", got, want)
			}
		})
	}
}

func TestLoadProfileDetails_IndentedLines(t *testing.T) {
	// The AWS CLI reads a line indented deeper than the key above it as part of that key.
	const nested = "  account_id = 999999999999\n\n  # comment\n  sso_account_id = 999999999999\n"
	dev := aws.Profile{Name: "dev", AccountID: "111111111111"}
	tests := []struct {
		name, config string
		want         []aws.Profile
	}{
		{"nested after account", "[profile dev]\naccount_id = 111111111111\ns3 =\n" + nested, []aws.Profile{dev}},
		{"nested before account", "[profile dev]\ns3 =\n" + nested + "account_id = 111111111111\n", []aws.Profile{dev}},
		{"colon separator", "[profile dev]\ns3:\n" + nested + "account_id: 111111111111\n", []aws.Profile{dev}},
		{"indented profile", "[profile dev]\n  region = us-east-1\n  account_id = 111111111111\n", []aws.Profile{dev}},
		{"indented file", "  [profile dev]\n  account_id = 111111111111\n  [profile prod]\n", []aws.Profile{dev, {Name: "prod"}}},
		{"section inside a value", "[profile dev]\nregion = us-east-1\n  [profile prod]\naccount_id = 111111111111\n", []aws.Profile{dev}},
		{"indented key after a new section", "[profile prod]\nregion = us-east-1\n[profile dev]\n  account_id = 111111111111\n", []aws.Profile{{Name: "prod"}, dev}},
		{"key before the first section", "region = us-east-1\n[profile dev]\naccount_id = 111111111111\n", []aws.Profile{dev}},
		{"section after a nested value", "[profile dev]\naccount_id = 111111111111\ns3 =\n" + nested + "[profile prod]\n  region = us-east-1\n", []aws.Profile{dev, {Name: "prod"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := aws.LoadProfileDetails(writeConfig(t, tt.config), "")
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestLoadProfilesIgnoresCredentialsDefaults(t *testing.T) {
	// [DEFAULT] is a special section, not a profile. [default] and [profile DEFAULT] are profiles.
	got, err := aws.LoadProfiles(writeConfig(t, "[profile DEFAULT]\n"), writeConfig(t, "[DEFAULT]\n[default]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"DEFAULT", "default"}; !slices.Equal(got, want) {
		t.Errorf("LoadProfiles() = %q, want %q", got, want)
	}
	got, err = aws.LoadProfiles(writeConfig(t, ""), writeConfig(t, "[DEFAULT]\n[dev]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"dev"}; !slices.Equal(got, want) {
		t.Errorf("LoadProfiles() = %q, want %q", got, want)
	}
}

func TestLoadProfileDetails_DefaultSection(t *testing.T) {
	// [DEFAULT] gives its keys to every section of the same file, wherever it appears.
	const one, two = "account_id = 111111111111\n", "account_id = 222222222222\n"
	tests := []struct{ name, config, credentials, want string }{
		{"config", "[DEFAULT]\n" + one + "[profile dev]\n", "", "111111111111"},
		{"after the profile", "[profile dev]\n[DEFAULT]\n" + one, "", "111111111111"},
		{"profile key wins", "[DEFAULT]\n" + one + "[profile dev]\n" + two, "", "222222222222"},
		{"split defaults", "[DEFAULT]\n" + one + "[DEFAULT]\nregion = x\n[profile dev]\n", "", "111111111111"},
		{"credentials default overrides config key", "[profile dev]\n" + one, "[DEFAULT]\n" + two + "[dev]\n", "222222222222"},
		{"credentials default needs the profile there", "[profile dev]\n" + one, "[DEFAULT]\n" + two, "111111111111"},
		{"config default does not reach credentials", "[DEFAULT]\n" + one, "[dev]\n", ""},
		{"padded header is not special", "[ DEFAULT ]\n" + one + "[profile dev]\n", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := aws.LoadProfileDetails(writeConfig(t, tt.config), writeConfig(t, tt.credentials))
			if err != nil {
				t.Fatal(err)
			}
			if want := []aws.Profile{{Name: "dev", AccountID: tt.want}}; !slices.Equal(got, want) {
				t.Errorf("got %+v, want %+v", got, want)
			}
		})
	}
}

func TestLoadProfilesRejectsRepeatedHeaders(t *testing.T) {
	// The AWS CLI cannot parse these files at all.
	valid := writeConfig(t, "")
	for _, tt := range []struct{ name, content, header string }{
		{"profile", "[profile dev]\n[profile dev]\n", "[profile dev]"},
		{"comment", "[profile dev]\n[profile dev] # again\n", "[profile dev]"},
		{"not a profile", "[sso-session x]\n[sso-session x]\n", "[sso-session x]"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := writeConfig(t, tt.content)
			for _, files := range [][2]string{{path, valid}, {valid, path}} {
				_, err := aws.LoadProfiles(files[0], files[1])
				if err == nil || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), tt.header) {
					t.Errorf("LoadProfiles() error = %v, want one naming %s and %s", err, path, tt.header)
				}
			}
		})
	}
}

func TestLoadProfilesRejectsRepeatedKeys(t *testing.T) {
	// The AWS CLI cannot parse these files at all. Keys ignore case.
	valid := writeConfig(t, "")
	for _, tt := range []struct{ name, content, section string }{
		{"same key", "[profile dev]\naccount_id = 1\naccount_id = 2\n", "[profile dev]"},
		{"same value", "[profile dev]\nregion = x\nregion = x\n", "[profile dev]"},
		{"different case", "[profile dev]\naccount_id = 1\nACCOUNT_ID: 2\n", "[profile dev]"},
		{"not a profile", "[sso-session x]\nregion = 1\nregion = 2\n", "[sso-session x]"},
		{"repeated defaults", "[DEFAULT]\nregion = 1\n[dev]\n[DEFAULT]\nregion = 2\n", "[DEFAULT]"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := writeConfig(t, tt.content)
			for _, files := range [][2]string{{path, valid}, {valid, path}} {
				_, err := aws.LoadProfiles(files[0], files[1])
				if err == nil || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "more than once in section "+tt.section) {
					t.Errorf("LoadProfiles() error = %v, want one naming %s and %s", err, path, tt.section)
				}
			}
		})
	}
}

func TestLoadProfileDetails_AllowsRepeatedKeysAcrossSections(t *testing.T) {
	// Only a repeat inside one section is an error, and indented lines are part of a value.
	config := "[DEFAULT]\naccount_id = 1\n[profile dev]\naccount_id = 2\ns3 =\n  account_id = 9\n  account_id = 9\n[profile \"dev\"]\naccount_id = 3\n"
	got, err := aws.LoadProfileDetails(writeConfig(t, config), writeConfig(t, "[dev]\naccount_id = 4\n"))
	if err != nil {
		t.Fatal(err)
	}
	if want := []aws.Profile{{Name: "dev", AccountID: "4"}}; !slices.Equal(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestLoadProfileDetails_LastDuplicateWins(t *testing.T) {
	// The AWS CLI replaces the earlier section and does not merge its keys.
	tests := []struct {
		name, first, second string
		want                aws.Profile
	}{
		{"quoted last", "[profile dev]\nsso_account_id = 111111111111", "[profile \"dev\"]\nsso_account_id = 222222222222", aws.Profile{Name: "dev", AccountID: "222222222222"}},
		{"quoted first", "[profile \"dev\"]\nsso_account_id = 111111111111", "[profile dev]\nsso_account_id = 222222222222", aws.Profile{Name: "dev", AccountID: "222222222222"}},
		{"last without account", "[profile dev]\nsso_account_id = 111111111111", "[profile \"dev\"]\nregion = us-east-1", aws.Profile{Name: "dev"}},
		{"default", "[default]\nsso_account_id = 111111111111", "[profile default]\nsso_account_id = 222222222222", aws.Profile{Name: "default", AccountID: "222222222222"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeConfig(t, tt.first+"\n[profile prod]\n"+tt.second+"\n")
			got, err := aws.LoadProfileDetails(path, "")
			if err != nil {
				t.Fatal(err)
			}
			if want := []aws.Profile{tt.want, {Name: "prod"}}; !slices.Equal(got, want) {
				t.Errorf("got %+v, want %+v", got, want)
			}
		})
	}
}

func TestLoadProfilesIgnoresInvalidConfigHeaders(t *testing.T) {
	// The AWS CLI does not see these as profiles. Their keys must not reach the profile above.
	for _, header := range []string{"[ profile dev ]", "[ profile dev]", "[\tprofile dev]", "[ default ]", "[default ]",
		"[profile dev] # see [wiki]", "[profile team dev]", `[profile "a" "b"]`, `[profile "]`, "[profile it's]", `[profile ""]`, "[profile]", "[profiles dev]"} {
		t.Run(header, func(t *testing.T) {
			path := writeConfig(t, "[profile alpha]\nsso_account_id = 111111111111\n"+header+"\nsso_account_id = 222222222222\n")
			got, err := aws.LoadProfileDetails(path, "")
			if err != nil {
				t.Fatal(err)
			}
			if want := []aws.Profile{{Name: "alpha", AccountID: "111111111111"}}; !slices.Equal(got, want) {
				t.Errorf("got %+v, want %+v", got, want)
			}
		})
	}
}

func TestLoadProfilesKeepsSpacesInCredentialsNames(t *testing.T) {
	// The AWS CLI drops spaces around config names, but keeps them in credentials names.
	config := writeConfig(t, "[profile dev ]\n")
	credentials := writeConfig(t, "[ sp ] # note\n[sp]\n[ dev ]\n")
	got, err := aws.LoadProfiles(config, credentials)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"dev", " sp ", "sp", " dev "}; !slices.Equal(got, want) {
		t.Errorf("LoadProfiles() = %q, want %q", got, want)
	}
}

func TestLoadProfilesWithoutConfigPathReportsErrors(t *testing.T) {
	credentials := writeConfig(t, "[dev]\n")
	missing := filepath.Join(t.TempDir(), "missing")
	tests := []struct{ name, override, credentials, want string }{
		{"no credentials file", "", missing, "set AWS_CONFIG_FILE or an absolute home directory"},
		// A broken override is a mistake to report, even when credentials are readable.
		{"empty override", "$AWSCTX_TEST_EMPTY", credentials, "AWS_CONFIG_FILE expands to an empty path"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("AWSCTX_TEST_EMPTY", "")
			t.Setenv("AWS_CONFIG_FILE", tt.override)
			_, err := aws.LoadProfiles("", tt.credentials)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("LoadProfiles() error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestLoadProfilesReportsUnreadableFiles(t *testing.T) {
	config := writeConfig(t, "[profile dev]\n")
	missing := filepath.Join(t.TempDir(), "missing")
	directory := t.TempDir()
	tests := []struct{ name, config, credentials, wantPath string }{
		{"both missing", missing, missing, missing},
		{"config is a directory", directory, config, directory},
		{"credentials is a directory", config, directory, directory},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := aws.LoadProfiles(tt.config, tt.credentials)
			if err == nil || !strings.Contains(err.Error(), tt.wantPath) {
				t.Errorf("LoadProfiles() error = %v, want an error about %s", err, tt.wantPath)
			}
		})
	}
}
