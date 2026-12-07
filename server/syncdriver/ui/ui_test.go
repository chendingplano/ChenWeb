package ui

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/chendingplano/deepdoc/server/syncdriver/client"
	"github.com/chendingplano/deepdoc/server/syncdriver/state"
)

func TestBothLanguagesComplete(t *testing.T) {
	for key := range messages[En] {
		if messages[Zh][key] == "" {
			t.Errorf("%s has no Chinese text", key)
		}
	}
	for key := range messages[Zh] {
		if messages[En][key] == "" {
			t.Errorf("%s has no English text", key)
		}
	}
	params := regexp.MustCompile(`\{[a-z]+\}`)
	for key, en := range messages[En] {
		a, b := params.FindAllString(en, -1), params.FindAllString(messages[Zh][key], -1)
		if strings.Join(sortedCopy(a), ",") != strings.Join(sortedCopy(b), ",") {
			t.Errorf("%s: parameters differ: %v vs %v", key, a, b)
		}
	}
}

func sortedCopy(s []string) []string {
	out := append([]string(nil), s...)
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

// TestEveryKeyUsedExists checks the keys the page and the Go code ask for, including the ones built
// from codes (notice_*, act_*, status_state_*, kind_*, level_*).
func TestEveryKeyUsedExists(t *testing.T) {
	used := map[string]bool{}
	for _, m := range regexp.MustCompile(`data-m[pl]?="([a-z_]+)"|M\('([a-z_]+)'`).FindAllStringSubmatch(pageHTML, -1) {
		used[m[1]+m[2]] = true
	}
	files, _ := filepath.Glob("../app/*.go")
	files2, _ := filepath.Glob("*.go")
	for _, f := range append(files, files2...) {
		if strings.HasSuffix(f, "_test.go") || strings.HasSuffix(f, "messages.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		for _, m := range regexp.MustCompile(`(?:T|Say|ask)\((?:[a-zA-Z.]+, )?"([a-z_]+)"`).FindAllStringSubmatch(string(b), -1) {
			used[m[1]] = true
		}
	}
	for _, code := range []string{"conflict", "refused", "special_file", "type_clash", "view_only", "view_only_restored",
		"delete_refused", "folder_missing", "recovered", "folder_removed", "lock_ending", "update_failed", "update_refused", "revoked"} {
		used["notice_"+code] = true
	}
	for _, k := range []string{"sent", "fetched", "moved", "deleted", "trashed", "conflict", "refused", "folder", "recovered"} {
		used["act_"+k] = true
	}
	for _, s := range []string{"starting", "synced", "syncing", "paused", "offline", "error", "signed_out"} {
		used["status_state_"+s] = true
	}
	for _, k := range []string{"kind_send", "kind_fetch", "level_view", "level_edit", "level_owner"} {
		used[k] = true
	}
	if len(used) < 60 {
		t.Fatalf("found only %d keys; the scan is broken", len(used))
	}
	for k := range used {
		if strings.HasSuffix(k, "_") {
			continue // a prefix joined with a code; the codes are listed above
		}
		if _, ok := messages[En][k]; !ok {
			t.Errorf("message %q is used but not in the table", k)
		}
	}
}

// TestPageHasNoHardCodedText fails on text written in the page's markup instead of the table.
func TestPageHasNoHardCodedText(t *testing.T) {
	markup := regexp.MustCompile(`(?s)<script>.*?</script>|<style>.*?</style>|\{\{[^}]*\}\}`).ReplaceAllString(pageHTML, "")
	for _, m := range regexp.MustCompile(`>([^<]*)<`).FindAllStringSubmatch(markup, -1) {
		if regexp.MustCompile(`\p{L}`).MatchString(m[1]) {
			t.Errorf("hard-coded text in page.html: %q", strings.TrimSpace(m[1]))
		}
	}
	for _, m := range regexp.MustCompile(`(?:placeholder|title|aria-label|alt)="([^"]*)"`).FindAllStringSubmatch(markup, -1) {
		t.Errorf("hard-coded attribute text in page.html: %q", m[1])
	}
}

type stubBackend struct{ paused bool }

func (s *stubBackend) Status() StatusView { return StatusView{Version: "1.0.0"} }
func (s *stubBackend) Activity(context.Context, int64, int) ([]state.Activity, error) {
	return nil, nil
}
func (s *stubBackend) Notices(context.Context, int) ([]state.Notice, error) { return nil, nil }
func (s *stubBackend) History(context.Context, int64, int) (*client.HistoryPage, error) {
	return &client.HistoryPage{}, nil
}
func (s *stubBackend) Folders() []client.SharedFolder                       { return nil }
func (s *stubBackend) SetFolder(context.Context, int64, string, bool) error { return nil }
func (s *stubBackend) Locks() []LockView                                    { return nil }
func (s *stubBackend) Lock(context.Context, string, int, bool) (*client.Lock, error) {
	return &client.Lock{}, nil
}
func (s *stubBackend) Unlock(context.Context, string) error             { return nil }
func (s *stubBackend) Pause()                                           { s.paused = true }
func (s *stubBackend) Resume()                                          {}
func (s *stubBackend) OpenFolder() error                                { return nil }
func (s *stubBackend) SignOut(context.Context) error                    { return nil }
func (s *stubBackend) Quit()                                            {}
func (s *stubBackend) Update(context.Context, bool) (UpdateView, error) { return UpdateView{}, nil }
func (s *stubBackend) SetUpdates(bool) error                            { return nil }
func (s *stubBackend) MoveFolder(context.Context, string) error         { return nil }
func (s *stubBackend) Reload(context.Context) error                     { return nil }

func TestPageNeedsTheToken(t *testing.T) {
	b := &stubBackend{}
	s := &Server{B: b, Lang: Zh, Token: NewToken()}
	h := s.Handler()
	do := func(method, target string, mod func(*http.Request)) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, target, nil)
		if mod != nil {
			mod(r)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := do("POST", "/api/pause", nil); w.Code != http.StatusUnauthorized || b.paused {
		t.Fatalf("pause without token: %d, paused=%v", w.Code, b.paused)
	}
	if w := do("GET", "/", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("page without token: %d", w.Code)
	}
	if w := do("GET", "/?t=wrong", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("page with a wrong token: %d", w.Code)
	}
	w := do("GET", "/?t="+s.Token, nil)
	if w.Code != http.StatusSeeOther || len(w.Result().Cookies()) != 1 {
		t.Fatalf("token link: %d %v", w.Code, w.Result().Cookies())
	}
	cookie := w.Result().Cookies()[0]
	page := do("GET", "/", func(r *http.Request) { r.AddCookie(cookie) })
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "SemOS 同步") {
		t.Fatalf("page with cookie: %d", page.Code)
	}
	if w := do("POST", "/api/pause", func(r *http.Request) { r.AddCookie(cookie); r.Header.Set("Origin", "https://evil.example") }); w.Code != http.StatusForbidden || b.paused {
		t.Fatalf("pause from another site: %d", w.Code)
	}
	if w := do("POST", "/api/pause", func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+s.Token) }); w.Code != http.StatusOK || !b.paused {
		t.Fatalf("pause with token: %d", w.Code)
	}
}

func TestTrayIconsDiffer(t *testing.T) {
	seen := map[string]string{}
	for _, s := range []string{"synced", "syncing", "paused", "offline"} {
		png := string(trayIcon(s))
		for other, p := range seen {
			if p == png {
				t.Errorf("%s and %s share an icon", s, other)
			}
		}
		seen[s] = png
	}
}
