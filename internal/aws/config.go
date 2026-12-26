package aws

import (
	"bufio"
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// Profile holds a profile name and its AWS account ID (empty when absent).
type Profile struct {
	Name      string
	AccountID string
}

func ConfigPath() string {
	return filePath("AWS_CONFIG_FILE", "config")
}

func CredentialsPath() string {
	return filePath("AWS_SHARED_CREDENTIALS_FILE", "credentials")
}

func filePath(override, name string) string {
	if p := os.Getenv(override); p != "" {
		return expandPath(expandVars(p))
	}
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return ""
	}
	return filepath.Join(home, ".aws", name)
}

var envVarPattern = regexp.MustCompile(`\$(\w+|\{[^}]*\})`)

// expandVars leaves unset references intact so they remain part of the path.
func expandVars(path string) string {
	return envVarPattern.ReplaceAllStringFunc(path, func(ref string) string {
		name := ref[1:]
		if name[0] == '{' {
			name = name[1 : len(name)-1]
		}
		if value, ok := os.LookupEnv(name); ok {
			return value
		}
		return ref
	})
}

// expandPath expands a leading tilde for the current user's home directory.
func expandPath(path string) string {
	rest, ok := strings.CutPrefix(path, "~")
	if !ok || (rest != "" && rest[0] != '/' && rest[0] != filepath.Separator) {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return path
	}
	// Join the strings like Python's expanduser: cleaning ".." would skip symlinks.
	if path = strings.TrimRight(home, string(filepath.Separator)) + rest; path == "" {
		return string(filepath.Separator)
	}
	return path
}

// accountID resolves a profile's account ID from its keys, in order: the account segment
// of role_arn (arn:aws:iam::ACCOUNT:role/NAME), because AWS tools assume the role before
// they try SSO or access keys → sso_account_id → aws_account_id → account_id.
func accountID(keys map[string]string) string {
	if parts := strings.SplitN(keys["role_arn"], ":", 6); len(parts) >= 5 && parts[4] != "" {
		return parts[4]
	}
	// AWS tools read aws_account_id. account_id is kept for existing awsctx users.
	return cmp.Or(keys["sso_account_id"], keys["aws_account_id"], keys["account_id"])
}

