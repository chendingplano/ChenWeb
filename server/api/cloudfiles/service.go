package cloudfiles

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"hash/fnv"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	appconfig "github.com/chendingplano/deepdoc/server/cmd/config"
	"github.com/chendingplano/shared/go/api/ApiTypes"
)

// Settings are the [explorer] and [cloud_files] settings, read for each request.
type Settings struct {
	Explorer   appconfig.ExplorerConfigSection
	Files      appconfig.CloudFilesConfigSection
	Workspaces appconfig.WorkspacesConfigSection
	// Walled is true when sessions in server workspaces are walled off (openspec walled-off-sessions).
	Walled bool
}

// CurrentSettings reads the settings from the loaded configuration.
func CurrentSettings() Settings {
	return Settings{Explorer: appconfig.GetExplorerConfig(), Files: appconfig.GetCloudFilesConfig(), Workspaces: appconfig.GetWorkspacesConfig(),
		Walled: appconfig.WalledSessionsOn()}
}

// Service carries out file operations for a caller. Every method checks access itself.
type Service struct {
	Store    Store
	Settings func() Settings
	Now      func() time.Time
	// UserNames maps user IDs to display names; nil leaves names empty.
	UserNames func(ctx context.Context, ids []string) map[string]string
	// PromptDir holds the prompt files: the session guidance and the workspace guide template.
	PromptDir string
	// StopWalls tells the walled gateways that access to these folders was removed, so they stop
	// every container holding them (openspec walled-off-sessions). It must not block; nil does nothing.
	StopWalls func(paths []string)
	// SyncData is the sync service's store (openspec cloud-file-sync-service). Nil switches the sync
	// index, change log and locks off; Hub wakes the event streams; Logger logs what the recorder
	// could not do. All three may be nil.
	SyncData SyncStore
	Hub      *SyncHub
	Logger   ApiTypes.JimoLogger
	// PasswordCheck checks an email and password with the identity service for a terminal
	// sign-in (openspec cloud-file-driver). ok is false for wrong credentials; err is for the
	// identity service not answering. Nil switches password sign-in off.
	PasswordCheck func(ctx context.Context, identifier, password string) (userID string, ok bool, err error)
	// Research connects the "research" space (Diary and Development Plan) to PostgreSQL + disk mirror.
	Research ResearchBridge

	locks       [64]sync.Mutex
	signInFails failLimiter // failed password sign-ins, per email and per address
	seenViews   sync.Map    // user, root and path → when a view was last logged
	turns       chatTurns   // Chat turns, for saying which session made a change the watch found
	viewSweep   atomic.Int64
	convertSem  chan struct{}
	once        sync.Once
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) lock(disk string) func() {
	h := fnv.New32a()
	_, _ = h.Write([]byte(disk))
	m := &s.locks[h.Sum32()%uint32(len(s.locks))]
	m.Lock()
	return m.Unlock
}

func (s *Service) names(ctx context.Context, ids []string) map[string]string {
	if s.UserNames == nil || len(ids) == 0 {
		return map[string]string{}
	}
	return s.UserNames(ctx, ids)
}

// Location names a file or folder: a space ("cloud", "shared" or "workspace"), a root (the
// shared root's ID, or the workspace's ID) and a relative path ("" for the top).
type Location struct {
	Space  string `json:"space"`
	RootID int64  `json:"root"`
	Path   string `json:"path"`
}

// target is a resolved location.
type target struct {
	Loc       Location
	Root      Root
	Rel       string // path within the space, as the browser sees it
	RootPath  string // path relative to the root's folder, the key in the tables
	Base      string // the space's folder on disk: the user's folder or the root's folder
	Disk      string
	Exists    bool
	IsDir     bool
	Info      os.FileInfo
	Level     Level
	Grants    []Grant
	Workspace *Workspace
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ready refuses every request while the storage folder is not set up.
func (s *Service) ready() *apiError {
	if s.Settings().Files.StoreDir == "" {
		return fail(http.StatusServiceUnavailable, "not_set_up",
			"Files are not set up: [cloud_files] store_dir is not set", "MID-20261130-23")
	}
	return nil
}

// resolve checks a location and finds it on disk with the caller's level.
func (s *Service) resolve(ctx context.Context, c Caller, loc Location) (*target, *apiError) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	rel, perr := CleanRelPath(loc.Path)
	if perr != nil {
		return nil, perr
	}
	t := &target{Loc: Location{Space: loc.Space, RootID: loc.RootID, Path: rel}, Rel: rel}
	switch loc.Space {
	case "cloud":
		root, ok, err := s.Store.CloudRoot(ctx, c.UserID)
		if err != nil {
			return nil, fail(500, "internal", "Cloud Files could not be read", "MID-20261130-42")
		}
		if !ok {
			return nil, fail(http.StatusServiceUnavailable, "cloud_not_set_up", "Cloud Files are not set up: there is no user file root", "MID-20261130-45")
		}
		t.Root, t.Loc.RootID = root, 0
		t.Base = filepath.Join(root.Folder, c.UserID)
		if err := os.MkdirAll(t.Base, 0o755); err != nil {
			return nil, fail(500, "internal", "Your Cloud Files folder could not be made", "MID-20261130-50")
		}
		t.RootPath = joinRel(c.UserID, rel)
		t.Level = LevelOwn
	case "shared":
		root, ok, err := s.Store.GetRoot(ctx, loc.RootID)
		if err != nil {
			return nil, fail(500, "internal", "The shared folder could not be read", "MID-20261130-57")
		}
		if !ok || root.Kind != "shared" {
			return nil, fail(http.StatusNotFound, "not_found", "This shared folder does not exist", "MID-20261130-60")
		}
		grants, err := s.Store.GrantsForRoot(ctx, root.ID)
		if err != nil {
			return nil, fail(500, "internal", "The shared folder could not be read", "MID-20261130-64")
		}
		t.Root, t.Grants, t.Base, t.RootPath = root, grants, root.Folder, rel
	case "workspace":
		ws, ok, err := s.Store.GetWorkspace(ctx, loc.RootID)
		if err != nil {
			return nil, fail(500, "internal", "The workspace could not be read", "MID-20261130-70")
		}
		if !ok || ws.UserID != c.UserID || ws.DeletedAt != nil {
			return nil, fail(http.StatusNotFound, "not_found", "This workspace does not exist", "MID-20261130-73")
		}
		root, rok, rerr := s.Store.GetRoot(ctx, ws.RootID)
		if rerr != nil || !rok {
			return nil, fail(500, "internal", "The workspace's file root could not be read", "MID-20261130-77")
		}
		t.Root, t.Workspace = root, &ws
		t.Base = diskPath(root.Folder, ws.Path)
		t.RootPath = joinRel(ws.Path, rel)
		t.Level = LevelOwn
	default:
		return nil, badRequest("space_invalid", "The place must be cloud or shared", "MID-20261130-84")
	}
	if hiddenPath(rel, s.Settings().Explorer.Hide) {
		return nil, fail(http.StatusNotFound, "not_found", "This item does not exist", "MID-20261130-87")
	}
	t.Disk = diskPath(t.Base, rel)
	if err := contained(t.Base, t.Disk); err != nil {
		return nil, err
	}
	t.Exists, t.IsDir, t.Info = statItem(t.Disk)
	if loc.Space == "shared" {
		t.Level = LevelFor(c, t.Grants, rel, t.IsDir)
	}
	return t, nil
}

