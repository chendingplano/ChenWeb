package app

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/chendingplano/deepdoc/server/syncdriver/client"
	"github.com/chendingplano/deepdoc/server/syncdriver/state"
	"github.com/chendingplano/deepdoc/server/syncdriver/ui"
)

// Exit codes, following the workspace tool convention.
const (
	ExitOK    = 0
	ExitError = 1
	ExitUsage = 2
)

type command struct {
	Name        string `json:"name"`
	Args        string `json:"args,omitempty"`
	Description string `json:"description"`
	Running     bool   `json:"needs_running_driver"`
}

var commands = []command{
	{"login", "[--terminal] [--code] [--folder PATH] [--name NAME] [--server URL] [--no-run] [--no-tray]", "Sign this computer in, then start syncing (--no-run: only sign in)", false},
	{"run", "[--no-tray]", "Sync until stopped; shows the icon on a desktop", false},
	{"status", "[--json] [--open]", "What is happening now; --open shows the activity window", true},
	{"activity", "[--follow] [--json]", "This computer's recent operations, or a live view", true},
	{"history", "[--limit N] [--json]", "The sync history across all devices", true},
	{"folders", "[sync|unsync NAME] [--json]", "Shared folders and whether they are synced; turn one on or off", true},
	{"locks", "[--json]", "Locks on synced files", true},
	{"lock", "PATH [--minutes N]", "Lock a synced file (PATH inside the SemOS folder)", true},
	{"unlock", "PATH", "Unlock a synced file", true},
	{"pause", "", "Stop syncing in both directions", true},
	{"resume", "", "Sync again", true},
	{"update", "[--check]", "Check for a newer version and install it unless --check", true},
	{"logout", "", "Remove this computer on the server and delete its key; files stay", false},
	{"service", "install|uninstall", "Start the sync program at login, or stop doing so", false},
	{"version", "", "Print the version", false},
}

// usageError is a wrong command line (exit 2).
type usageError struct{ msg string }

func (e usageError) Error() string { return e.msg }

// Main runs one command and returns its exit code.
func Main(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	t := &Term{In: bufio.NewReader(stdin), Out: stdout, Lang: ui.Lang()}
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		printUsage(stdout)
		if len(args) == 0 {
			return ExitUsage
		}
		return ExitOK
	}
	if args[0] == "--describe" {
		_ = json.NewEncoder(stdout).Encode(map[string]any{"name": "semos-sync", "version": Version, "commands": commands,
			"exit_codes": map[string]string{"0": "success", "1": "error", "2": "usage error"}})
		return ExitOK
	}
	err := dispatch(context.Background(), args[0], args[1:], t)
	var ue usageError
	var de driverError
	switch {
	case err == nil:
		return ExitOK
	case errors.As(err, &ue), errors.Is(err, flag.ErrHelp):
		if !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stderr, ue.msg)
		}
		return ExitUsage
	case errors.As(err, &de) && de.Usage:
		fmt.Fprintln(stderr, de.Msg)
		return ExitUsage
	case errors.Is(err, errNotRunning):
		fmt.Fprintln(stderr, t.T("err_not_running"))
		return ExitError
	default:
		var uie ui.UsageError
		if errors.As(err, &uie) {
			fmt.Fprintln(stderr, uie.Msg)
			return ExitUsage
		}
		fmt.Fprintln(stderr, err)
		return ExitError
	}
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, "semos-sync <command> [options]   (--describe prints the commands as JSON)")
	for _, c := range commands {
		fmt.Fprintf(w, "  %-9s %-58s %s\n", c.Name, c.Args, c.Description)
	}
}

func flags(name string, args []string, def func(fs *flag.FlagSet)) (*flag.FlagSet, error) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	def(fs)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil, err
		}
		return nil, usageError{fmt.Sprintf("%s: %v (MID-20261207-16)", name, err)}
	}
	return fs, nil
}

