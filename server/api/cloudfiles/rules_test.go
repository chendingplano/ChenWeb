package cloudfiles

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateName(t *testing.T) {
	long := strings.Repeat("报", 81)
	cases := []struct {
		name string
		code string
	}{
		{"plan.md", ""},
		{"报告（初稿）.md", ""},
		{"Report v2 (final)_x-y.md", ""},
		{"résumé.md", "name_bad_char"},
		{"a:b.txt", "name_bad_char"},
		{"a/b", "name_bad_char"},
		{".env", "name_dot_start"},
		{"notes.", "name_bad_end"},
		{"notes ", "name_bad_end"},
		{"con.txt", "name_reserved"},
		{"LPT1", "name_reserved"},
		{"Com9.tar.gz", "name_reserved"},
		{"console.txt", ""},
		{"", "name_empty"},
		{long, "name_too_long"},
		{strings.Repeat("报", 80), ""},
	}
	for _, tc := range cases {
		err := ValidateName(tc.name, 80)
		got := ""
		if err != nil {
			got = err.Code
			if !strings.Contains(err.Msg, "(MID-20261130-") {
				t.Errorf("%q: message %q has no message ID", tc.name, err.Msg)
			}
		}
		if got != tc.code {
			t.Errorf("ValidateName(%q) = %q, want %q", tc.name, got, tc.code)
		}
	}
	if err := ValidateName("résumé.md", 80); err.Params["char"] != "é" {
		t.Errorf("bad char param = %q", err.Params["char"])
	}
}

func TestValidatePathLength(t *testing.T) {
	if ValidatePathLength(strings.Repeat("a", 200), 200) != nil {
		t.Fatal("200 characters must pass")
	}
	if err := ValidatePathLength(strings.Repeat("a", 201), 200); err == nil || err.Code != "path_too_long" {
		t.Fatalf("201 characters: %v", err)
	}
}

func TestCleanRelPath(t *testing.T) {
	good := map[string]string{"": "", "notes": "notes", "notes/plan.md": "notes/plan.md", "notes/": "notes", `a\b`: "a/b"}
	for in, want := range good {
		got, err := CleanRelPath(in)
		if err != nil || got != want {
			t.Errorf("CleanRelPath(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"../1043/salary.xlsx", "/etc/passwd", "a//b", "a/./b", "a/../b", ".env", "notes/.git/config", "a\x00b"} {
		if _, err := CleanRelPath(in); err == nil {
			t.Errorf("CleanRelPath(%q) accepted", in)
		}
	}
}

func TestHiddenPath(t *testing.T) {
	hide := []string{"*.local.toml", "node_modules"}
	if !hiddenPath("web/node_modules/x.js", hide) || !hiddenPath("config.local.toml", hide) || !hiddenPath("a/.git", hide) {
		t.Fatal("hidden paths not detected")
	}
	if hiddenPath("web/src/app.ts", hide) || hiddenPath("", hide) {
		t.Fatal("visible path reported hidden")
	}
}

func TestContained(t *testing.T) {
	base := t.TempDir()
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Join(base, "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(base, "escape")); err != nil {
		t.Fatal(err)
	}
	if err := contained(base, filepath.Join(base, "notes", "new.md")); err != nil {
		t.Errorf("a new file inside: %v", err)
	}
	if err := contained(base, filepath.Join(base, "escape")); err == nil || err.Code != "path_outside" {
		t.Errorf("a link pointing outside: %v", err)
	}
	if err := contained(base, filepath.Join(base, "escape", "x.txt")); err == nil {
		t.Error("a file behind a link pointing outside was accepted")
	}
}

func grant(root int64, path, ptype, principal, level string, sub bool) Grant {
	return Grant{RootID: root, Path: path, PrincipalType: ptype, Principal: principal, AccessLevel: level, IncludeSubfolders: sub}
}

func TestLevelFor(t *testing.T) {
	u := Caller{UserID: "u1", Roles: []string{"reviewer"}, ValidRoles: []string{"reviewer", "engineer", "admin"}}
	grants := []Grant{
		grant(1, "Projects", "user", "u1", "view", false),
		grant(1, "Specs", "role", "reviewer", "edit", true),
		grant(1, "Specs", "user", "u1", "own", false),
		grant(1, "Other", "user", "u2", "own", true),
		grant(1, "Eng", "role", "engineer", "edit", true),
	}
	cases := []struct {
		rel   string
		isDir bool
		want  Level
	}{
		{"Projects", true, LevelView},
		{"Projects/a.md", false, LevelView},
		{"Projects/old", true, LevelNone},
		{"Projects/old/b.md", false, LevelNone},
		{"Specs", true, LevelOwn},
		{"Specs/deep/x.md", false, LevelEdit},
		{"Other/x.md", false, LevelNone},
		{"Eng/x.md", false, LevelNone},
		{"Unrelated.md", false, LevelNone},
	}
	for _, tc := range cases {
		if got := LevelFor(u, grants, tc.rel, tc.isDir); got != tc.want {
			t.Errorf("LevelFor(%q) = %v, want %v", tc.rel, got, tc.want)
		}
	}
	if got := recursiveLevel(u, grants, "Projects"); got != LevelNone {
		t.Errorf("recursiveLevel without subfolders = %v", got)
	}
	if got := recursiveLevel(u, grants, "Specs/deep"); got != LevelEdit {
		t.Errorf("recursiveLevel with subfolders = %v", got)
	}
	// Administrators get nothing from being administrators.
	admin := Caller{UserID: "boss", Roles: []string{"admin"}, ValidRoles: u.ValidRoles}
	if got := LevelFor(admin, grants, "Specs/x.md", false); got != LevelNone {
		t.Errorf("admin level = %v", got)
	}
}

func TestCompileLimit(t *testing.T) {
	u := Caller{UserID: "u1"}
	grants := []Grant{grant(1, "Projects", "user", "u1", "view", true), grant(1, "Projects/Specs", "user", "u1", "edit", true), grant(1, "Flat", "user", "u1", "view", false)}
	if limit, ok := compileLimit(u, grants, "Projects/Specs/a.typ"); !ok || limit != "Projects" {
		t.Errorf("compileLimit = %q, %v", limit, ok)
	}
	if _, ok := compileLimit(u, grants, "Flat/a.typ"); ok {
		t.Error("a folder shared without subfolders must not be a compile limit")
	}
}

func TestTopEntries(t *testing.T) {
	u := Caller{UserID: "u1", Roles: []string{"engineer"}, ValidRoles: []string{"engineer"}}
	grants := []Grant{
		grant(1, "Projects", "user", "u1", "edit", true),
		grant(1, "Projects/Specs", "role", "engineer", "own", true),
		grant(1, "Flat", "user", "u1", "view", false),
		grant(1, "Flat/sub", "user", "u1", "view", false),
		grant(1, "Flat/file.md", "user", "u1", "edit", false),
		grant(2, "", "user", "u1", "own", true),
		grant(1, "Hidden", "user", "u9", "own", true),
	}
	dirs := map[string]bool{"Projects": true, "Projects/Specs": true, "Flat": true, "Flat/sub": true, "": true}
	entries := TopEntries(u, grants, map[int64]string{1: "Shared", 2: "Team"}, func(root int64, rel string) bool { return dirs[rel] })
	names := []string{}
	for _, e := range entries {
		names = append(names, e.Name+":"+e.Level)
	}
	got := strings.Join(names, ",")
	if got != "Flat:view,Projects:edit,sub:view,Team:own" {
		t.Errorf("TopEntries = %s", got)
	}
}