// need refuses a target the caller may not use at the given level. A level below view looks
// the same as a missing item, so nothing is revealed.
func need(t *target, level Level) *apiError {
	if t.Level >= level {
		return nil
	}
	if t.Level == LevelNone {
		return fail(http.StatusNotFound, "not_found", "This item does not exist or is not shared with you", "MID-20261130-07")
	}
	return fail(http.StatusForbidden, "not_allowed", "You may not change this item", "MID-20261130-09")
}

func needExisting(t *target) *apiError {
	if !t.Exists {
		return fail(http.StatusNotFound, "not_found", "This item does not exist", "MID-20261130-14")
	}
	return nil
}

// childLevel is the caller's level on a new or existing child of a folder target.
func childLevel(c Caller, folder *target, name string, isDir bool) Level {
	if folder.Loc.Space != "shared" {
		return LevelOwn
	}
	return LevelFor(c, folder.Grants, joinRel(folder.Rel, name), isDir)
}

// assistantPath is the path an assistant opens for an item. Until walled-off sessions exist
// (openspec step 2) it is the item's real path on the server.
func assistantPath(disk string, isDir bool) string {
	if isDir {
		return disk + string(filepath.Separator)
	}
	return disk
}

var kindByExt = map[string]string{}

func init() {
	for _, e := range strings.Fields("txt log json jsonl xml yaml yml toml csv tsv sql go ts tsx js jsx mjs cjs svelte vue py sh bash zsh html htm css scss less java kt c h cc cpp hpp rs rb php ini cfg conf properties gradle mod sum lock bat ps1 r swift tex bib") {
		kindByExt[e] = "text"
	}
	for _, e := range strings.Fields("md markdown") {
		kindByExt[e] = "markdown"
	}
	for _, e := range strings.Fields("docx doc xlsx xls pptx ppt odt ods odp rtf") {
		kindByExt[e] = "office"
	}
	for _, e := range strings.Fields("png jpg jpeg gif webp svg") {
		kindByExt[e] = "image"
	}
	kindByExt["pdf"] = "pdf"
	kindByExt["typ"] = "typst"
}

func extOf(name string) string {
	return strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
}

// kindFor names how the Explorer previews a file: text, markdown, pdf, office, typst, image or
// other (other is checked for text when previewed).
func kindFor(name string) string {
	if k, ok := kindByExt[extOf(name)]; ok {
		return k
	}
	return "other"
}

func editableKind(kind string) bool { return kind == "text" || kind == "markdown" || kind == "typst" }

// Item is one entry of a folder listing.
type Item struct {
	Name          string    `json:"name"`
	Path          string    `json:"path"`
	IsFolder      bool      `json:"is_folder"`
	Size          int64     `json:"size"`
	Modified      time.Time `json:"modified"`
	Kind          string    `json:"kind"`
	HasDraft      bool      `json:"has_draft"`
	CanEdit       bool      `json:"can_edit"`
	AssistantPath string    `json:"assistant_path"`
	// NotSynced says why a file or folder in a synced root is not offered to devices: its name
	// breaks the naming rules (openspec cloud-file-sync-service).
	NotSynced string `json:"not_synced,omitempty"`
	// Lock is the active lock on a file in a shared root, if any.
	Lock *LockView `json:"lock,omitempty"`
}

// Listing is a folder's contents.
type Listing struct {
	Location      Location `json:"location"`
	Items         []Item   `json:"items"`
	Total         int      `json:"total"`
	Truncated     bool     `json:"truncated"`
	Level         string   `json:"level"`
	CanEdit       bool     `json:"can_edit"`
	AssistantPath string   `json:"assistant_path"`
}