func dispatch(ctx context.Context, name string, args []string, t *Term) error {
	dir, err := ConfigDir()
	if err != nil {
		return err
	}
	switch name {
	case "version":
		built := BuildTime
		if built == "" {
			built = "-"
		}
		t.Say("version_line", "version", Version, "built", built)
		return nil
	case "login":
		var o LoginOptions
		var noRun, noTray bool
		if _, err := flags(name, args, func(fs *flag.FlagSet) {
			fs.BoolVar(&noRun, "no-run", false, "")
			fs.BoolVar(&noTray, "no-tray", false, "")
			fs.BoolVar(&o.Terminal, "terminal", false, "")
			fs.BoolVar(&o.Code, "code", false, "")
			fs.StringVar(&o.Folder, "folder", "", "")
			fs.StringVar(&o.Name, "name", "", "")
			fs.StringVar(&o.Server, "server", "", "")
		}); err != nil {
			return err
		}
		if !noRun {
			o.Run = func() error { return runInNewProgram(noTray) }
		}
		return Login(ctx, dir, o, t)
	case "run":
		var noTray bool
		if _, err := flags(name, args, func(fs *flag.FlagSet) { fs.BoolVar(&noTray, "no-tray", false, "") }); err != nil {
			return err
		}
		return Run(ctx, dir, noTray, t)
	case "window":
		// Internal: the activity window, started by the icon or `status --open`.
		u := os.Getenv("SEMOS_SYNC_WINDOW_URL")
		if u == "" {
			return usageError{"window is started by the sync program itself (MID-20261207-56)"}
		}
		if err := ui.RunWindow(t.T("page_title"), u, 460, 620, nil); errors.Is(err, ui.ErrNoWindow) {
			return ui.OpenBrowser(u)
		} else {
			return err
		}
	case "status":
		var asJSON, openWin bool
		if _, err := flags(name, args, func(fs *flag.FlagSet) {
			fs.BoolVar(&asJSON, "json", false, "")
			fs.BoolVar(&openWin, "open", false, "")
		}); err != nil {
			return err
		}
		out, err := callDriver(dir, "GET", "/api/status", nil)
		if err != nil {
			return err
		}
		if openWin {
			l, _ := loadLocal(dir)
			OpenWindow("http://127.0.0.1:"+strconv.Itoa(l.Port)+"/?t="+l.Token, t.Lang)
		}
		if asJSON {
			_, err = t.Out.Write(out)
			return err
		}
		var s ui.StatusView
		if err := json.Unmarshal(out, &s); err != nil {
			return err
		}
		printStatus(t, s, dir)
		return nil
	case "activity":
		return activityCmd(dir, args, t)
	case "history":
		var limit int
		var asJSON bool
		if _, err := flags(name, args, func(fs *flag.FlagSet) {
			fs.IntVar(&limit, "limit", 30, "")
			fs.BoolVar(&asJSON, "json", false, "")
		}); err != nil {
			return err
		}
		out, err := callDriver(dir, "GET", "/api/history?limit="+strconv.Itoa(limit), nil)
		if err != nil || asJSON {
			if err == nil {
				_, err = t.Out.Write(out)
			}
			return err
		}
		var page client.HistoryPage
		if err := json.Unmarshal(out, &page); err != nil {
			return err
		}
		if len(page.Events) == 0 {
			t.Say("empty")
		}
		for _, e := range page.Events {
			who := e.DeviceName
			if who == "" {
				who = e.UserName
			}
			fmt.Fprintf(t.Out, "%s  %-16s %s  %s\n", e.At.Local().Format("2006-01-02 15:04"), e.Kind, e.Path, who)
		}
		return nil
	case "folders":
		return foldersCmd(dir, args, t)
	case "locks":
		var asJSON bool
		if _, err := flags(name, args, func(fs *flag.FlagSet) { fs.BoolVar(&asJSON, "json", false, "") }); err != nil {
			return err
		}
		out, err := callDriver(dir, "GET", "/api/locks", nil)
		if err != nil || asJSON {
			if err == nil {
				_, err = t.Out.Write(out)
			}
			return err
		}
		var list []ui.LockView
		if err := json.Unmarshal(out, &list); err != nil {
			return err
		}
		if len(list) == 0 {
			t.Say("locks_none")
		}
		for _, l := range list {
			until := l.ExpiresAt.Local().Format("2006-01-02 15:04")
			text := t.T("locked_by", "name", l.HolderName, "time", until)
			if l.Mine {
				text = t.T("locked_by_you", "time", until)
			}
			fmt.Fprintf(t.Out, "%s  %s\n", l.Local, text)
		}
		return nil
	case "lock", "unlock":
		var minutes int
		fs, err := flags(name, args, func(fs *flag.FlagSet) {
			if name == "lock" {
				fs.IntVar(&minutes, "minutes", 0, "")
			}
		})
		if err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return usageError{"usage: semos-sync " + name + " PATH (MID-20261207-63)"}
		}
		p := strings.Trim(strings.ReplaceAll(fs.Arg(0), "\\", "/"), "/")
		if name == "unlock" {
			if _, err := callDriver(dir, "POST", "/api/unlock", map[string]any{"path": p}); err != nil {
				return err
			}
			t.Say("unlock_done", "path", p)
			return nil
		}
		out, err := callDriver(dir, "POST", "/api/lock", map[string]any{"path": p, "minutes": minutes})
		if err != nil {
			return err
		}
		var l client.Lock
		_ = json.Unmarshal(out, &l)
		t.Say("lock_done", "path", p, "time", l.ExpiresAt.Local().Format("2006-01-02 15:04"))
		return nil
	case "pause", "resume":
		if len(args) > 0 {
			return usageError{"usage: semos-sync " + name + " (MID-20261207-83)"}
		}
		if _, err := callDriver(dir, "POST", "/api/"+name, nil); err != nil {
			return err
		}
		t.Say(map[string]string{"pause": "paused", "resume": "resumed"}[name])
		return nil
	case "update":
		var check bool
		if _, err := flags(name, args, func(fs *flag.FlagSet) { fs.BoolVar(&check, "check", false, "") }); err != nil {
			return err
		}
		out, err := callDriver(dir, "POST", "/api/update", map[string]any{"install": !check})
		if err != nil {
			return err
		}
		var v ui.UpdateView
		_ = json.Unmarshal(out, &v)
		switch {
		case v.Installed:
			t.Say("update_installed", "version", v.Available)
		case v.Available != "":
			t.Say("update_available", "version", v.Available)
		default:
			t.Say("update_none", "version", v.Current)
		}
		return nil
	case "logout":
		return logout(ctx, dir, t)
	case "service":
		if len(args) != 1 || (args[0] != "install" && args[0] != "uninstall") {
			return usageError{"usage: semos-sync service install|uninstall (MID-20261207-14)"}
		}
		if args[0] == "install" {
			return ServiceInstall(dir, t)
		}
		return ServiceUninstall(dir, t)
	}
	return usageError{fmt.Sprintf("unknown command %q; run semos-sync help (MID-20261207-21)", name)}
}

