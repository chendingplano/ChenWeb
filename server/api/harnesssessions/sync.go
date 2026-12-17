package harnesssessions

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/chendingplano/deepdoc/server/api/harnessfrontend"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/loggerutil"
)

const (
	listPage        = 200  // the gateways cap a list page at 200
	maxListPages    = 500  // 100 000 sessions, the gateways' offset limit
	historyPage     = 1000 // the gateways cap a history page at 1000
	maxMessages     = 20000
	findListedPages = 3
	// missingLimit is how many consecutive complete listings may lack a
	// session before its rows are removed, so one bad listing deletes nothing.
	missingLimit = 2
)

var (
	ErrUnknownHarness = errors.New("harness is not configured")
	ErrSyncRunning    = errors.New("a sync of this harness is already running")
)

// Hosts is the set of harness gateways; *harnessfrontend.Registry satisfies it.
type Hosts interface {
	Names() []string
	Get(name string) (*harnessfrontend.Host, bool)
}

// The shared index has no authenticated account. Gemini only exposes
// sessions under a user and credential, accessible through Chat.
type indexHosts struct{ Hosts }

func (h indexHosts) Names() []string {
	return slices.DeleteFunc(slices.Clone(h.Hosts.Names()), func(name string) bool { return name == "gemini" })
}

func (h indexHosts) Get(name string) (*harnessfrontend.Host, bool) {
	if name == "gemini" {
		return nil, false
	}
	return h.Hosts.Get(name)
}

// HarnessStatus is what the page shows about one harness's last syncs.
type HarnessStatus struct {
	Harness     string     `json:"harness"`
	Running     bool       `json:"running"`
	LastAttempt *time.Time `json:"last_attempt,omitempty"`
	LastSuccess *time.Time `json:"last_success,omitempty"`
	LastError   string     `json:"last_error,omitempty"`
	Listed      int        `json:"listed"`
	Synced      int        `json:"synced"`
	Failed      int        `json:"failed"`
}

// Folder is a workspace folder whose sessions the index also covers (openspec walled-off-sessions):
// its folder and, for a walled session, its folder list for the gateway.
type Folder struct {
	Cwd  string
	Wall any
}

// Folders returns the server workspaces with activity since a time.
type Folders func(ctx context.Context, since time.Time) ([]Folder, error)

type Syncer struct {
	db            *sql.DB
	hosts         Hosts
	retentionDays int
	logger        ApiTypes.JimoLogger
	now           func() time.Time
	folders       Folders

	mu     sync.Mutex
	status map[string]*HarnessStatus
}

// NewSyncer builds a syncer. retentionDays 0 keeps every session.
func NewSyncer(db *sql.DB, hosts Hosts, retentionDays int) *Syncer {
	return &Syncer{
		db: db, hosts: indexHosts{hosts}, retentionDays: retentionDays,
		logger: loggerutil.CreateDefaultLogger("20261126-731"),
		now:    time.Now, status: make(map[string]*HarnessStatus),
	}
}

type listedSession struct {
	SessionID    string      `json:"sessionId"`
	Title        string      `json:"title"`
	FirstPrompt  string      `json:"firstPrompt"`
	LastModified epochMillis `json:"lastModified"` // milliseconds since the epoch
}

// epochMillis reads a time in milliseconds that a gateway may send with a
// fraction (Pi and DeepSeek Harness send a file's modified time as
// 1792544034846.8462). The fraction is dropped, so the same value is kept
// on every sync.
type epochMillis int64

func (e *epochMillis) UnmarshalJSON(b []byte) error {
	var f float64
	if err := json.Unmarshal(b, &f); err != nil {
		return err
	}
	*e = epochMillis(f)
	return nil
}

type indexedSession struct {
	sourceMS  int64
	missing   int
	directory string
}

// WithFolders makes the index cover the sessions of server workspaces too, not only each gateway's
// default folder. The first sync of a harness covers every workspace with activity in the retention
// window; later ones cover those used since the harness's previous successful sync, since every
// change to a workspace's sessions goes through the relay, which marks the workspace used.
func (s *Syncer) WithFolders(f Folders) *Syncer {
	s.folders = f
	return s
}