// The AWS CLI splits config headers like a shell, so a name with spaces must be quoted or escaped.
var (
	profileHeader = regexp.MustCompile(`^profile\s+((?:[^\s"'\\]|\\.|"(?:[^"\\]|\\.)*"|'[^']*')+)\s*$`)
	quotedPart    = regexp.MustCompile(`\\.|"(?:[^"\\]|\\.)*"|'[^']*'`)
	// Inside double quotes, a backslash only escapes a quote or another backslash.
	unescapeDouble = strings.NewReplacer(`\\`, `\`, `\"`, `"`)
)

// configProfile returns the profile named by a config file section header, or ""
// for sections the AWS CLI does not see as profiles (e.g. [sso-session foo],
// [ profile foo ] and [profile foo bar]).
// [default] → "default", [profile foo] and [profile "foo"] → "foo".
func configProfile(header string) string {
	if header == "default" {
		return header
	}
	match := profileHeader.FindStringSubmatch(header)
	if match == nil {
		return ""
	}
	return quotedPart.ReplaceAllStringFunc(match[1], func(part string) string {
		switch part[0] {
		case '"':
			return unescapeDouble.Replace(part[1 : len(part)-1])
		case '\'':
			return part[1 : len(part)-1]
		default:
			return part[1:] // backslash escape
		}
	})
}

// credentialsProfile accepts every section: credentials headers are plain profile names.
// Like the AWS CLI, it keeps surrounding spaces as part of the name.
func credentialsProfile(header string) string { return header }

// section holds the keys of one profile in one file.
type section struct {
	name string
	keys map[string]string
}

func sectionIndex(sections []section, name string) int {
	return slices.IndexFunc(sections, func(s section) bool { return s.name == name })
}

// LoadProfileDetails returns the profiles in the config file, then those found only
// in the credentials file. Like the AWS CLI, it needs just one of the files to exist,
// and credentials keys override config keys of the same profile.
// An empty path skips that file, but an AWS_CONFIG_FILE that expands to nothing is an error.
func LoadProfileDetails(configPath, credentialsPath string) ([]Profile, error) {
	var sections []section
	var configErr error
	if configPath == "" {
		if override := os.Getenv("AWS_CONFIG_FILE"); override != "" && expandVars(override) == "" {
			return nil, errors.New("cannot locate AWS config: AWS_CONFIG_FILE expands to an empty path")
		}
		configErr = errors.New("cannot locate AWS config: set AWS_CONFIG_FILE or an absolute home directory")
	} else {
		sections, configErr = parseSections(configPath, configProfile)
		if configErr != nil && !errors.Is(configErr, fs.ErrNotExist) {
			return nil, configErr
		}
	}
	if credentialsPath != "" {
		credentials, err := parseSections(credentialsPath, credentialsProfile)
		if err == nil {
			configErr = nil
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		for _, c := range credentials {
			if i := sectionIndex(sections, c.name); i >= 0 {
				maps.Copy(sections[i].keys, c.keys)
			} else {
				sections = append(sections, c)
			}
		}
	}
	if configErr != nil {
		return nil, configErr
	}
	profiles := make([]Profile, len(sections))
	for i, s := range sections {
		profiles[i] = Profile{Name: s.name, AccountID: accountID(s.keys)}
	}
	return profiles, nil
}

// parseSections reads one AWS file. profileName maps a section header to its
// profile name, or "" to ignore the section. As in the AWS CLI, [DEFAULT] is not a
// section: its keys apply to every section of the file that does not set them.
func parseSections(path string, profileName func(header string) string) ([]section, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("cannot read AWS config %s: %w", path, err)
	}
	defer f.Close()

	var sections []section
	var header string          // current section header as written
	var keys map[string]string // keys of the current section, dropped when it isn't a profile
	defaults := map[string]string{}
	seen := map[string]bool{} // section headers as written
	keyIndent := -1           // indentation of the last key in this section, -1 before the first

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		text := strings.TrimRightFunc(sc.Text(), unicode.IsSpace)
		line := strings.TrimLeftFunc(text, unicode.IsSpace)
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		// Like the AWS CLI, a line indented deeper than the last key belongs to its value.
		indent := len(text) - len(line)
		if keyIndent >= 0 && indent > keyIndent {
			continue
		}
		if line[0] == '[' {
			// Like the AWS CLI, end at the last bracket, even one in a comment: names may contain "]".
			if end := strings.LastIndexByte(line, ']'); end > 0 {
				header = line[1:end]
				keyIndent = -1
				if header == "DEFAULT" {
					keys = defaults
					continue
				}
				if seen[header] {
					return nil, fmt.Errorf("cannot read AWS config %s: section [%s] appears more than once", path, header)
				}
				seen[header] = true
				keys = map[string]string{}
				if name := profileName(header); name != "" {
					// [profile foo] and [profile "foo"] are one profile. Like the AWS CLI, the last section wins.
					if i := sectionIndex(sections, name); i >= 0 {
						sections[i].keys = keys
					} else {
						sections = append(sections, section{name, keys})
					}
				}
				continue
			}
		}
		// key = value or key: value (inline comments are kept as part of the value, matching prior behavior)
		if i := strings.IndexAny(line, "=:"); i >= 0 && keys != nil {
			key := strings.ToLower(strings.TrimSpace(line[:i]))
			if _, repeated := keys[key]; repeated {
				return nil, fmt.Errorf("cannot read AWS config %s: key %q appears more than once in section [%s]", path, key, header)
			}
			keys[key] = strings.TrimSpace(line[i+1:])
			keyIndent = indent
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("cannot read AWS config %s: %w", path, err)
	}
	for i, s := range sections {
		merged := maps.Clone(defaults)
		maps.Copy(merged, s.keys)
		sections[i].keys = merged
	}
	return sections, nil
}

// LoadProfiles returns the profile names from LoadProfileDetails.
func LoadProfiles(configPath, credentialsPath string) ([]string, error) {
	profiles, err := LoadProfileDetails(configPath, credentialsPath)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(profiles))
	for i, p := range profiles {
		names[i] = p.Name
	}
	return names, nil
}