const maxListing = 1000

// List returns a folder's visible contents, folders first, then files, by name.
func (s *Service) List(ctx context.Context, c Caller, loc Location) (*Listing, *apiError) {
	if loc.Space == "research" {
		if err := s.ready(); err != nil {
			return nil, err
		}
		if s.Research == nil {
			return nil, fail(http.StatusNotFound, "not_found", "Research documents are not available", "MID-20261211-12")
		}
		return s.Research.List(ctx, c, loc.Path)
	}
	t, err := s.resolve(ctx, c, loc)
	if err != nil {
		return nil, err
	}
	if err := need(t, LevelView); err != nil {
		return nil, err
	}
	if err := needExisting(t); err != nil {
		return nil, err
	}
	if !t.IsDir {
		return nil, badRequest("not_folder", "This item is not a folder", "MID-20261130-14")
	}
	entries, rerr := os.ReadDir(t.Disk)
	if rerr != nil {
		return nil, fail(500, "internal", "The folder could not be read", "MID-20261130-18")
	}
	drafts, _ := s.Store.DraftPaths(ctx, c.UserID, t.Root.ID, t.RootPath)
	locks := s.locksBelow(ctx, t)
	hide := s.Settings().Explorer.Hide
	items := []Item{}
	for _, e := range entries {
		name := e.Name()
		if hiddenName(name, hide) {
			continue
		}
		info, ierr := e.Info()
		if ierr != nil {
			continue
		}
		disk := filepath.Join(t.Disk, name)
		isDir := info.IsDir()
		if info.Mode()&os.ModeSymlink != 0 {
			// Links are followed only when they stay inside the folder.
			if contained(t.Base, disk) != nil {
				continue
			}
			if st, serr := os.Stat(disk); serr == nil {
				info, isDir = st, st.IsDir()
			} else {
				continue
			}
		}
		level := childLevel(c, t, name, isDir)
		if level == LevelNone {
			continue
		}
		item := Item{
			Name: name, Path: joinRel(t.Rel, name), IsFolder: isDir, Modified: info.ModTime(),
			CanEdit: level >= LevelEdit, AssistantPath: assistantPath(disk, isDir),
		}
		if !isDir {
			item.Size = info.Size()
			item.Kind = kindFor(name)
			item.HasDraft = drafts[joinRel(t.RootPath, name)]
			if l, locked := locks[joinRel(t.RootPath, name)]; locked {
				v := s.lockView(ctx, c, l, t.Loc.Space, t.Loc.RootID, item.Path)
				item.Lock = &v
				item.CanEdit = item.CanEdit && v.Mine
			}
		}
		if s.syncs(t.Root) {
			item.NotSynced = s.notAllowedReason(t.Root, joinRel(t.RootPath, name))
		}
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].IsFolder != items[j].IsFolder {
			return items[i].IsFolder
		}
		return strings.ToLower(items[i].Name) < strings.ToLower(items[j].Name)
	})
	out := &Listing{Location: t.Loc, Total: len(items), Level: t.Level.String(), CanEdit: t.Level >= LevelEdit,
		AssistantPath: assistantPath(t.Disk, true)}
	if len(items) > maxListing {
		items, out.Truncated = items[:maxListing], true
	}
	out.Items = items
	return out, nil
}

// TextResult is a text preview.
type TextResult struct {
	Text        string `json:"text"`
	Size        int64  `json:"size"`
	Truncated   bool   `json:"truncated"`
	FromEnd     bool   `json:"from_end"`
	Binary      bool   `json:"binary"`
	Fingerprint string `json:"fingerprint,omitempty"`
	Editable    bool   `json:"editable"`
	LineEnding  string `json:"line_ending"`
	Kind        string `json:"kind"`
}

// looksLikeText reports whether bytes read as UTF-8 text without NUL bytes.
func looksLikeText(b []byte) bool {
	if len(b) > 8192 {
		b = b[:8192]
	}
	for len(b) > 0 && !utf8FullRuneAtEnd(b) {
		b = b[:len(b)-1]
	}
	return !strings.ContainsRune(string(b), 0) && validUTF8(b)
}