// foldersSince is how far back the next sync of a harness looks for used workspaces.
func (s *Syncer) foldersSince(lastSuccess *time.Time) time.Time {
	since := s.cutoff()
	if lastSuccess != nil {
		if recent := lastSuccess.Add(-time.Hour); recent.After(since) {
			since = recent
		}
	}
	return since
}

// listedIn is a listed session and the folder it was listed in.
type listedIn struct {
	session   listedSession
	folder    Folder
	directory string
}

func (s *Syncer) cutoff() time.Time {
	if s.retentionDays <= 0 {
		return time.Time{}
	}
	return s.now().Add(-time.Duration(s.retentionDays) * 24 * time.Hour)
}

// SyncAll syncs every configured harness, one after the other. A gateway that
// is down is skipped and reported; the others still sync.
func (s *Syncer) SyncAll(ctx context.Context) map[string]error {
	results := make(map[string]error)
	for _, name := range s.hosts.Names() {
		results[name] = s.SyncHarness(ctx, name)
	}
	return results
}

// SyncHarness lists the harness's sessions and brings the index up to date:
// new and changed sessions are re-read, and rows the gateway no longer lists
// in two consecutive complete listings are removed.
func (s *Syncer) SyncHarness(ctx context.Context, name string) (err error) {
	host, ok := s.hosts.Get(name)
	if !ok {
		return ErrUnknownHarness
	}
	lastSuccess := s.lastSuccess(name)
	st, ok := s.begin(name)
	if !ok {
		return ErrSyncRunning
	}
	defer func() { s.end(name, st, err) }()

	defaultDir := s.directory(ctx, host)
	folders := []Folder{{}}
	if s.folders != nil {
		used, ferr := s.folders(ctx, s.foldersSince(lastSuccess))
		if ferr != nil {
			return fmt.Errorf("the used workspaces could not be read: %w", ferr)
		}
		folders = append(folders, used...)
	}
	var listed []listedIn
	listedDirs := map[string]bool{}
	for _, folder := range folders {
		fctx, werr := harnessfrontend.WithWall(ctx, folder.Wall)
		if werr != nil {
			return werr
		}
		items, lerr := s.listAll(fctx, host, folder.Cwd)
		if lerr != nil {
			return lerr // the index is untouched
		}
		dir := defaultDir
		if folder.Cwd != "" {
			dir = sanitizeText(folder.Cwd)
		}
		listedDirs[dir] = true
		for _, item := range items {
			listed = append(listed, listedIn{session: item, folder: folder, directory: dir})
		}
	}
	st.Listed = len(listed)
	indexed, err := s.loadIndexed(ctx, name)
	if err != nil {
		return err
	}
	// Only sessions of the folders listed now can be found missing.
	existing := map[string]indexedSession{}
	for id, have := range indexed {
		dir := have.directory
		if dir == "" {
			dir = defaultDir
		}
		if listedDirs[dir] {
			existing[id] = have
		}
	}
	cutoff := s.cutoff()
	listedIDs := make(map[string]bool, len(listed))
	for _, entry := range listed {
		ls := entry.session
		if ls.SessionID == "" {
			continue
		}
		listedIDs[ls.SessionID] = true
		if !cutoff.IsZero() && ls.LastModified > 0 && int64(ls.LastModified) < cutoff.UnixMilli() {
			continue // older than the retention window: the harness keeps it, the index does not
		}
		if have, ok := indexed[ls.SessionID]; ok && have.sourceMS == int64(ls.LastModified) && ls.LastModified != 0 {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		fctx, _ := harnessfrontend.WithWall(ctx, entry.folder.Wall)
		if err := s.syncSession(fctx, name, host, entry.folder.Cwd, entry.directory, ls, ""); err != nil {
			st.Failed++
			s.logger.Warn("harness session sync failed", "harness", name, "session_id", ls.SessionID, "error", err)
			continue
		}
		st.Synced++
	}
	if st.Failed > 0 {
		s.logger.Warn("harness sync finished with failures", "harness", name, "failed", st.Failed)
	}
	return s.reconcile(ctx, name, existing, listedIDs)
}

func (s *Syncer) lastSuccess(name string) *time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st := s.status[name]; st != nil && st.LastSuccess != nil {
		at := *st.LastSuccess
		return &at
	}
	return nil
}

