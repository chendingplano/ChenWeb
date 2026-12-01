package cloudfiles

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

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

func allowedNameRune(r rune) bool {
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
func ValidateName(name string, maxChars int) *apiError {
	if name == "" || strings.TrimSpace(name) == "" {
		return badRequest("name_empty", "A name is required", "MID-20261130-43")
	}
	if !utf8.ValidString(name) {
		return badRequest("name_bad_char", "The name has characters that are not allowed", "MID-20261130-46", "char", "?")
	}
	if n := utf8.RuneCountInString(name); n > maxChars {
		return badRequest("name_too_long", "The name has "+strconv.Itoa(n)+" characters; at most "+strconv.Itoa(maxChars)+" are allowed",
			"MID-20261130-50", "count", strconv.Itoa(n), "max", strconv.Itoa(maxChars))
	}
	for _, r := range name {
		if !allowedNameRune(r) {
			return badRequest("name_bad_char", "“"+string(r)+"” is not allowed in file names", "MID-20261130-54", "char", string(r))
		}
	}
	if strings.HasPrefix(name, ".") {
		return badRequest("name_dot_start", "A name must not start with a dot", "MID-20261130-58")
	}
	if strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
		return badRequest("name_bad_end", "A name must not end with a dot or a space", "MID-20261130-61")
	}
	stem := name
	if i := strings.IndexByte(stem, '.'); i >= 0 {
		stem = stem[:i]
	}
	if reservedNames[strings.ToUpper(strings.TrimSpace(stem))] {
		return badRequest("name_reserved", "“"+stem+"” is a name that Windows reserves", "MID-20261130-68", "name", stem)
	}
	return nil
}

// ValidatePathLength checks the length of a path inside Cloud Files or a shared root.
func ValidatePathLength(p string, maxChars int) *apiError {
	if n := utf8.RuneCountInString(p); n > maxChars {
		return badRequest("path_too_long", "The path has "+strconv.Itoa(n)+" characters; at most "+strconv.Itoa(maxChars)+" are allowed",
			"MID-20261130-77", "count", strconv.Itoa(n), "max", strconv.Itoa(maxChars))
	}
	return nil
}

// sameName reports whether two names are the same ignoring capitals.
func sameName(a, b string) bool { return strings.EqualFold(a, b) }
