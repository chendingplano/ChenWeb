package syncrules

import (
	"regexp"
	"strconv"
	"strings"
)

// Release files of the Cloud File driver (openspec cloud-file-driver, sync-driver-distribution).
// A release file is named semos-sync-<version>-<os>-<arch>, with .exe for Windows; <version> is
// MAJOR.MINOR.PATCH. SHA256SUMS lists "<sha256>  <file name>" per line, and SHA256SUMS.sig holds
// the base64 Ed25519 signature of SHA256SUMS made with the SemOS release key. The server lists
// and serves them; the driver's updater checks them. Both parse names here.

const (
	// SumsFile and SigFile are the names of the checksum list and its signature.
	SumsFile = "SHA256SUMS"
	SigFile  = "SHA256SUMS.sig"
)

var releaseName = regexp.MustCompile(`^semos-sync-(\d+\.\d+\.\d+)-(darwin|linux|windows)-(amd64|arm64)(\.exe)?$`)

// Release is one release file's version, system and architecture.
type Release struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	OS      string `json:"os"`
	Arch    string `json:"arch"`
}

// ReleaseName returns the file name of a release.
func ReleaseName(version, goos, goarch string) string {
	n := "semos-sync-" + version + "-" + goos + "-" + goarch
	if goos == "windows" {
		n += ".exe"
	}
	return n
}

// ParseReleaseName reads a release file name; ok is false for any other name. A Windows file
// must end in .exe and no other may.
func ParseReleaseName(name string) (Release, bool) {
	m := releaseName.FindStringSubmatch(name)
	if m == nil || (m[2] == "windows") != (m[4] == ".exe") {
		return Release{}, false
	}
	return Release{Name: name, Version: m[1], OS: m[2], Arch: m[3]}, true
}

// CompareVersions compares two MAJOR.MINOR.PATCH versions: -1, 0 or 1. A version that does not
// parse counts as older than any that does.
func CompareVersions(a, b string) int {
	pa, okA := versionParts(a)
	pb, okB := versionParts(b)
	switch {
	case !okA && !okB:
		return 0
	case !okA:
		return -1
	case !okB:
		return 1
	}
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			if pa[i] < pb[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

func versionParts(v string) ([3]int, bool) {
	var out [3]int
	parts := strings.Split(strings.TrimPrefix(v, "v"), ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

var sumLine = regexp.MustCompile(`^([0-9a-f]{64}) [ *](\S+)$`)

// ParseSums reads a SHA256SUMS text into file name → sha256. Lines that are not
// "<sha256>  <name>" are skipped.
func ParseSums(text string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		if m := sumLine.FindStringSubmatch(strings.TrimRight(line, "\r")); m != nil {
			out[m[2]] = m[1]
		}
	}
	return out
}