// TurnEnded brings one session up to date after a turn that ended in Chat, in the workspace the
// turn ran in. It never blocks the caller and failures only reach the log: the next timed sync
// repairs the session.
func (s *Syncer) TurnEnded(harness, sessionID, model string, ws harnessfrontend.WorkspaceSession) {
	if _, ok := s.hosts.Get(harness); !ok {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if err := s.SyncOne(ctx, harness, sessionID, model, Folder{Cwd: ws.Cwd, Wall: ws.Wall}); err != nil {
			s.logger.Warn("harness session sync after turn failed", "harness", harness, "session_id", sessionID, "error", err)
		}
	}()
}

// SyncOne reads one session of a folder (the zero Folder: the gateway's default) and replaces its
// rows. model is the model the turn ran on; empty keeps what the index already knows.
func (s *Syncer) SyncOne(ctx context.Context, harness, sessionID, model string, folder Folder) error {
	host, ok := s.hosts.Get(harness)
	if !ok {
		return ErrUnknownHarness
	}
	ctx, err := harnessfrontend.WithWall(ctx, folder.Wall)
	if err != nil {
		return err
	}
	ls := listedSession{SessionID: sessionID}
	if found, ok := s.findListed(ctx, host, folder.Cwd, sessionID); ok {
		ls = found
	}
	directory := sanitizeText(folder.Cwd)
	if directory == "" {
		directory = s.directory(ctx, host)
	}
	return s.syncSession(ctx, harness, host, folder.Cwd, directory, ls, model)
}

func (s *Syncer) begin(name string) (*HarnessStatus, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.status[name]
	if st == nil {
		st = &HarnessStatus{Harness: name}
		s.status[name] = st
	}
	if st.Running {
		return nil, false
	}
	now := s.now()
	st.Running, st.LastAttempt, st.Listed, st.Synced, st.Failed = true, &now, 0, 0, 0
	return st, true
}

func (s *Syncer) end(_ string, st *HarnessStatus, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	st.Running = false
	if err != nil {
		st.LastError = err.Error()
		return
	}
	st.LastError, st.LastSuccess = "", &now
}

// Status reports every configured harness, including those never synced.
func (s *Syncer) Status() []HarnessStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	names := s.hosts.Names()
	out := make([]HarnessStatus, 0, len(names))
	for _, name := range names {
		if st := s.status[name]; st != nil {
			out = append(out, *st)
		} else {
			out = append(out, HarnessStatus{Harness: name})
		}
	}
	return out
}

func (s *Syncer) listAll(ctx context.Context, host *harnessfrontend.Host, cwd string) ([]listedSession, error) {
	var all []listedSession
	for page := 0; page < maxListPages; page++ {
		items, err := s.listPage(ctx, host, cwd, page*listPage)
		if err != nil {
			return nil, err
		}
		all = append(all, items...)
		if len(items) < listPage {
			return all, nil
		}
	}
	return nil, fmt.Errorf("%s lists more than %d sessions", host.Name(), maxListPages*listPage)
}

func (s *Syncer) listPage(ctx context.Context, host *harnessfrontend.Host, cwd string, offset int) ([]listedSession, error) {
	response, err := host.ListSessionsIn(ctx, cwd, listPage, offset)
	if err != nil {
		return nil, fmt.Errorf("%s gateway unreachable: %w", host.Name(), err)
	}
	if response.Status != http.StatusOK {
		if detail := gatewayErrorDetail(response.Body); detail != "" {
			return nil, fmt.Errorf("%s gateway answered %d to the session list: %s", host.Name(), response.Status, detail)
		}
		return nil, fmt.Errorf("%s gateway answered %d to the session list", host.Name(), response.Status)
	}
	var body struct {
		Sessions []listedSession `json:"sessions"`
	}
	if err := json.Unmarshal(response.Body, &body); err != nil {
		return nil, fmt.Errorf("%s gateway sent an unreadable session list", host.Name())
	}
	return body.Sessions, nil
}

// findListed looks for a recently used session in the first pages of the
// list, which every gateway sorts most recent first.
func (s *Syncer) findListed(ctx context.Context, host *harnessfrontend.Host, cwd, id string) (listedSession, bool) {
	for page := 0; page < findListedPages; page++ {
		items, err := s.listPage(ctx, host, cwd, page*listPage)
		if err != nil {
			return listedSession{}, false
		}
		for _, item := range items {
			if item.SessionID == id {
				return item, true
			}
		}
		if len(items) < listPage {
			break
		}
	}
	return listedSession{}, false
}

