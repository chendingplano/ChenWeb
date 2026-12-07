package cloudfiles

import (
	"context"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/chendingplano/deepdoc/server/api/harnessfrontend"
	"github.com/chendingplano/shared/go/api/ApiTypes"
)

// Who made a change the folder watch found (openspec cloud-file-sync-service, design 11b). Chat
// assistants write straight to disk, so the relay tells the file service what each turn is doing:
// when it runs, for whom, which folders it may write, and which files its write tools name. The
// watch then attributes a change: exactly to the session whose write tool named the file shortly
// before; likely to the one session that was working where the change happened; otherwise not
// known, naming the sessions that could have made it.

// Sources and attributions of activity log entries for changes found by the watch.
const (
	SourceAssistant    = "assistant"
	AttributionExact   = "exact"
	AttributionLikely  = "likely"
	AttributionUnknown = "unknown"

	// attributionSlack is added to the stable wait: how long after a write tool call, or after a
	// turn ends, a change the watch finds is still tied to it.
	attributionSlack = 60 * time.Second
	// turnMemory is how long an ended turn is remembered.
	turnMemory = 10 * time.Minute
)

// chatTurns remembers the running and recently ended turns.
type chatTurns struct {
	mu    sync.Mutex
	turns map[*ChatTurn]bool
}

// ChatTurn is one Chat turn as the file service follows it.
type ChatTurn struct {
	s         *Service
	userID    string
	assistant string
	folders   []string // folders on disk the turn may write
	started   time.Time

	// guarded by s.turns.mu
	sessionID string
	ended     time.Time
	writes    []turnWrite
}

type turnWrite struct {
	path string
	at   time.Time
}

// StartTurn begins following a turn (harnessfrontend.TurnTracker).
func (r SessionResolver) StartTurn(ctx context.Context, user *ApiTypes.UserInfo, assistant, cwd string) harnessfrontend.TrackedTurn {
	valid := []string{}
	if r.ValidRoles != nil {
		valid = r.ValidRoles()
	}
	return r.Service.StartTurn(ctx, callerFromUser(user, valid), assistant)
}

// StartTurn begins following a turn of the caller's: the folders it may write are the caller's
// Cloud Files and the shared folders and files they may edit.
func (s *Service) StartTurn(ctx context.Context, c Caller, assistant string) *ChatTurn {
	t := &ChatTurn{s: s, userID: c.UserID, assistant: assistant, folders: s.writableFolders(ctx, c), started: s.now()}
	s.turns.mu.Lock()
	defer s.turns.mu.Unlock()
	if s.turns.turns == nil {
		s.turns.turns = map[*ChatTurn]bool{}
	}
	s.forgetOldTurns()
	s.turns.turns[t] = true
	return t
}

// writableFolders lists the folders and files on disk in user and shared roots the caller may
// change. A folder grant without its subfolders is taken as the whole folder: attribution only
// narrows who could have written, it grants nothing.
func (s *Service) writableFolders(ctx context.Context, c Caller) []string {
	out := []string{}
	if s.ready() != nil {
		return out
	}
	if root, ok, err := s.Store.CloudRoot(ctx, c.UserID); err == nil && ok {
		out = append(out, filepath.Join(root.Folder, c.UserID))
	}
	grants, err := s.Store.GrantsForCaller(ctx, c.UserID, c.Roles)
	if err != nil {
		s.syncLogError("grants not read for following a Chat turn", "MID-20261207-97", "user", c.UserID, "error", err)
		return out
	}
	roots := map[int64]*Root{}
	for _, g := range grants {
		if ParseLevel(g.AccessLevel) < LevelEdit {
			continue
		}
		if _, seen := roots[g.RootID]; !seen {
			roots[g.RootID] = nil
			if r, ok, _ := s.Store.GetRoot(ctx, g.RootID); ok {
				roots[g.RootID] = &r
			}
		}
		if r := roots[g.RootID]; r != nil && r.Kind == "shared" {
			out = append(out, diskPath(r.Folder, g.Path))
		}
	}
	return out
}

