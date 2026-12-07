package app

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/zalando/go-keyring"

	"github.com/chendingplano/deepdoc/server/syncdriver/client"
	"github.com/chendingplano/deepdoc/server/syncdriver/ui"
)

const testKey = "sfk_0123456789abcdef_secret"

// signInServer answers /sync/login and /sync/token as the server does.
func signInServer(t *testing.T, challenge func() string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in map[string]string
		_ = json.NewDecoder(r.Body).Decode(&in)
		ok := false
		switch r.URL.Path {
		case "/api/v1/sync/login":
			ok = in["identifier"] == "ann@example.com" && in["password"] == "right password"
		case "/api/v1/sync/token":
			sum := sha256.Sum256([]byte(in["verifier"]))
			ok = in["code"] == "CODE42" && challenge != nil && base64.RawURLEncoding.EncodeToString(sum[:]) == challenge()
		}
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]string{"code": "sign_in_refused", "error": "refused"})
			return
		}
		_ = json.NewEncoder(w).Encode(client.NewDevice{Key: testKey, Device: client.Device{ID: 9, Name: in["device_name"]}})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func newTerm(input string, out *bytes.Buffer, pw string) *Term {
	return &Term{In: bufio.NewReader(strings.NewReader(input)), Out: out, Lang: ui.En,
		ReadPassword: func() (string, error) { return pw, nil }}
}

func TestPasswordSignInStoresKeyInSystemStore(t *testing.T) {
	keyring.MockInit()
	dir := t.TempDir()
	srv := signInServer(t, nil)
	var out bytes.Buffer
	folder := filepath.Join(t.TempDir(), "SemOS")
	err := Login(context.Background(), dir, LoginOptions{Server: srv.URL, Folder: folder, Name: "linux96", Terminal: true},
		newTerm("y\nann@example.com\n", &out, "right password"))
	if err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "plain http") {
		t.Fatal("no warning for plain http")
	}
	key, where, err := KeyStore{Dir: dir, Account: srv.URL}.Load()
	if err != nil || key != testKey || where != StoreSystem {
		t.Fatalf("key %q in %q: %v", key, where, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "device-key")); err == nil {
		t.Fatal("key also written to a file")
	}
	cfg, _ := LoadConfig(dir)
	if cfg.Server != srv.URL || cfg.Folder != folder || cfg.DeviceID != 9 || cfg.DeviceName != "linux96" {
		t.Fatalf("config = %+v", cfg)
	}
	assertNoSecret(t, dir, testKey, "right password")
}

func TestSignInStartsSyncingUnlessAskedNotTo(t *testing.T) {
	keyring.MockInit()
	srv := signInServer(t, nil)
	for _, run := range []bool{true, false} {
		var out bytes.Buffer
		started := false
		o := LoginOptions{Server: srv.URL, Folder: t.TempDir(), Terminal: true}
		if run {
			o.Run = func() error { started = true; return nil }
		}
		if err := Login(context.Background(), t.TempDir(), o, newTerm("y\nann@example.com\n", &out, "right password")); err != nil {
			t.Fatalf("%v\n%s", err, out.String())
		}
		if started != run {
			t.Fatalf("run=%v: started=%v", run, started)
		}
		if hint := strings.Contains(out.String(), "semos-sync run"); hint == run {
			t.Fatalf("run=%v: start hint shown=%v\n%s", run, hint, out.String())
		}
	}
}