// directory is the gateway's workspace folder; every session it lists lives there.
func (s *Syncer) directory(ctx context.Context, host *harnessfrontend.Host) string {
	response, err := host.Health(ctx)
	if err != nil || response.Status != http.StatusOK {
		return ""
	}
	var body struct {
		Cwd string `json:"cwd"`
	}
	if json.Unmarshal(response.Body, &body) != nil {
		return ""
	}
	return sanitizeText(body.Cwd)
}

var errSessionGone = errors.New("the gateway no longer has this session")

// fetchMessages reads a session's whole history, page by page. truncated is
// set when the history is longer than the index keeps.
func (s *Syncer) fetchMessages(ctx context.Context, host *harnessfrontend.Host, cwd, id string) (raw []json.RawMessage, truncated bool, err error) {
	for offset := 0; ; offset += historyPage {
		response, err := host.SessionMessagesIn(ctx, cwd, id, historyPage, offset)
		if err != nil {
			return nil, false, fmt.Errorf("%s gateway unreachable: %w", host.Name(), err)
		}
		if response.Status == http.StatusNotFound {
			return nil, false, errSessionGone
		}
		if response.Status != http.StatusOK {
			return nil, false, fmt.Errorf("%s gateway answered %d to the history", host.Name(), response.Status)
		}
		var body struct {
			Messages []json.RawMessage `json:"messages"`
		}
		if err := json.Unmarshal(response.Body, &body); err != nil {
			return nil, false, fmt.Errorf("%s gateway sent an unreadable history", host.Name())
		}
		raw = append(raw, body.Messages...)
		if len(raw) >= maxMessages {
			return raw[:maxMessages], true, nil
		}
		// A gateway may return fewer messages than a page holds (it drops
		// entries that are not conversation), so stop only on an empty page.
		if len(body.Messages) == 0 {
			return raw, false, nil
		}
	}
}

const upsertSession = `
INSERT INTO kb.harness_sessions
    (harness_name, session_id, title, first_prompt, updated, source_updated, turns, directory,
     model_name, provider, message_count, truncated, synced_at, missing_listings)
VALUES ($1, $2, $3, $4, $5, $5, $6, $7, $8, $9, $10, $11, $12, 0)
ON CONFLICT (harness_name, session_id) DO UPDATE SET
    title            = EXCLUDED.title,
    first_prompt     = EXCLUDED.first_prompt,
    updated          = EXCLUDED.updated,
    source_updated   = EXCLUDED.source_updated,
    turns            = EXCLUDED.turns,
    directory        = CASE WHEN EXCLUDED.directory <> '' THEN EXCLUDED.directory ELSE kb.harness_sessions.directory END,
    model_name       = CASE WHEN EXCLUDED.model_name <> '' THEN EXCLUDED.model_name ELSE kb.harness_sessions.model_name END,
    provider         = CASE WHEN EXCLUDED.model_name <> '' THEN EXCLUDED.provider ELSE kb.harness_sessions.provider END,
    message_count    = EXCLUDED.message_count,
    truncated        = EXCLUDED.truncated,
    synced_at        = EXCLUDED.synced_at,
    missing_listings = 0`

const insertMessage = `
INSERT INTO kb.harness_messages
    (harness_name, session_id, message_index, role, message_json, content_text, tool_call_command, tool_call_parameters)
VALUES ($1, $2, $3, $4, $5::jsonb, $6, $7, $8::jsonb)`

