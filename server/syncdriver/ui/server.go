package ui

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"html/template"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/chendingplano/deepdoc/server/syncdriver/client"
	"github.com/chendingplano/deepdoc/server/syncdriver/engine"
	"github.com/chendingplano/deepdoc/server/syncdriver/state"
)

//go:embed page.html
var pageHTML string

var pageTmpl = template.Must(template.New("page").Parse(pageHTML))

// StatusView is the state the page and `semos-sync status` show.
type StatusView struct {
	engine.Status
	Version   string `json:"version"`
	Server    string `json:"server"`
	KeyStore  string `json:"key_store"` // system or file
	KeyFile   string `json:"key_file,omitempty"`
	Updates   bool   `json:"updates"`
	SignedOut bool   `json:"signed_out"`
}

// LockView is a lock on a synced file with its local path.
type LockView struct {
	client.Lock
	Local string `json:"local"`
}

// UpdateView is the answer of an update check.
type UpdateView struct {
	Current   string `json:"current"`
	Available string `json:"available,omitempty"`
	Installed bool   `json:"installed"`
}

// Backend is what the page and the terminal commands act on: the running driver.
type Backend interface {
	Status() StatusView
	Activity(ctx context.Context, after int64, limit int) ([]state.Activity, error)
	Notices(ctx context.Context, limit int) ([]state.Notice, error)
	History(ctx context.Context, before int64, limit int) (*client.HistoryPage, error)
	Folders() []client.SharedFolder
	SetFolder(ctx context.Context, root int64, path string, sync bool) error
	Locks() []LockView
	Lock(ctx context.Context, local string, minutes int, extend bool) (*client.Lock, error)
	Unlock(ctx context.Context, local string) error
	Pause()
	Resume()
	OpenFolder() error
	SignOut(ctx context.Context) error
	Quit()
	Update(ctx context.Context, install bool) (UpdateView, error)
	SetUpdates(on bool) error
	MoveFolder(ctx context.Context, to string) error
	Reload(ctx context.Context) error
}

const cookieName = "semos_sync_t"

// Server serves the local page and its API on 127.0.0.1, only to holders of the session token.
type Server struct {
	B     Backend
	Lang  string
	Token string
	Port  int
	srv   *http.Server
}

// NewToken makes a random session token.
func NewToken() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Start listens on 127.0.0.1 (the given port when free, otherwise any) and serves until Close.
func (s *Server) Start(port int) error {
	ln, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return err
		}
	}
	s.Port = ln.Addr().(*net.TCPAddr).Port
	s.srv = &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = s.srv.Serve(ln) }()
	return nil
}

// Close stops serving.
func (s *Server) Close() error {
	if s.srv == nil {
		return nil
	}
	return s.srv.Close()
}

// URL opens the page and sets the session cookie.
func (s *Server) URL() string {
	return "http://127.0.0.1:" + strconv.Itoa(s.Port) + "/?t=" + s.Token
}

func (s *Server) authorized(r *http.Request) bool {
	t := ""
	if h := r.Header.Get("Authorization"); len(h) > 7 && h[:7] == "Bearer " {
		t = h[7:]
	} else if c, err := r.Cookie(cookieName); err == nil {
		t = c.Value
	}
	return t != "" && subtle.ConstantTimeCompare([]byte(t), []byte(s.Token)) == 1
}