// Text returns a file's text for preview: the first preview_max_mb, or the last for .log files.
func (s *Service) Text(ctx context.Context, c Caller, loc Location) (*TextResult, *apiError) {
	if loc.Space == "research" {
		if err := s.ready(); err != nil {
			return nil, err
		}
		if s.Research == nil {
			return nil, fail(http.StatusNotFound, "not_found", "Research documents are not available", "MID-20261211-26")
		}
		disk, _, name, rerr := s.Research.ResolveFile(ctx, c, loc.Path)
		if rerr != nil {
			return nil, rerr
		}
		buf, oerr := os.ReadFile(disk)
		if oerr != nil {
			return nil, fail(500, "internal", "The file could not be read", "MID-20261211-34")
		}
		text := strings.ToValidUTF8(string(buf), "")
		le := "lf"
		if strings.Contains(text, "\r\n") {
			le = "crlf"
		}
		return &TextResult{
			Text:        text,
			Size:        int64(len(buf)),
			Fingerprint: fingerprintBytes(buf),
			Editable:    true,
			LineEnding:  le,
			Kind:        kindFor(name),
		}, nil
	}
	t, err := s.resolve(ctx, c, loc)
	if err != nil {
		return nil, err
	}
	if err := need(t, LevelView); err != nil {
		return nil, err
	}
	if err := needExisting(t); err != nil {
		return nil, err
	}
	if t.IsDir {
		return nil, badRequest("not_file", "This item is a folder", "MID-20261130-21")
	}
	s.logRead(ctx, c, t, false, "")
	cfg := s.Settings().Explorer
	limit := int64(cfg.PreviewMaxMB) << 20
	size := t.Info.Size()
	res := &TextResult{Size: size, Kind: kindFor(t.Rel)}
	f, oerr := os.Open(t.Disk)
	if oerr != nil {
		return nil, fail(500, "internal", "The file could not be read", "MID-20261130-30")
	}
	defer f.Close()
	readSize := size
	if size > limit {
		readSize, res.Truncated = limit, true
		if extOf(t.Rel) == "log" {
			res.FromEnd = true
			if _, serr := f.Seek(size-limit, io.SeekStart); serr != nil {
				return nil, fail(500, "internal", "The file could not be read", "MID-20261130-39")
			}
		}
	}
	buf := make([]byte, readSize)
	n, _ := io.ReadFull(f, buf)
	buf = buf[:n]
	if res.Kind == "other" && !looksLikeText(buf) {
		res.Binary = true
		return res, nil
	}
	if res.FromEnd {
		buf = trimLeadingPartialRune(buf)
	} else if res.Truncated {
		buf = trimTrailingPartialRune(buf)
	}
	valid := validUTF8(buf)
	res.Text = strings.ToValidUTF8(string(buf), "�")
	if strings.Contains(res.Text, "\r\n") {
		res.LineEnding = "crlf"
	} else {
		res.LineEnding = "lf"
	}
	if !res.Truncated {
		res.Fingerprint = fingerprintBytes(buf)
	}
	res.Editable = t.Level >= LevelEdit && valid && !res.Truncated && editableKind(res.Kind) && size <= int64(cfg.EditMaxMB)<<20
	return res, nil
}

// File returns the disk path of a file the caller may view, for raw serving and downloads.
// File returns a file the caller may view, for showing it or, with download, sending it as a
// download; either is logged.
func (s *Service) File(ctx context.Context, c Caller, loc Location, download bool) (string, os.FileInfo, *apiError) {
	if loc.Space == "research" {
		if err := s.ready(); err != nil {
			return "", nil, err
		}
		if s.Research == nil {
			return "", nil, fail(http.StatusNotFound, "not_found", "Research documents are not available", "MID-20261211-56")
		}
		disk, _, _, rerr := s.Research.ResolveFile(ctx, c, loc.Path)
		if rerr != nil {
			return "", nil, rerr
		}
		info, serr := os.Stat(disk)
		if serr != nil {
			return "", nil, fail(http.StatusNotFound, "not_found", "This item does not exist", "MID-20261211-64")
		}
		return disk, info, nil
	}
	t, err := s.resolve(ctx, c, loc)
	if err != nil {
		return "", nil, err
	}
	if err := need(t, LevelView); err != nil {
		return "", nil, err
	}
	if err := needExisting(t); err != nil {
		return "", nil, err
	}
	if t.IsDir {
		return "", nil, badRequest("not_file", "This item is a folder", "MID-20261130-84")
	}
	s.logRead(ctx, c, t, download, "")
	return t.Disk, t.Info, nil
}

// checkNewName validates a new name in a folder: the naming rules, the path length, and no other
// item with the same name ignoring capitals (except except, the item being renamed).
func (s *Service) checkNewName(folder *target, name, except string) *apiError {
	cfg := s.Settings().Files
	if folder.Loc.Space == "workspace" {
		// The naming rules are for files that sync; inside a workspace only basic checks apply.
		if err := basicName(name); err != nil {
			return err
		}
	} else {
		if err := ValidateName(name, cfg.NameMaxChars); err != nil {
			return err
		}
		if err := ValidatePathLength(joinRel(folder.Rel, name), cfg.PathMaxChars); err != nil {
			return err
		}
	}
	entries, err := os.ReadDir(folder.Disk)
	if err != nil {
		return fail(500, "internal", "The folder could not be read", "MID-20261130-09")
	}
	for _, e := range entries {
		if e.Name() != except && sameName(e.Name(), name) {
			return fail(http.StatusConflict, "name_taken", "“"+e.Name()+"” already exists in this folder", "MID-20261130-13", "name", e.Name())
		}
	}
	return nil
}

func (s *Service) folderTarget(ctx context.Context, c Caller, loc Location) (*target, *apiError) {
	folder, err := s.resolve(ctx, c, loc)
	if err != nil {
		return nil, err
	}
	if err := need(folder, LevelView); err != nil {
		return nil, err
	}
	if err := needExisting(folder); err != nil {
		return nil, err
	}
	if !folder.IsDir {
		return nil, badRequest("not_folder", "This item is not a folder", "MID-20261130-31")
	}
	return folder, nil
}