// syncSession reads one session and replaces its row and messages in one
// transaction, so a reader never sees old and new messages mixed and a failure
// leaves the previous rows as they were.
func (s *Syncer) syncSession(ctx context.Context, harness string, host *harnessfrontend.Host, cwd, directory string, ls listedSession, model string) error {
	raw, truncated, err := s.fetchMessages(ctx, host, cwd, ls.SessionID)
	if err != nil {
		return err
	}
	rows := convertMessages(raw)
	turns := 0
	for _, r := range rows {
		if r.HasUserPrompt {
			turns++
		}
	}
	title := sanitizeText(strings.TrimSpace(ls.Title))
	first := sanitizeText(strings.TrimSpace(ls.FirstPrompt))
	if first == "" {
		first = firstUserText(raw)
	}
	if title == "" {
		title = first
	}
	title, first = clip(title, 200), clip(first, 2000)
	updated := s.now()
	if ls.LastModified > 0 {
		updated = time.UnixMilli(int64(ls.LastModified))
	}
	model = sanitizeText(strings.TrimSpace(model))

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	if _, err := tx.ExecContext(ctx, upsertSession, harness, ls.SessionID, title, first, updated, turns, directory,
		model, ProviderFor(harness, model), len(rows), truncated, s.now()); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM kb.harness_messages WHERE harness_name = $1 AND session_id = $2`, harness, ls.SessionID); err != nil {
		return err
	}
	for _, r := range rows {
		var params any
		if r.ToolParams != nil {
			params = string(r.ToolParams)
		}
		if _, err := tx.ExecContext(ctx, insertMessage, harness, ls.SessionID, r.Index, r.Role, string(r.JSON), r.Text, r.ToolCommand, params); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Syncer) loadIndexed(ctx context.Context, harness string) (map[string]indexedSession, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT session_id, COALESCE((EXTRACT(EPOCH FROM source_updated) * 1000)::bigint, 0), missing_listings, COALESCE(directory, '')
		FROM kb.harness_sessions WHERE harness_name = $1`, harness)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]indexedSession)
	for rows.Next() {
		var id string
		var have indexedSession
		if err := rows.Scan(&id, &have.sourceMS, &have.missing, &have.directory); err != nil {
			return nil, err
		}
		out[id] = have
	}
	return out, rows.Err()
}

// reconcile resets the missing counter of listed sessions and counts one more
// missing listing for the rest; at missingLimit their rows are removed.
func (s *Syncer) reconcile(ctx context.Context, harness string, existing map[string]indexedSession, listed map[string]bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	for id, have := range existing {
		switch {
		case listed[id]:
			if have.missing != 0 {
				if _, err := tx.ExecContext(ctx, `UPDATE kb.harness_sessions SET missing_listings = 0 WHERE harness_name = $1 AND session_id = $2`, harness, id); err != nil {
					return err
				}
			}
		case have.missing+1 >= missingLimit:
			if _, err := tx.ExecContext(ctx, `DELETE FROM kb.harness_sessions WHERE harness_name = $1 AND session_id = $2`, harness, id); err != nil {
				return err
			}
		default:
			if _, err := tx.ExecContext(ctx, `UPDATE kb.harness_sessions SET missing_listings = missing_listings + 1 WHERE harness_name = $1 AND session_id = $2`, harness, id); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// Purge removes sessions whose last activity is older than the retention
// window from the index. The harness keeps them. Chad rows and rows never
// synced (no source time) are left alone.
func (s *Syncer) Purge(ctx context.Context) (int64, error) {
	cutoff := s.cutoff()
	if cutoff.IsZero() {
		return 0, nil
	}
	result, err := s.db.ExecContext(ctx, `
		DELETE FROM kb.harness_sessions
		WHERE harness_name <> 'chad' AND source_updated IS NOT NULL AND source_updated < $1`, cutoff)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// Run syncs after a short start-up delay and then every interval, purging
// after each round, until ctx ends.
func (s *Syncer) Run(ctx context.Context, interval time.Duration) {
	wait := 20 * time.Second
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		for name, err := range s.SyncAll(ctx) {
			if err != nil && !errors.Is(err, ErrSyncRunning) {
				s.logger.Warn("harness sync failed (ChenWeb#129)", "harness", name, "error", err)
			}
		}
		if removed, err := s.Purge(ctx); err != nil {
			s.logger.Warn("harness session purge failed", "error", err)
		} else if removed > 0 {
			s.logger.Info("harness sessions purged by retention", "removed", removed, "retention_days", s.retentionDays)
		}
		wait = interval
	}
}

func gatewayErrorDetail(body []byte) string {
	var parsed struct {
		Error  string `json:"error"`
		Detail string `json:"detail"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return ""
	}
	detail := strings.TrimSpace(parsed.Detail)
	if detail == "" {
		detail = strings.TrimSpace(parsed.Error)
	}
	return clip(sanitizeText(detail), 240)
}

func clip(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}