// Handler is the page and its API.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.page)
	api := func(pattern string, h func(w http.ResponseWriter, r *http.Request) (any, error)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if !s.authorized(r) {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			// Requests from web pages must not drive the driver: only same-origin calls (no Origin, or ours).
			if o := r.Header.Get("Origin"); o != "" && o != "http://127.0.0.1:"+strconv.Itoa(s.Port) {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			out, err := h(w, r)
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			if err != nil {
				st := http.StatusInternalServerError
				if ae, ok := err.(*client.APIError); ok && ae.Status >= 400 {
					st = ae.Status
				} else if ue, ok := err.(UsageError); ok {
					st = http.StatusBadRequest
					err = ue
				}
				w.WriteHeader(st)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error(), "code": client.CodeOf(err)})
				return
			}
			if out == nil {
				out = map[string]bool{"ok": true}
			}
			_ = json.NewEncoder(w).Encode(out)
		})
	}
	api("GET /api/status", func(w http.ResponseWriter, r *http.Request) (any, error) { return s.B.Status(), nil })
	api("GET /api/activity", func(w http.ResponseWriter, r *http.Request) (any, error) {
		list, err := s.B.Activity(r.Context(), qInt(r, "after", 0), int(qInt(r, "limit", 100)))
		if list == nil {
			list = []state.Activity{}
		}
		return list, err
	})
	api("GET /api/notices", func(w http.ResponseWriter, r *http.Request) (any, error) {
		list, err := s.B.Notices(r.Context(), int(qInt(r, "limit", 50)))
		if list == nil {
			list = []state.Notice{}
		}
		return list, err
	})
	api("GET /api/history", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return s.B.History(r.Context(), qInt(r, "before", 0), int(qInt(r, "limit", 50)))
	})
	api("GET /api/folders", func(w http.ResponseWriter, r *http.Request) (any, error) {
		list := s.B.Folders()
		if list == nil {
			list = []client.SharedFolder{}
		}
		return list, nil
	})
	api("POST /api/folders", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var in struct {
			Root int64  `json:"root"`
			Path string `json:"path"`
			Sync bool   `json:"sync"`
		}
		if err := readBody(r, &in); err != nil {
			return nil, err
		}
		return nil, s.B.SetFolder(r.Context(), in.Root, in.Path, in.Sync)
	})
	api("GET /api/locks", func(w http.ResponseWriter, r *http.Request) (any, error) {
		list := s.B.Locks()
		if list == nil {
			list = []LockView{}
		}
		return list, nil
	})
	lockCall := func(extend bool) func(w http.ResponseWriter, r *http.Request) (any, error) {
		return func(w http.ResponseWriter, r *http.Request) (any, error) {
			var in struct {
				Path    string `json:"path"`
				Minutes int    `json:"minutes"`
			}
			if err := readBody(r, &in); err != nil {
				return nil, err
			}
			return s.B.Lock(r.Context(), in.Path, in.Minutes, extend)
		}
	}
	api("POST /api/lock", lockCall(false))
	api("POST /api/extend", lockCall(true))
	api("POST /api/unlock", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var in struct {
			Path string `json:"path"`
		}
		if err := readBody(r, &in); err != nil {
			return nil, err
		}
		return nil, s.B.Unlock(r.Context(), in.Path)
	})
	api("POST /api/pause", func(w http.ResponseWriter, r *http.Request) (any, error) { s.B.Pause(); return nil, nil })
	api("POST /api/resume", func(w http.ResponseWriter, r *http.Request) (any, error) { s.B.Resume(); return nil, nil })
	api("POST /api/open-folder", func(w http.ResponseWriter, r *http.Request) (any, error) { return nil, s.B.OpenFolder() })
	api("POST /api/signout", func(w http.ResponseWriter, r *http.Request) (any, error) { return nil, s.B.SignOut(r.Context()) })
	api("POST /api/quit", func(w http.ResponseWriter, r *http.Request) (any, error) {
		go func() { time.Sleep(200 * time.Millisecond); s.B.Quit() }()
		return nil, nil
	})
	api("POST /api/reload", func(w http.ResponseWriter, r *http.Request) (any, error) { return nil, s.B.Reload(r.Context()) })
	api("POST /api/update", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var in struct {
			Install bool `json:"install"`
		}
		if err := readBody(r, &in); err != nil {
			return nil, err
		}
		return s.B.Update(r.Context(), in.Install)
	})
	api("POST /api/settings", func(w http.ResponseWriter, r *http.Request) (any, error) {
		var in struct {
			Updates *bool  `json:"updates"`
			Folder  string `json:"folder"`
		}
		if err := readBody(r, &in); err != nil {
			return nil, err
		}
		if in.Updates != nil {
			if err := s.B.SetUpdates(*in.Updates); err != nil {
				return nil, err
			}
		}
		if in.Folder != "" {
			return nil, s.B.MoveFolder(r.Context(), in.Folder)
		}
		return nil, nil
	})
	return mux
}

// UsageError is a request the driver cannot carry out as asked (exit code 2 in the terminal).
type UsageError struct{ Msg string }

func (e UsageError) Error() string { return e.Msg }

func readBody(r *http.Request, v any) error {
	if err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 64<<10)).Decode(v); err != nil {
		return UsageError{Msg: "the request is not valid JSON (MID-20261207-76)"}
	}
	return nil
}

func qInt(r *http.Request, name string, def int64) int64 {
	if v, err := strconv.ParseInt(r.URL.Query().Get(name), 10, 64); err == nil {
		return v
	}
	return def
}

// page serves the activity window. ?t=<token> sets the session cookie and comes back without it.
func (s *Server) page(w http.ResponseWriter, r *http.Request) {
	if t := r.URL.Query().Get("t"); t != "" {
		if subtle.ConstantTimeCompare([]byte(t), []byte(s.Token)) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: cookieName, Value: s.Token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if !s.authorized(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	msgs, _ := json.Marshal(Messages(s.Lang))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'unsafe-inline'; style-src 'unsafe-inline'")
	_ = pageTmpl.Execute(w, map[string]any{"Lang": s.Lang, "Title": T(s.Lang, "page_title"), "Messages": template.JS(msgs)})
}