func printStatus(t *Term, s ui.StatusView, dir string) {
	st := s.State
	if s.SignedOut {
		st = "signed-out"
	}
	fmt.Fprintln(t.Out, t.T("status_state_"+strings.ReplaceAll(st, "-", "_")))
	if s.Detail != "" {
		t.Say("status_detail", "detail", s.Detail)
	}
	t.Say("status_folder", "folder", s.Folder)
	t.Say("status_server", "server", s.Server)
	t.Say("status_version", "version", s.Version)
	if s.KeyStore != "" {
		where := t.T("key_where_system")
		if s.KeyStore == StoreFile {
			where = t.T("key_where_file", "file", KeyStore{Dir: dir}.file())
		}
		t.Say("status_key", "where", where)
	}
	if !s.LastSync.IsZero() {
		t.Say("status_last", "time", s.LastSync.Local().Format("2006-01-02 15:04:05"))
	}
	t.Say("status_waiting", "count", strconv.Itoa(s.Waiting), "failing", strconv.Itoa(s.Failing))
	for _, tr := range s.Transfers {
		t.Say("status_transfer", "kind", t.T("kind_"+tr.Kind), "path", tr.Path, "done", strconv.FormatInt(tr.Done, 10), "total", strconv.FormatInt(tr.Total, 10))
	}
}

func activityLine(t *Term, a state.Activity) string {
	path := a.Path
	if a.Kind == "moved" && a.Detail != "" {
		path = a.Detail + " → " + a.Path
	}
	return fmt.Sprintf("%s  %-22s %s", a.At.Local().Format("2006-01-02 15:04:05"), t.T("act_"+a.Kind), path)
}

