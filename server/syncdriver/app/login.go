package app

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/chendingplano/deepdoc/server/syncdriver/client"
	"github.com/chendingplano/deepdoc/server/syncdriver/state"
	"github.com/chendingplano/deepdoc/server/syncdriver/ui"
)

// Term is the terminal the commands talk through.
type Term struct {
	In           *bufio.Reader
	Out          io.Writer
	Lang         string
	ReadPassword func() (string, error) // nil: the real terminal, without echo
}

// T returns a message in the terminal's language.
func (t *Term) T(key string, params ...string) string { return ui.T(t.Lang, key, params...) }

// Say prints a message and a new line.
func (t *Term) Say(key string, params ...string) { fmt.Fprintln(t.Out, t.T(key, params...)) }

func (t *Term) ask(key string, params ...string) (string, error) {
	fmt.Fprint(t.Out, t.T(key, params...))
	line, err := t.In.ReadString('\n')
	if err != nil && line == "" {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

func (t *Term) password() (string, error) {
	fmt.Fprint(t.Out, t.T("login_password_prompt"))
	if t.ReadPassword != nil {
		return t.ReadPassword()
	}
	if term.IsTerminal(int(os.Stdin.Fd())) {
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(t.Out)
		return string(b), err
	}
	line, err := t.In.ReadString('\n')
	if err != nil && line == "" {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

// UserError is a failure explained to the user in their language; the command exits 1.
type UserError struct{ Msg string }

func (e UserError) Error() string { return e.Msg }

// LoginOptions are login's flags.
type LoginOptions struct {
	Server   string
	Folder   string
	Name     string
	Terminal bool // email and password even on a desktop
	Code     bool // approve on another computer and paste the code
	// Run starts syncing after a successful sign-in when no sync program is running yet (the
	// command sets it to start `semos-sync run`). Nil: only sign in and say how to start.
	Run func() error
}

func userAgent() string {
	return "semos-sync/" + Version + " (" + runtime.GOOS + "/" + runtime.GOARCH + ")"
}

func pkce() (verifier, challenge string) {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	verifier = base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(verifier))
	return verifier, base64.RawURLEncoding.EncodeToString(sum[:])
}

func randomState() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func normalizeServer(s string) (string, error) {
	s = strings.TrimRight(strings.TrimSpace(s), "/")
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", ui.UsageError{Msg: "the server address must start with https:// or http:// (MID-20261207-04)"}
	}
	return s, nil
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	return p
}

// Login signs this computer in and stores its device key. A desktop gets the sign-in window; a
// terminal gets email and password, or --code.
func Login(ctx context.Context, dir string, opt LoginOptions, t *Term) error {
	cfg, err := LoadConfig(dir)
	if err != nil {
		return err
	}
	server := opt.Server
	for _, s := range []string{ServerURL, cfg.Server} {
		if server == "" {
			server = s
		}
	}
	if server == "" {
		if server, err = t.ask("login_server_prompt"); err != nil {
			return err
		}
	}
	if server, err = normalizeServer(server); err != nil {
		return err
	}
	folder := opt.Folder
	if folder == "" {
		def := cfg.Folder
		if def == "" {
			home, _ := os.UserHomeDir()
			def = filepath.Join(home, "SemOS")
		}
		if folder, err = t.ask("login_folder_prompt", "default", def); err != nil {
			return err
		}
		if folder == "" {
			folder = def
		}
	}
	if folder, err = filepath.Abs(expandHome(folder)); err != nil {
		return err
	}
	changed := cfg.Server != "" && (cfg.Server != server || cfg.Folder != folder)
	running := runningDriver(dir) != nil
	if changed && running {
		return UserError{"quit the running sync program before signing in to another server or folder (MID-20261207-59)"}
	}
	name := opt.Name
	if name == "" {
		name = cfg.DeviceName
	}
	if name == "" {
		name, _ = os.Hostname()
	}
	c := &client.Client{BaseURL: server, UserAgent: userAgent()}
	var nd *client.NewDevice
	switch {
	case opt.Code:
		nd, err = codeLogin(ctx, c, server, name, t)
	case opt.Terminal || !ui.DesktopSession():
		nd, err = passwordLogin(ctx, c, server, name, t)
	default:
		nd, err = windowLogin(ctx, c, server, name, t)
	}
	if err != nil {
		return loginError(err, t)
	}
	where, err := KeyStore{Dir: dir, Account: server}.Save(nd.Key)
	if err != nil {
		return err
	}
	if changed {
		// The old record describes another folder or server; starting from it would send deletions.
		db, err := state.Open(filepath.Join(dir, "state.db"))
		if err != nil {
			return err
		}
		err = db.Reset(ctx)
		db.Close()
		if err != nil {
			return err
		}
		if cfg.Server != server {
			_ = KeyStore{Dir: dir, Account: cfg.Server}.Delete()
		}
	}
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return err
	}
	cfg.Server, cfg.Folder, cfg.DeviceName, cfg.DeviceID = server, folder, nd.Device.Name, nd.Device.ID
	if cfg.DeviceName == "" {
		cfg.DeviceName = name
	}
	if err := SaveConfig(dir, cfg); err != nil {
		return err
	}
	t.Say("login_done", "server", server, "device", cfg.DeviceName, "folder", folder)
	if where == StoreSystem {
		t.Say("login_key_system")
	} else {
		t.Say("login_key_file", "file", KeyStore{Dir: dir}.file())
	}
	switch {
	case running:
		_, _ = callDriver(dir, "POST", "/api/reload", nil)
		t.Say("login_reloaded")
	case opt.Run != nil:
		t.Say("login_starting")
		return opt.Run()
	default:
		t.Say("login_next")
	}
	return nil
}

func loginError(err error, t *Term) error {
	switch client.StatusOf(err) {
	case 401:
		return UserError{t.T("login_wrong")}
	case 429:
		var ae *client.APIError
		minutes := "15"
		if errors.As(err, &ae) && ae.Params["minutes"] != "" {
			minutes = ae.Params["minutes"]
		}
		return UserError{t.T("login_throttled", "minutes", minutes)}
	}
	return err
}

func passwordLogin(ctx context.Context, c *client.Client, server, name string, t *Term) (*client.NewDevice, error) {
	if strings.HasPrefix(server, "http://") {
		ok, err := t.ask("login_http_warning")
		if err != nil {
			return nil, err
		}
		if a := strings.ToLower(ok); a != "y" && a != "yes" {
			return nil, UserError{t.T("login_cancelled")}
		}
	}
	email, err := t.ask("login_email_prompt")
	if err != nil {
		return nil, err
	}
	pw, err := t.password()
	if err != nil {
		return nil, err
	}
	return c.PasswordLogin(ctx, email, pw, name, runtime.GOOS)
}

func codeLogin(ctx context.Context, c *client.Client, server, name string, t *Term) (*client.NewDevice, error) {
	verifier, challenge := pkce()
	link := server + "/sync/authorize?" + url.Values{"mode": {"code"}, "challenge": {challenge}}.Encode()
	t.Say("login_code_link", "url", link)
	code, err := t.ask("login_code_prompt")
	if err != nil {
		return nil, err
	}
	if code == "" {
		return nil, UserError{t.T("login_cancelled")}
	}
	return c.Token(ctx, code, verifier, name, runtime.GOOS)
}

// callbackServer waits on 127.0.0.1 for the approval; it accepts only the state it was given.
type callbackServer struct {
	port int
	got  chan string
	srv  *http.Server
}

func startCallback(state, lang string) (*callbackServer, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	cb := &callbackServer{port: ln.Addr().(*net.TCPAddr).Port, got: make(chan string, 1)}
	page := func(w http.ResponseWriter, status int, key string) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
		fmt.Fprintf(w, "<!DOCTYPE html><html><head><meta charset=\"utf-8\"><title>%s</title></head><body style=\"font-family:sans-serif;padding:2em\"><p>%s</p></body></html>",
			html.EscapeString(ui.T(lang, "page_title")), html.EscapeString(ui.T(lang, key)))
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /callback", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("state") != state || q.Get("code") == "" {
			page(w, http.StatusBadRequest, "callback_wrong")
			return
		}
		select {
		case cb.got <- q.Get("code"):
		default:
		}
		page(w, http.StatusOK, "callback_done")
	})
	cb.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = cb.srv.Serve(ln) }()
	return cb, nil
}

func windowLogin(ctx context.Context, c *client.Client, server, name string, t *Term) (*client.NewDevice, error) {
	verifier, challenge := pkce()
	st := randomState()
	cb, err := startCallback(st, t.Lang)
	if err != nil {
		return nil, err
	}
	defer cb.srv.Close()
	link := server + "/sync/authorize?" + url.Values{"port": {strconv.Itoa(cb.port)}, "state": {st}, "challenge": {challenge}}.Encode()
	done := make(chan struct{})
	var code string
	go func() {
		select {
		case code = <-cb.got:
		case <-ctx.Done():
		}
		close(done)
	}()
	t.Say("login_window_opening")
	err = ui.RunWindow(t.T("login_window_title"), link, 480, 680, done)
	switch {
	case errors.Is(err, ui.ErrNoWindow):
		t.Say("login_browser_opening", "url", link)
		_ = ui.OpenBrowser(link)
		<-done
	case err != nil:
		return nil, err
	default:
		select {
		case <-done:
		default:
			return nil, UserError{t.T("login_cancelled")} // the window was closed
		}
	}
	if code == "" {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, UserError{t.T("login_cancelled")}
	}
	return c.Token(ctx, code, verifier, name, runtime.GOOS)
}