// MakeFolder makes a folder in a folder.
func (s *Service) MakeFolder(ctx context.Context, c Caller, loc Location, name string) (*Item, *apiError) {
	folder, err := s.folderTarget(ctx, c, loc)
	if err != nil {
		return nil, err
	}
	if childLevel(c, folder, name, true) < LevelEdit {
		return nil, fail(http.StatusForbidden, "not_allowed", "You may not make folders here", "MID-20261130-43")
	}
	if err := s.checkNewName(folder, name, ""); err != nil {
		return nil, err
	}
	disk := filepath.Join(folder.Disk, name)
	if mkErr := os.Mkdir(disk, 0o755); mkErr != nil {
		return nil, fail(500, "internal", "The folder could not be made", "MID-20261130-50")
	}
	s.recordPut(ctx, folder.Root, joinRel(folder.RootPath, name), true, disk, c.UserID, SourceExplorer)
	return &Item{Name: name, Path: joinRel(folder.Rel, name), IsFolder: true, Modified: s.now(), CanEdit: true, AssistantPath: assistantPath(disk, true)}, nil
}

// MakeFile makes an empty file in a folder.
func (s *Service) MakeFile(ctx context.Context, c Caller, loc Location, name string) (*Item, *apiError) {
	folder, err := s.folderTarget(ctx, c, loc)
	if err != nil {
		return nil, err
	}
	if childLevel(c, folder, name, false) < LevelEdit {
		return nil, fail(http.StatusForbidden, "not_allowed", "You may not make files here", "MID-20261130-63")
	}
	if err := s.checkNewName(folder, name, ""); err != nil {
		return nil, err
	}
	disk := filepath.Join(folder.Disk, name)
	f, ferr := os.OpenFile(disk, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if ferr != nil {
		return nil, fail(500, "internal", "The file could not be made", "MID-20261130-71")
	}
	_ = f.Close()
	s.recordPut(ctx, folder.Root, joinRel(folder.RootPath, name), false, disk, c.UserID, SourceExplorer)
	return &Item{Name: name, Path: joinRel(folder.Rel, name), Kind: kindFor(name), Modified: s.now(), CanEdit: true, AssistantPath: assistantPath(disk, false)}, nil
}

// Upload stores an uploaded file in a folder. An existing file of the same name is replaced only
// when replace is set; its content is kept as a version first.
func (s *Service) Upload(ctx context.Context, c Caller, loc Location, name string, body io.Reader, replace bool) (*Item, *apiError) {
	folder, err := s.folderTarget(ctx, c, loc)
	if err != nil {
		return nil, err
	}
	if childLevel(c, folder, name, false) < LevelEdit {
		return nil, fail(http.StatusForbidden, "not_allowed", "You may not upload here", "MID-20261130-86")
	}
	disk := filepath.Join(folder.Disk, name)
	exists, isDir, _ := statItem(disk)
	if exists && (isDir || !replace) {
		if isDir {
			return nil, fail(http.StatusConflict, "name_taken", "“"+name+"” already exists in this folder", "MID-20261130-92", "name", name)
		}
		return nil, fail(http.StatusConflict, "upload_exists", "“"+name+"” already exists; choose Replace to replace it", "MID-20261130-94", "name", name)
	}
	except := ""
	if exists {
		except = name
	}
	if err := s.checkNewName(folder, name, except); err != nil {
		return nil, err
	}
	max := int64(s.Settings().Explorer.UploadMaxMB) << 20
	tmp := filepath.Join(folder.Disk, ".semos-upload-"+randomHex(8))
	f, ferr := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if ferr != nil {
		return nil, fail(500, "internal", "The upload could not be stored", "MID-20261130-07")
	}
	n, cerr := io.Copy(f, io.LimitReader(body, max+1))
	closeErr := f.Close()
	defer os.Remove(tmp)
	if cerr != nil || closeErr != nil {
		return nil, fail(500, "internal", "The upload could not be stored", "MID-20261130-13")
	}
	if n > max {
		mb := strconv.Itoa(s.Settings().Explorer.UploadMaxMB)
		return nil, fail(http.StatusRequestEntityTooLarge, "upload_too_large", "The file is larger than "+mb+" MB", "MID-20261130-17", "max", mb)
	}
	t := &target{Loc: folder.Loc, Root: folder.Root, Rel: joinRel(folder.Rel, name), RootPath: joinRel(folder.RootPath, name),
		Base: folder.Base, Disk: disk, Exists: exists}
	unlock := s.lock(disk)
	defer unlock()
	if exists {
		if err := s.checkWritable(ctx, c, t); err != nil {
			return nil, err
		}
		if err := s.capture(ctx, t); err != nil {
			return nil, err
		}
	}
	if rerr := os.Rename(tmp, disk); rerr != nil {
		return nil, fail(500, "internal", "The upload could not be stored", "MID-20261130-32")
	}
	if _, err := s.recordFileVersion(ctx, t, "upload", c.UserID); err != nil {
		return nil, err
	}
	return &Item{Name: name, Path: t.Rel, Kind: kindFor(name), Size: n, Modified: s.now(), CanEdit: true, AssistantPath: assistantPath(disk, false)}, nil
}

// changeLevel is the caller's level for renaming or deleting an item: for a shared folder only
// grants that include subfolders count, so nobody moves or removes content they cannot see.
func changeLevel(c Caller, t *target) Level {
	if t.Loc.Space != "shared" || !t.IsDir {
		return t.Level
	}
	return recursiveLevel(c, t.Grants, t.Rel)
}

// longestBelow returns the length of the longest path below a folder, relative to it.
func longestBelow(disk string) int {
	longest := 0
	_ = filepath.WalkDir(disk, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if rel, rerr := filepath.Rel(disk, p); rerr == nil && rel != "." {
			if n := len([]rune(filepath.ToSlash(rel))) + 1; n > longest {
				longest = n
			}
		}
		return nil
	})
	return longest
}