func activityCmd(dir string, args []string, t *Term) error {
	var follow, asJSON bool
	if _, err := flags("activity", args, func(fs *flag.FlagSet) {
		fs.BoolVar(&follow, "follow", false, "")
		fs.BoolVar(&asJSON, "json", false, "")
	}); err != nil {
		return err
	}
	var after int64
	show := func(limit int) error {
		out, err := callDriver(dir, "GET", "/api/activity?after="+strconv.FormatInt(after, 10)+"&limit="+strconv.Itoa(limit), nil)
		if err != nil {
			return err
		}
		var list []state.Activity
		if err := json.Unmarshal(out, &list); err != nil {
			return err
		}
		for i := len(list) - 1; i >= 0; i-- { // the list is newest first
			a := list[i]
			if asJSON {
				b, _ := json.Marshal(a)
				fmt.Fprintln(t.Out, string(b))
			} else {
				fmt.Fprintln(t.Out, activityLine(t, a))
			}
			after = max(after, a.ID)
		}
		return nil
	}
	if err := show(50); err != nil {
		return err
	}
	for follow {
		time.Sleep(time.Second)
		if err := show(500); err != nil {
			return err
		}
	}
	return nil
}

func foldersCmd(dir string, args []string, t *Term) error {
	var asJSON bool
	fs, err := flags("folders", args, func(fs *flag.FlagSet) { fs.BoolVar(&asJSON, "json", false, "") })
	if err != nil {
		return err
	}
	out, err := callDriver(dir, "GET", "/api/folders", nil)
	if err != nil {
		return err
	}
	var list []client.SharedFolder
	if err := json.Unmarshal(out, &list); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		if asJSON {
			_, err = t.Out.Write(out)
			return err
		}
		if len(list) == 0 {
			t.Say("folders_none")
		}
		for _, f := range list {
			on := t.T("off")
			if f.Sync {
				on = t.T("on")
			}
			fmt.Fprintf(t.Out, "%-30s %-12s %s\n", folderName(f), t.T("level_"+f.Level), on)
		}
		return nil
	}
	if fs.NArg() != 2 || (fs.Arg(0) != "sync" && fs.Arg(0) != "unsync") {
		return usageError{"usage: semos-sync folders [sync|unsync NAME] (MID-20261207-34)"}
	}
	want := fs.Arg(1)
	for _, f := range list {
		if strings.EqualFold(folderName(f), want) || strings.EqualFold(f.Path, want) {
			on := fs.Arg(0) == "sync"
			if _, err := callDriver(dir, "POST", "/api/folders", map[string]any{"root": f.RootID, "path": f.Path, "sync": on}); err != nil {
				return err
			}
			t.Say("folders_changed", "name", folderName(f), "state", t.T(map[bool]string{true: "on", false: "off"}[on]))
			return nil
		}
	}
	return UserError{t.T("folders_not_found", "name", want)}
}

func folderName(f client.SharedFolder) string {
	if f.Name != "" {
		return f.Name
	}
	return f.Path
}

// logout removes this computer on the server and deletes the key, through the running driver when
// there is one.
func logout(ctx context.Context, dir string, t *Term) error {
	cfg, err := LoadConfig(dir)
	if err != nil {
		return err
	}
	if _, err := callDriver(dir, "POST", "/api/signout", nil); err == nil {
		t.Say("logout_done", "folder", cfg.Folder)
		return nil
	} else if !errors.Is(err, errNotRunning) {
		return err
	}
	ks := KeyStore{Dir: dir, Account: cfg.Server}
	key, _, err := ks.Load()
	if err != nil {
		return err
	}
	if key == "" {
		return UserError{t.T("err_not_signed_in")}
	}
	c := &client.Client{BaseURL: cfg.Server, Key: key, UserAgent: userAgent()}
	if err := c.RemoveSelf(ctx); err != nil && client.StatusOf(err) != 401 {
		return err
	}
	if err := ks.Delete(); err != nil {
		return err
	}
	t.Say("logout_done", "folder", cfg.Folder)
	return nil
}