// SetSession names the turn's session, once the assistant has said it.
func (t *ChatTurn) SetSession(id string) {
	if id == "" {
		return
	}
	t.s.turns.mu.Lock()
	t.sessionID = id
	t.s.turns.mu.Unlock()
}

// Wrote notes the files a write tool call of the turn names.
func (t *ChatTurn) Wrote(paths []string) {
	now := t.s.now()
	t.s.turns.mu.Lock()
	defer t.s.turns.mu.Unlock()
	for _, p := range paths {
		t.writes = append(t.writes, turnWrite{path: filepath.Clean(p), at: now})
	}
}

// End notes that the turn ended.
func (t *ChatTurn) End() {
	t.s.turns.mu.Lock()
	t.ended = t.s.now()
	t.s.turns.mu.Unlock()
}

// forgetOldTurns drops turns that ended more than turnMemory ago. The caller holds the lock.
func (s *Service) forgetOldTurns() {
	now := s.now()
	for t := range s.turns.turns {
		if !t.ended.IsZero() && now.Sub(t.ended) > turnMemory {
			delete(s.turns.turns, t)
		}
	}
}

func diskUnder(p, folder string) bool {
	return p == folder || strings.HasPrefix(p, folder+string(filepath.Separator))
}

// attributed fills in who made a change the watch found at a path in a root.
func (s *Service) attributed(ctx context.Context, o origin, root Root, rootPath string) origin {
	if o.Source != SourceWatcher {
		return o
	}
	disk := diskPath(root.Folder, rootPath)
	now := s.now()
	window := time.Duration(s.Settings().Files.StableSeconds)*time.Second + attributionSlack
	exact, likely := map[*ChatTurn]bool{}, map[*ChatTurn]bool{}
	s.turns.mu.Lock()
	for t := range s.turns.turns {
		for _, w := range t.writes {
			// A write to a file inside a folder also made the folder.
			if (w.path == disk || diskUnder(w.path, disk)) && now.Sub(w.at) <= window {
				exact[t] = true
			}
		}
		if !t.ended.IsZero() && now.Sub(t.ended) > window {
			continue
		}
		for _, f := range t.folders {
			if diskUnder(disk, f) {
				likely[t] = true
			}
		}
	}
	type seen struct{ user, assistant, session string }
	describe := func(set map[*ChatTurn]bool) []seen {
		out := []seen{}
		for t := range set {
			out = append(out, seen{t.userID, t.assistant, t.sessionID})
		}
		sort.Slice(out, func(i, j int) bool { return out[i].user+out[i].session < out[j].user+out[j].session })
		return out
	}
	ex, li := describe(exact), describe(likely)
	s.turns.mu.Unlock()
	pick := func(t seen, how string) origin {
		o.UserID, o.Source, o.Assistant, o.SessionID, o.Attribution = t.user, SourceAssistant, t.assistant, t.session, how
		return o
	}
	switch {
	case len(ex) == 1:
		return pick(ex[0], AttributionExact)
	case len(ex) == 0 && len(li) == 1:
		return pick(li[0], AttributionLikely)
	}
	o.Attribution = AttributionUnknown
	candidates := ex
	if len(candidates) == 0 {
		candidates = li
	}
	if len(candidates) == 0 {
		o.Reason = "Found by the server's file watch; no Chat session was working there, so the change came from outside SemOS"
		return o
	}
	ids := []string{}
	for _, c := range candidates {
		ids = append(ids, c.user)
	}
	names := s.names(ctx, ids)
	parts := []string{}
	for _, c := range candidates {
		name := names[c.user]
		if name == "" {
			name = c.user
		}
		parts = append(parts, name+" ("+c.assistant+")")
	}
	o.Reason = "Found by the server's file watch; not known which of these Chat sessions made it: " + strings.Join(parts, ", ")
	return o
}
