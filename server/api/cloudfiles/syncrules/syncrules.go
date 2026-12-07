// Package syncrules holds the Cloud Files naming rules and the ignore patterns. The server
// (package cloudfiles) and the Cloud File driver (semos-sync) both use it, so the two always
// agree on which names may sync. It uses only the standard library.
package syncrules

import (
	"path"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// NameError is a broken naming rule: a code for programs, a message for people, the message's
// LOC, and parameters as name-value pairs.
type NameError struct {
	Code   string
	Msg    string
	Loc    string
	Params []string
}

func (e *NameError) Error() string { return e.Msg + " (" + e.Loc + ")" }

// DefaultIgnore is the ignore list used when [cloud_files].ignore is unset.
var DefaultIgnore = []string{"~$*", ".~lock.*#", "*.tmp", "*.swp", ".DS_Store", "Thumbs.db", "desktop.ini"}

// chinesePunctuation lists the Chinese punctuation allowed in names, besides Chinese characters.
var chinesePunctuation = map[rune]bool{
	'、': true, '。': true, '〃': true, '〈': true, '〉': true, '《': true, '》': true, '「': true,
	'」': true, '『': true, '』': true, '【': true, '】': true, '〔': true, '〕': true, '〖': true,
	'〗': true, '〘': true, '〙': true, '〚': true, '〛': true, '〜': true, '〝': true, '〞': true,
	'〟': true, '！': true, '（': true, '）': true, '，': true, '：': true, '；': true, '？': true,
	'～': true, '—': true, '…': true, '‘': true, '’': true, '“': true, '”': true, '·': true,
}

var reservedNames = map[string]bool{"CON": true, "PRN": true, "AUX": true, "NUL": true}

func init() {
	for i := 1; i <= 9; i++ {
		reservedNames["COM"+strconv.Itoa(i)] = true
		reservedNames["LPT"+strconv.Itoa(i)] = true
	}
}

// AllowedRune reports whether a character may appear in a name.
func AllowedRune(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		return true
	case r == ' ', r == '-', r == '_', r == '.', r == '(', r == ')':
		return true
	case unicode.Is(unicode.Han, r):
		return true
	}
	return chinesePunctuation[r]
}

// ValidateName checks one file or folder name against the naming rules.
func ValidateName(name string, maxChars int) *NameError {
	if name == "" || strings.TrimSpace(name) == "" {
		return &NameError{"name_empty", "A name is required", "MID-20261130-62", nil}
	}
	if !utf8.ValidString(name) {
		return &NameError{"name_bad_char", "The name has characters that are not allowed", "MID-20261130-65", []string{"char", "?"}}
	}
	if n := utf8.RuneCountInString(name); n > maxChars {
		return &NameError{"name_too_long", "The name has " + strconv.Itoa(n) + " characters; at most " + strconv.Itoa(maxChars) + " are allowed",
			"MID-20261130-69", []string{"count", strconv.Itoa(n), "max", strconv.Itoa(maxChars)}}
	}
	for _, r := range name {
		if !AllowedRune(r) {
			return &NameError{"name_bad_char", "“" + string(r) + "” is not allowed in file names", "MID-20261130-73", []string{"char", string(r)}}
		}
	}
	if strings.HasPrefix(name, ".") {
		return &NameError{"name_dot_start", "A name must not start with a dot", "MID-20261130-77", nil}
	}
	if strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
		return &NameError{"name_bad_end", "A name must not end with a dot or a space", "MID-20261130-80", nil}
	}
	stem := name
	if i := strings.IndexByte(stem, '.'); i >= 0 {
		stem = stem[:i]
	}
	if reservedNames[strings.ToUpper(strings.TrimSpace(stem))] {
		return &NameError{"name_reserved", "“" + stem + "” is a name that Windows reserves", "MID-20261130-87", []string{"name", stem}}
	}
	return nil
}

// ValidatePathLength checks the length of a path inside Cloud Files or a shared root.
func ValidatePathLength(p string, maxChars int) *NameError {
	if n := utf8.RuneCountInString(p); n > maxChars {
		return &NameError{"path_too_long", "The path has " + strconv.Itoa(n) + " characters; at most " + strconv.Itoa(maxChars) + " are allowed",
			"MID-20261130-96", []string{"count", strconv.Itoa(n), "max", strconv.Itoa(maxChars)}}
	}
	return nil
}

// SameName reports whether two names are the same ignoring capitals.
func SameName(a, b string) bool { return strings.EqualFold(a, b) }

// IgnoredName reports whether a name is never synced: it starts with a dot or matches one of the
// patterns (path.Match syntax, compared without regard to capitals).
func IgnoredName(name string, patterns []string) bool {
	if strings.HasPrefix(name, ".") {
		return true
	}
	lower := strings.ToLower(name)
	for _, p := range patterns {
		if ok, _ := path.Match(strings.ToLower(p), lower); ok {
			return true
		}
	}
	return false
}

// IgnoredPath reports whether any part of a slash-separated path is ignored.
func IgnoredPath(p string, patterns []string) bool {
	for _, part := range strings.Split(p, "/") {
		if part != "" && IgnoredName(part, patterns) {
			return true
		}
	}
	return false
}
