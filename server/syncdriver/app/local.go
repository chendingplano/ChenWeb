package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// instance is the lock that lets one driver run per config folder (one user and SemOS folder).
type instance struct{ f *os.File }

// acquire takes the lock, or returns the process ID of the driver holding it.
func acquire(dir string) (*instance, string, error) {
	p := filepath.Join(dir, "run.lock")
	f, err := os.OpenFile(p, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, "", err
	}
	if err := lockFile(f); err != nil {
		b, _ := os.ReadFile(p)
		f.Close()
		return nil, strings.TrimSpace(string(b)), nil
	}
	_ = f.Truncate(0)
	_, _ = f.WriteAt([]byte(strconv.Itoa(os.Getpid())), 0)
	return &instance{f: f}, "", nil
}

func (i *instance) release() {
	if i != nil && i.f != nil {
		i.f.Close()
		i.f = nil
	}
}

// local is how commands find the running driver: its page's port and session token, in
// local.json (mode 0600) in the config folder.
type local struct {
	Port  int    `json:"port"`
	Token string `json:"token"`
	PID   int    `json:"pid"`
}

func localFile(dir string) string { return filepath.Join(dir, "local.json") }

func saveLocal(dir string, l local) error {
	b, _ := json.Marshal(l)
	return writeFileAtomic(localFile(dir), b, 0o600)
}

func loadLocal(dir string) (local, error) {
	var l local
	b, err := os.ReadFile(localFile(dir))
	if err != nil {
		return l, err
	}
	return l, json.Unmarshal(b, &l)
}

// runningDriver returns the running driver's address, or nil when none answers.
func runningDriver(dir string) *local {
	l, err := loadLocal(dir)
	if err != nil || l.Port == 0 {
		return nil
	}
	req, _ := http.NewRequest("GET", "http://127.0.0.1:"+strconv.Itoa(l.Port)+"/api/status", nil)
	req.Header.Set("Authorization", "Bearer "+l.Token)
	res, err := (&http.Client{Timeout: 2 * time.Second}).Do(req)
	if err != nil {
		return nil
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil
	}
	return &l
}

// driverError is a refusal from the running driver; Usage marks a request it could not read.
type driverError struct {
	Msg   string
	Usage bool
}

func (e driverError) Error() string { return e.Msg }

// errNotRunning means no driver answers.
var errNotRunning = fmt.Errorf("not running")

// callDriver calls the running driver's local API and returns the JSON answer.
func callDriver(dir, method, path string, body any) ([]byte, error) {
	l := runningDriver(dir)
	if l == nil {
		return nil, errNotRunning
	}
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, "http://127.0.0.1:"+strconv.Itoa(l.Port)+path, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+l.Token)
	req.Header.Set("Content-Type", "application/json")
	res, err := (&http.Client{Timeout: 10 * time.Minute}).Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	out, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, err
	}
	if res.StatusCode >= 400 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(out, &e)
		if e.Error == "" {
			e.Error = res.Status
		}
		return nil, driverError{Msg: e.Error, Usage: res.StatusCode == http.StatusBadRequest}
	}
	return out, nil
}