func TestKeyFallsBackToPrivateFile(t *testing.T) {
	keyring.MockInitWithError(errors.New("no secret service"))
	dir := t.TempDir()
	where, err := KeyStore{Dir: dir, Account: "https://semos.example"}.Save(testKey)
	if err != nil || where != StoreFile {
		t.Fatalf("saved to %q: %v", where, err)
	}
	fi, err := os.Stat(filepath.Join(dir, "device-key"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("key file mode: %v %v", fi.Mode(), err)
	}
	key, w, _ := KeyStore{Dir: dir, Account: "https://semos.example"}.Load()
	if key != testKey || w != StoreFile {
		t.Fatalf("loaded %q from %q", key, w)
	}
	if err := (KeyStore{Dir: dir, Account: "https://semos.example"}).Delete(); err != nil {
		t.Fatal(err)
	}
	if key, _, _ := (KeyStore{Dir: dir, Account: "https://semos.example"}).Load(); key != "" {
		t.Fatal("key still there after Delete")
	}
}

func TestWrongPasswordStoresNothingAndMentionsCode(t *testing.T) {
	keyring.MockInit()
	dir := t.TempDir()
	srv := signInServer(t, nil)
	var out bytes.Buffer
	err := Login(context.Background(), dir, LoginOptions{Server: srv.URL, Folder: t.TempDir(), Terminal: true},
		newTerm("y\nann@example.com\n", &out, "wrong"))
	var ue UserError
	if !errors.As(err, &ue) || !strings.Contains(ue.Msg, "--code") {
		t.Fatalf("got %v", err)
	}
	if key, _, _ := (KeyStore{Dir: dir, Account: srv.URL}).Load(); key != "" {
		t.Fatal("a key was stored")
	}
	if cfg, _ := LoadConfig(dir); cfg.Server != "" {
		t.Fatal("config was written")
	}
}

func TestCodeSignInUsesPKCE(t *testing.T) {
	keyring.MockInit()
	dir := t.TempDir()
	var mu sync.Mutex
	var challenge string
	srv := signInServer(t, func() string { mu.Lock(); defer mu.Unlock(); return challenge })
	r, w, _ := os.Pipe()
	defer r.Close()
	out := &syncBuffer{}
	tm := &Term{In: bufio.NewReader(r), Out: out, Lang: ui.En}
	done := make(chan error, 1)
	go func() {
		done <- Login(context.Background(), dir, LoginOptions{Server: srv.URL, Folder: t.TempDir(), Code: true}, tm)
	}()
	// Wait for the link, take the challenge from it, then "paste" the code.
	link := regexp.MustCompile(`http://\S+/sync/authorize\?\S+`)
	for !link.MatchString(out.String()) {
		select {
		case err := <-done:
			t.Fatalf("login ended early: %v\n%s", err, out.String())
		default:
		}
	}
	u, _ := url.Parse(link.FindString(out.String()))
	if u.Query().Get("mode") != "code" {
		t.Fatalf("link %s is not code mode", u)
	}
	mu.Lock()
	challenge = u.Query().Get("challenge")
	mu.Unlock()
	_, _ = w.WriteString("CODE42\n")
	w.Close()
	if err := <-done; err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if key, _, _ := (KeyStore{Dir: dir, Account: srv.URL}).Load(); key != testKey {
		t.Fatal("no key after code sign-in")
	}
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}
func (s *syncBuffer) String() string { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

func TestCallbackAcceptsOnlyItsState(t *testing.T) {
	cb, err := startCallback("right-state", ui.En)
	if err != nil {
		t.Fatal(err)
	}
	defer cb.srv.Close()
	base := "http://127.0.0.1:" + strconv.Itoa(cb.port) + "/callback?"
	res, err := http.Get(base + url.Values{"state": {"other"}, "code": {"stolen"}}.Encode())
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusBadRequest || len(cb.got) != 0 {
		t.Fatalf("wrong state accepted: %d", res.StatusCode)
	}
	res, err = http.Get(base + url.Values{"state": {"right-state"}, "code": {"good"}}.Encode())
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if code := <-cb.got; code != "good" {
		t.Fatalf("code = %q", code)
	}
}

// assertNoSecret checks that no file in the config folder (logs, config, record) holds a secret,
// except the key file, which exists only when there is no password store.
func assertNoSecret(t *testing.T, dir string, secrets ...string) {
	t.Helper()
	_ = filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
		if err != nil || fi.IsDir() || filepath.Base(p) == "device-key" {
			return nil
		}
		b, _ := os.ReadFile(p)
		for _, s := range secrets {
			if bytes.Contains(b, []byte(s)) {
				t.Errorf("%s contains a secret", p)
			}
		}
		return nil
	})
}

func TestLogsNeverHoldTheKey(t *testing.T) {
	keyring.MockInit()
	dir := t.TempDir()
	log := SetupLogging(dir)
	srv := signInServer(t, nil)
	var out bytes.Buffer
	if err := Login(context.Background(), dir, LoginOptions{Server: srv.URL, Folder: t.TempDir(), Terminal: true},
		newTerm("y\nann@example.com\n", &out, "right password")); err != nil {
		t.Fatal(err)
	}
	log.Info("a line after sign-in", "loc", "MID-20261207-99")
	if entries, _ := os.ReadDir(filepath.Join(dir, "logs")); len(entries) == 0 {
		t.Fatal("nothing logged to the config folder")
	}
	assertNoSecret(t, dir, testKey, "right password")
}

func TestServiceFiles(t *testing.T) {
	p, c := serviceFile("darwin", "/Users/ann/bin/semos-sync", "/Users/ann", "/Users/ann/Library/Application Support/semos-sync")
	if p != "/Users/ann/Library/LaunchAgents/com.semos.sync.plist" || !strings.Contains(c, "<key>KeepAlive</key><true/>") ||
		!strings.Contains(c, "<string>/Users/ann/bin/semos-sync</string>") || !strings.Contains(c, "SEMOS_SYNC_SERVICE") {
		t.Fatalf("launch agent %s:\n%s", p, c)
	}
	p, c = serviceFile("linux", "/home/ann/bin/semos-sync", "/home/ann", "/home/ann/.config/semos-sync")
	if p != "/home/ann/.config/systemd/user/semos-sync.service" || !strings.Contains(c, "Restart=always") ||
		!strings.Contains(c, "ExecStart=/home/ann/bin/semos-sync run") || !strings.Contains(c, "WantedBy=default.target") {
		t.Fatalf("unit %s:\n%s", p, c)
	}
	_, c = serviceFile("windows", `C:\Users\ann\semos-sync.exe`, `C:\Users\ann`, "")
	if !strings.Contains(c, `start "" /min "C:\Users\ann\semos-sync.exe" run`) {
		t.Fatalf("startup file:\n%s", c)
	}
}

func TestExitCodes(t *testing.T) {
	t.Setenv("SEMOS_SYNC_CONFIG_DIR", t.TempDir())
	var out, errOut bytes.Buffer
	if code := Main([]string{"--describe"}, strings.NewReader(""), &out, &errOut); code != ExitOK || !json.Valid(out.Bytes()) {
		t.Fatalf("--describe: %d %s", code, out.String())
	}
	if code := Main([]string{"lock"}, strings.NewReader(""), &out, &errOut); code != ExitUsage {
		t.Fatalf("lock without a path: %d", code)
	}
	if code := Main([]string{"login", "--bogus"}, strings.NewReader(""), &out, &errOut); code != ExitUsage {
		t.Fatalf("unknown flag: %d", code)
	}
	errOut.Reset()
	if code := Main([]string{"pause"}, strings.NewReader(""), &out, &errOut); code != ExitError || !strings.Contains(errOut.String(), "not running") {
		t.Fatalf("pause with no driver: %d %s", code, errOut.String())
	}
}