// Rename gives an item a new name in the same folder. Its versions, drafts and grants follow.
func (s *Service) Rename(ctx context.Context, c Caller, loc Location, name string) (*Item, *apiError) {
	t, err := s.resolve(ctx, c, loc)
	if err != nil {
		return nil, err
	}
	if err := need(t, LevelView); err != nil {
		return nil, err
	}
	if err := needExisting(t); err != nil {
		return nil, err
	}
	if t.Rel == "" {
		return nil, badRequest("top_fixed", "The top folder cannot be renamed", "MID-20261130-79")
	}
	if changeLevel(c, t) < LevelEdit {
		return nil, fail(http.StatusForbidden, "not_allowed", "You may not rename this item", "MID-20261130-82")
	}
	parentLoc := Location{Space: t.Loc.Space, RootID: t.Loc.RootID, Path: parentRel(t.Rel)}
	folder, err := s.resolve(ctx, c, parentLoc)
	if err != nil {
		return nil, err
	}
	oldName := baseRel(t.Rel)
	if name == oldName {
		return &Item{Name: name, Path: t.Rel, IsFolder: t.IsDir}, nil
	}
	if t.Loc.Space == "shared" && childLevel(c, folder, name, t.IsDir) < LevelEdit {
		return nil, fail(http.StatusForbidden, "not_allowed", "You may not use this name here", "MID-20261130-94")
	}
	if err := s.checkNewName(folder, name, oldName); err != nil {
		return nil, err
	}
	newRel := joinRel(folder.Rel, name)
	if t.IsDir {
		if err := ValidatePathLength(newRel+"/"+strings.Repeat("x", max(0, longestBelow(t.Disk)-1)), s.Settings().Files.PathMaxChars); err != nil {
			return nil, err
		}
	}
	newDisk := filepath.Join(folder.Disk, name)
	unlock := s.lock(t.Disk)
	defer unlock()
	if err := s.checkWritable(ctx, c, t); err != nil {
		return nil, err
	}
	if rerr := os.Rename(t.Disk, newDisk); rerr != nil {
		return nil, fail(500, "internal", "The item could not be renamed", "MID-20261130-12")
	}
	if t.Loc.Space == "shared" && t.IsDir {
		s.stopWalls(t.Disk)
	}
	s.recordMove(ctx, t.Root, t.RootPath, joinRel(folder.RootPath, name), t.IsDir, newDisk, c.UserID, SourceExplorer)
	s.moveLocks(ctx, t.Root, t.RootPath, joinRel(folder.RootPath, name))
	if merr := s.Store.MovePaths(ctx, t.Root.ID, t.RootPath, joinRel(folder.RootPath, name)); merr != nil {
		return nil, fail(500, "internal", "The item was renamed, but its history could not be moved", "MID-20261130-20")
	}
	return &Item{Name: name, Path: newRel, IsFolder: t.IsDir, Kind: map[bool]string{true: "", false: kindFor(name)}[t.IsDir],
		CanEdit: true, AssistantPath: assistantPath(newDisk, t.IsDir)}, nil
}

func (s *Service) trashDir(rootID int64, id int64) string {
	return filepath.Join(s.Settings().Files.StoreDir, strconv.FormatInt(rootID, 10), "trash", strconv.FormatInt(id, 10))
}

// moveAll moves a file or folder, copying when the two places are on different disks.
func moveAll(from, to string) error {
	if err := os.Rename(from, to); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrExist) && !isCrossDevice(err) {
		return err
	}
	if err := os.CopyFS(to, os.DirFS(from)); err != nil {
		info, statErr := os.Stat(from)
		if statErr != nil || info.IsDir() {
			return err
		}
		if err := copyFile(from, to); err != nil {
			return err
		}
	}
	return os.RemoveAll(from)
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// Delete moves an item to the trash.
func (s *Service) Delete(ctx context.Context, c Caller, loc Location) *apiError {
	return s.deleteChecked(ctx, c, loc, nil)
}

// deleteChecked is Delete with a check that runs under the item's lock just before the move, so
// nothing changes the item between the check and the delete. check may be nil.
func (s *Service) deleteChecked(ctx context.Context, c Caller, loc Location, check func(t *target) *apiError) *apiError {
	t, err := s.resolve(ctx, c, loc)
	if err != nil {
		return err
	}
	if err := need(t, LevelView); err != nil {
		return err
	}
	if err := needExisting(t); err != nil {
		return err
	}
	if t.Rel == "" {
		return badRequest("top_fixed", "The top folder cannot be deleted", "MID-20261130-85")
	}
	if changeLevel(c, t) < LevelEdit {
		return fail(http.StatusForbidden, "not_allowed", "You may not delete this item", "MID-20261130-88")
	}
	count, size := 1, int64(0)
	if t.IsDir {
		count = 0
		_ = filepath.WalkDir(t.Disk, func(p string, d fs.DirEntry, werr error) error {
			if werr == nil && !d.IsDir() {
				count++
				if info, ierr := d.Info(); ierr == nil {
					size += info.Size()
				}
			}
			return nil
		})
	} else {
		size = t.Info.Size()
	}
	unlock := s.lock(t.Disk)
	defer unlock()
	if err := s.checkWritable(ctx, c, t); err != nil {
		return err
	}
	if check != nil {
		if err := check(t); err != nil {
			return err
		}
	}
	item, ierr := s.Store.InsertTrash(ctx, TrashItem{RootID: t.Root.ID, Path: t.RootPath, IsFolder: t.IsDir, FileCount: count, Size: size, DeletedBy: c.UserID})
	if ierr != nil {
		return fail(500, "internal", "The item could not be moved to the trash", "MID-20261130-17")
	}
	dir := s.trashDir(t.Root.ID, item.ID)
	if merr := os.MkdirAll(dir, 0o755); merr == nil {
		if merr = moveAll(t.Disk, filepath.Join(dir, baseRel(t.Rel))); merr == nil {
			if t.Loc.Space == "shared" && t.IsDir {
				s.stopWalls(t.Disk)
			}
			s.recordDelete(ctx, t.Root, t.RootPath, c.UserID, SourceExplorer)
			s.endLocks(ctx, t.Root, t.RootPath, c.UserID)
			return nil
		}
	}
	_ = s.Store.DeleteTrash(ctx, item.ID)
	_ = os.RemoveAll(dir)
	return fail(500, "internal", "The item could not be moved to the trash", "MID-20261130-32")
}

// CountFiles returns how many files a folder holds, for the delete question.
func (s *Service) CountFiles(ctx context.Context, c Caller, loc Location) (int, *apiError) {
	t, err := s.resolve(ctx, c, loc)
	if err != nil {
		return 0, err
	}
	if err := need(t, LevelView); err != nil {
		return 0, err
	}
	count := 0
	_ = filepath.WalkDir(t.Disk, func(p string, d fs.DirEntry, werr error) error {
		if werr == nil && !d.IsDir() {
			count++
		}
		return nil
	})
	return count, nil
}

// TrashView is one trash item as the caller sees it.
type TrashView struct {
	ID            int64     `json:"id"`
	Name          string    `json:"name"`
	Location      Location  `json:"location"`
	RootName      string    `json:"root_name"`
	IsFolder      bool      `json:"is_folder"`
	Kind          string    `json:"kind,omitempty"`
	FileCount     int       `json:"file_count"`
	Size          int64     `json:"size"`
	DeletedBy     string    `json:"deleted_by"`
	DeletedByName string    `json:"deleted_by_name"`
	DeletedAt     time.Time `json:"deleted_at"`
}

// places knows where the caller's own spaces are, to turn stored root-relative paths (versions,
// trash) back into the caller's locations.
type places struct {
	caller      Caller
	cloudRootID int64
	workspaces  []Workspace
}

func (s *Service) placesOf(ctx context.Context, c Caller) places {
	p := places{caller: c}
	if root, ok, err := s.Store.CloudRoot(ctx, c.UserID); err == nil && ok {
		p.cloudRootID = root.ID
	}
	if ws, err := s.Store.ListWorkspaces(ctx, c.UserID, true); err == nil {
		p.workspaces = ws
	}
	return p
}

// locate turns a root and a root-relative path into the caller's location, or false when the
// path is in another user's Cloud Files or workspace. A deleted workspace's own folder maps to
// that workspace's top, so its trash item can be restored.
func (p places) locate(root Root, rootPath string) (Location, *Workspace, bool) {
	switch root.Kind {
	case "user":
		if root.ID != p.cloudRootID || !isWithin(rootPath, p.caller.UserID) {
			return Location{}, nil, false
		}
		return Location{Space: "cloud", Path: strings.TrimPrefix(strings.TrimPrefix(rootPath, p.caller.UserID), "/")}, nil, true
	case "workspace", "host":
		for i := range p.workspaces {
			ws := &p.workspaces[i]
			if ws.RootID == root.ID && isWithin(rootPath, ws.Path) {
				return Location{Space: "workspace", RootID: ws.ID, Path: strings.TrimPrefix(strings.TrimPrefix(rootPath, ws.Path), "/")}, ws, true
			}
		}
		return Location{}, nil, false
	}
	return Location{Space: "shared", RootID: root.ID, Path: rootPath}, nil, true
}

// visibleTrash returns the trash items the caller may see and the level each allows.
func (s *Service) visibleTrash(ctx context.Context, c Caller) ([]TrashView, map[int64]TrashItem, *apiError) {
	if err := s.ready(); err != nil {
		return nil, nil, err
	}
	roots := map[int64]Root{}
	pl := s.placesOf(ctx, c)
	if pl.cloudRootID != 0 {
		if root, ok, err := s.Store.GetRoot(ctx, pl.cloudRootID); err == nil && ok {
			roots[root.ID] = root
		}
	}
	for _, ws := range pl.workspaces {
		if _, seen := roots[ws.RootID]; !seen {
			if root, ok, err := s.Store.GetRoot(ctx, ws.RootID); err == nil && ok {
				roots[root.ID] = root
			}
		}
	}
	grants, err := s.Store.GrantsForCaller(ctx, c.UserID, c.Roles)
	if err != nil {
		return nil, nil, fail(500, "internal", "The trash could not be read", "MID-20261130-31")
	}
	byRoot := map[int64][]Grant{}
	for _, g := range grants {
		if _, seen := roots[g.RootID]; !seen {
			if root, ok, rerr := s.Store.GetRoot(ctx, g.RootID); rerr == nil && ok {
				roots[root.ID] = root
			}
		}
	}
	ids := []int64{}
	for id, root := range roots {
		ids = append(ids, id)
		if root.Kind == "shared" {
			all, gerr := s.Store.GrantsForRoot(ctx, id)
			if gerr != nil {
				return nil, nil, fail(500, "internal", "The trash could not be read", "MID-20261130-47")
			}
			byRoot[id] = all
		}
	}
	since := s.now().AddDate(0, 0, -s.Settings().Files.TrashDays)
	items, err := s.Store.ListTrash(ctx, ids, since)
	if err != nil {
		return nil, nil, fail(500, "internal", "The trash could not be read", "MID-20261130-55")
	}
	views, raw, deleters := []TrashView{}, map[int64]TrashItem{}, []string{}
	for _, it := range items {
		root := roots[it.RootID]
		loc, ws, ok := pl.locate(root, it.Path)
		if !ok || (ws != nil && ws.DeletedAt != nil && loc.Path != "") {
			continue
		}
		name := baseRel(it.Path)
		if ws != nil && loc.Path == "" {
			if ws.DeletedAt == nil {
				continue
			}
			name = ws.Name
		}
		if root.Kind == "shared" && LevelFor(c, byRoot[root.ID], it.Path, it.IsFolder) < LevelEdit {
			continue
		}
		kind := ""
		if !it.IsFolder {
			kind = kindFor(name)
		}
		views = append(views, TrashView{ID: it.ID, Name: name, Location: loc, RootName: root.Name, IsFolder: it.IsFolder, Kind: kind,
			FileCount: it.FileCount, Size: it.Size, DeletedBy: it.DeletedBy, DeletedAt: it.DeletedAt})
		raw[it.ID] = it
		deleters = append(deleters, it.DeletedBy)
	}
	names := s.names(ctx, deleters)
	for i := range views {
		views[i].DeletedByName = names[views[i].DeletedBy]
	}
	return views, raw, nil
}

// Trash lists the items the caller may restore.
func (s *Service) Trash(ctx context.Context, c Caller) ([]TrashView, *apiError) {
	views, _, err := s.visibleTrash(ctx, c)
	return views, err
}

// TrashFile returns a deleted file's content for viewing, read-only, to those who may restore it.
// Its versions are read as any file's are, at its old location.
func (s *Service) TrashFile(ctx context.Context, c Caller, id int64, download bool) (string, string, *apiError) {
	views, raw, err := s.visibleTrash(ctx, c)
	if err != nil {
		return "", "", err
	}
	for _, v := range views {
		if v.ID != id {
			continue
		}
		if v.IsFolder {
			return "", "", badRequest("not_file", "This item is a folder", "MID-20261207-08")
		}
		item := raw[id]
		disk := filepath.Join(s.trashDir(item.RootID, item.ID), v.Name)
		if exists, isDir, _ := statItem(disk); !exists || isDir {
			return "", "", fail(http.StatusNotFound, "not_found", "This item is not in your trash", "MID-20261207-13")
		}
		if root, ok, _ := s.Store.GetRoot(ctx, item.RootID); ok {
			s.logRead(ctx, c, &target{Root: root, RootPath: item.Path}, download, "In the trash")
		}
		return disk, v.Name, nil
	}
	return "", "", fail(http.StatusNotFound, "not_found", "This item is not in your trash", "MID-20261207-20")
}

// Restore puts a trash item back where it was, if that place is free.
func (s *Service) Restore(ctx context.Context, c Caller, id int64) (*TrashView, *apiError) {
	views, raw, err := s.visibleTrash(ctx, c)
	if err != nil {
		return nil, err
	}
	var view *TrashView
	for i := range views {
		if views[i].ID == id {
			view = &views[i]
		}
	}
	if view == nil {
		return nil, fail(http.StatusNotFound, "not_found", "This item is not in your trash", "MID-20261130-36")
	}
	item := raw[id]
	if view.Location.Space == "workspace" && view.Location.Path == "" {
		return s.restoreWorkspace(ctx, c, view, item)
	}
	parentLoc := view.Location
	parentLoc.Path = parentRel(view.Location.Path)
	// The folders above may be gone too; they are made again.
	base, rerr := s.resolve(ctx, c, Location{Space: parentLoc.Space, RootID: parentLoc.RootID})
	if rerr != nil {
		return nil, rerr
	}
	parentDisk := diskPath(base.Base, parentLoc.Path)
	if cerr := contained(base.Base, parentDisk); cerr != nil {
		return nil, cerr
	}
	if merr := os.MkdirAll(parentDisk, 0o755); merr != nil {
		return nil, fail(500, "internal", "The folder to restore into could not be made", "MID-20261130-54")
	}
	if entries, derr := os.ReadDir(parentDisk); derr == nil {
		for _, e := range entries {
			if sameName(e.Name(), view.Name) {
				return nil, fail(http.StatusConflict, "restore_taken", "“"+e.Name()+"” already exists where this item was; it stays in the trash", "MID-20261130-59", "name", e.Name())
			}
		}
	}
	dest := filepath.Join(parentDisk, view.Name)
	unlock := s.lock(dest)
	defer unlock()
	dir := s.trashDir(item.RootID, item.ID)
	if merr := moveAll(filepath.Join(dir, view.Name), dest); merr != nil {
		return nil, fail(500, "internal", "The item could not be restored", "MID-20261130-68")
	}
	_ = os.RemoveAll(dir)
	if item.IsFolder {
		s.recordTree(asRestore(ctx), base.Root, item.Path, dest, c.UserID, SourceExplorer)
	} else {
		s.recordPut(asRestore(ctx), base.Root, item.Path, false, dest, c.UserID, SourceExplorer)
	}
	if derr := s.Store.DeleteTrash(ctx, item.ID); derr != nil {
		return nil, fail(500, "internal", "The item was restored, but the trash record could not be removed", "MID-20261130-77")
	}
	return view, nil
}
