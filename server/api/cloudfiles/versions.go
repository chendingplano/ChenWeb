package cloudfiles

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

func validUTF8(b []byte) bool { return utf8.Valid(b) }

func utf8FullRuneAtEnd(b []byte) bool {
	for i := len(b) - 1; i >= 0 && i >= len(b)-utf8.UTFMax; i-- {
		if utf8.RuneStart(b[i]) {
			return utf8.FullRune(b[i:])
		}
	}
	return true
}

func trimTrailingPartialRune(b []byte) []byte {
	for len(b) > 0 && !utf8FullRuneAtEnd(b) {
		b = b[:len(b)-1]
	}
	return b
}

func trimLeadingPartialRune(b []byte) []byte {
	for len(b) > 0 && !utf8.RuneStart(b[0]) {
		b = b[1:]
	}
	return b
}

func isCrossDevice(err error) bool { return errors.Is(err, syscall.EXDEV) }

func fingerprintBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// fingerprintFile returns a file's fingerprint and size; "" when it does not exist.
func fingerprintFile(p string) (string, int64, error) {
	f, err := os.Open(p)
	if errors.Is(err, os.ErrNotExist) {
		return "", 0, nil
	}
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// atomicWrite writes data to a hidden temporary file beside p and renames it into place, keeping
// p's permissions, so no reader ever sees half a file.
func atomicWrite(p string, data []byte) error {
	mode := os.FileMode(0o644)
	if info, err := os.Stat(p); err == nil {
		mode = info.Mode().Perm()
	}
	tmp := filepath.Join(filepath.Dir(p), ".semos-tmp-"+randomHex(8))
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func (s *Service) versionsDir(rootID int64) string {
	return filepath.Join(s.Settings().Files.StoreDir, strconv.FormatInt(rootID, 10), "versions")
}

func (s *Service) blobPath(rootID int64, fp string) string {
	return filepath.Join(s.versionsDir(rootID), fp[:2], fp)
}

// putBlob stores content once per fingerprint in the root's version store.
func (s *Service) putBlob(rootID int64, src io.Reader) (string, int64, error) {
	dir := s.versionsDir(rootID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", 0, err
	}
	tmp, err := os.CreateTemp(dir, ".incoming-")
	if err != nil {
		return "", 0, err
	}
	defer os.Remove(tmp.Name())
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), src)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", 0, err
	}
	fp := hex.EncodeToString(h.Sum(nil))
	final := s.blobPath(rootID, fp)
	if _, statErr := os.Stat(final); statErr == nil {
		return fp, n, nil
	}
	if err := os.MkdirAll(filepath.Dir(final), 0o755); err != nil {
		return "", 0, err
	}
	return fp, n, os.Rename(tmp.Name(), final)
}

func (s *Service) putBlobFile(rootID int64, p string) (string, int64, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	return s.putBlob(rootID, f)
}

// capture keeps a file's current content as a version found on the server when no version
// holds it yet. Such a version replaces the newest one instead of adding one when that one was
// also found on the server and began less than version_window_minutes ago.
func (s *Service) capture(ctx context.Context, t *target) *apiError {
	exists, isDir, _ := statItem(t.Disk)
	if !exists || isDir {
		return nil
	}
	fp, _, err := fingerprintFile(t.Disk)
	if err != nil {
		return fail(500, "internal", "The file could not be read", "MID-20261130-59")
	}
	newest, found, err := s.Store.NewestVersion(ctx, t.Root.ID, t.RootPath)
	if err != nil {
		return fail(500, "internal", "The file's versions could not be read", "MID-20261130-63")
	}
	if found && newest.Fingerprint == fp {
		return nil
	}
	fp, size, err := s.putBlobFile(t.Root.ID, t.Disk)
	if err != nil {
		return fail(500, "internal", "The file's current content could not be kept", "MID-20261130-70")
	}
	window := time.Duration(s.Settings().Files.VersionWindowMinutes) * time.Minute
	if found && newest.Source == "server" && s.now().Sub(newest.CreatedAt) < window {
		err = s.Store.ReplaceVersion(ctx, newest.ID, fp, size)
	} else {
		_, err = s.Store.InsertVersion(ctx, Version{RootID: t.Root.ID, Path: t.RootPath, Fingerprint: fp, Size: size, Source: "server"})
	}
	if err != nil {
		return fail(500, "internal", "The file's current content could not be kept", "MID-20261130-79")
	}
	return nil
}

// recordFileVersion keeps the file now on disk as a new version.
func (s *Service) recordFileVersion(ctx context.Context, t *target, source, userID string) (Version, *apiError) {
	fp, size, err := s.putBlobFile(t.Root.ID, t.Disk)
	if err != nil {
		return Version{}, fail(500, "internal", "The new version could not be kept", "MID-20261130-88")
	}
	v, err := s.Store.InsertVersion(ctx, Version{RootID: t.Root.ID, Path: t.RootPath, Fingerprint: fp, Size: size, Source: source, UserID: userID})
	if err != nil {
		return Version{}, fail(500, "internal", "The new version could not be kept", "MID-20261130-92")
	}
	if source == "restore" {
		ctx = asRestore(ctx)
	}
	s.recordPut(ctx, t.Root, t.RootPath, false, t.Disk, userID, versionEventSource(source))
	return v, nil
}

// editTarget resolves a file the caller may edit as text.
func (s *Service) editTarget(ctx context.Context, c Caller, loc Location) (*target, *apiError) {
	t, err := s.resolve(ctx, c, loc)
	if err != nil {
		return nil, err
	}
	if err := need(t, LevelView); err != nil {
		return nil, err
	}
	if err := need(t, LevelEdit); err != nil {
		return nil, err
	}
	if t.IsDir {
		return nil, badRequest("not_file", "This item is a folder", "MID-20261130-14")
	}
	if !editableKind(kindFor(t.Rel)) {
		return nil, badRequest("not_editable", "This kind of file cannot be edited", "MID-20261130-17")
	}
	return t, nil
}

func (s *Service) checkBodySize(body string) *apiError {
	max := s.Settings().Explorer.EditMaxMB
	if len(body) > max<<20 {
		mb := strconv.Itoa(max)
		return fail(http.StatusRequestEntityTooLarge, "edit_too_large", "The text is larger than "+mb+" MB", "MID-20261130-26", "max", mb)
	}
	return nil
}

// DraftView is the caller's draft of a file.
type DraftView struct {
	Body            string    `json:"body"`
	BaseFingerprint string    `json:"base_fingerprint"`
	EditorID        string    `json:"editor_id"`
	UpdatedAt       time.Time `json:"updated_at"`
	FileExists      bool      `json:"file_exists"`
}

// GetDraft returns the caller's draft of a file, or nil.
func (s *Service) GetDraft(ctx context.Context, c Caller, loc Location) (*DraftView, *apiError) {
	if loc.Space == "research" {
		if s.Research == nil {
			return nil, fail(http.StatusNotFound, "not_found", "Research documents are not available", "MID-20261211-45")
		}
		return s.Research.GetDraft(ctx, c, loc.Path)
	}
	t, err := s.resolve(ctx, c, loc)
	if err != nil {
		return nil, err
	}
	d, found, derr := s.Store.GetDraft(ctx, c.UserID, t.Root.ID, t.RootPath)
	if derr != nil {
		return nil, fail(500, "internal", "Your draft could not be read", "MID-20261130-48")
	}
	if !found {
		return nil, nil
	}
	return &DraftView{Body: d.Body, BaseFingerprint: d.BaseFingerprint, EditorID: d.EditorID, UpdatedAt: d.UpdatedAt, FileExists: t.Exists}, nil
}

// SaveDraft stores the caller's draft. Another editor window's draft is replaced only with
// takeOver (Edit here).
func (s *Service) SaveDraft(ctx context.Context, c Caller, loc Location, body, base, editorID string, takeOver bool) (*DraftView, *apiError) {
	if loc.Space == "research" {
		if s.Research == nil {
			return nil, fail(http.StatusNotFound, "not_found", "Research documents are not available", "MID-20261211-64")
		}
		if err := s.checkBodySize(body); err != nil {
			return nil, err
		}
		return s.Research.SaveDraft(ctx, c, loc.Path, body, base, editorID)
	}
	t, err := s.editTarget(ctx, c, loc)
	if err != nil {
		return nil, err
	}
	if err := s.checkBodySize(body); err != nil {
		return nil, err
	}
	if editorID == "" {
		return nil, badRequest("editor_missing", "The editor window has no ID", "MID-20261130-67")
	}
	existing, found, derr := s.Store.GetDraft(ctx, c.UserID, t.Root.ID, t.RootPath)
	if derr != nil {
		return nil, fail(500, "internal", "Your draft could not be read", "MID-20261130-71")
	}
	if found && existing.EditorID != editorID && !takeOver {
		return nil, fail(http.StatusConflict, "draft_elsewhere", "You are editing this file in another window", "MID-20261130-74",
			"updated_at", existing.UpdatedAt.Format(time.RFC3339))
	}
	d := Draft{UserID: c.UserID, RootID: t.Root.ID, Path: t.RootPath, Body: body, BaseFingerprint: base, EditorID: editorID}
	if serr := s.Store.SaveDraft(ctx, d); serr != nil {
		return nil, fail(500, "internal", "Your draft could not be saved", "MID-20261130-79")
	}
	return &DraftView{Body: body, BaseFingerprint: base, EditorID: editorID, UpdatedAt: s.now(), FileExists: t.Exists}, nil
}

// DiscardDraft removes the caller's draft of a file.
func (s *Service) DiscardDraft(ctx context.Context, c Caller, loc Location) *apiError {
	if loc.Space == "research" {
		if s.Research == nil {
			return fail(http.StatusNotFound, "not_found", "Research documents are not available", "MID-20261211-94")
		}
		return s.Research.DiscardDraft(ctx, c, loc.Path)
	}
	t, err := s.resolve(ctx, c, loc)
	if err != nil {
		return err
	}
	if derr := s.Store.DeleteDraft(ctx, c.UserID, t.Root.ID, t.RootPath); derr != nil {
		return fail(500, "internal", "Your draft could not be removed", "MID-20261130-91")
	}
	return nil
}

// SyncResult reports a sync.
type SyncResult struct {
	Fingerprint string   `json:"fingerprint"`
	VersionID   int64    `json:"version_id"`
	Location    Location `json:"location"`
}

// conflictName names a conflict copy: <name>-conflict-web-<yyyymmdd>-<hhmm>.<ext>.
func conflictName(name string, at time.Time, n int) string {
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	suffix := "-conflict-web-" + at.Format("20060102-1504")
	if n > 1 {
		suffix += "-" + strconv.Itoa(n)
	}
	return stem + suffix + ext
}

// Sync writes text to a file. mode "normal" refuses when the file changed since base; "replace"
// writes anyway (the other change stays as the previous version); "keep_both" writes the text as
// a conflict copy beside the file. The caller's draft is removed after a successful sync.
func (s *Service) Sync(ctx context.Context, c Caller, loc Location, body, base, mode string) (*SyncResult, *apiError) {
	if loc.Space == "research" {
		if s.Research == nil {
			return nil, fail(http.StatusNotFound, "not_found", "Research documents are not available", "MID-20261211-31")
		}
		if err := s.checkBodySize(body); err != nil {
			return nil, err
		}
		return s.Research.Sync(ctx, c, loc.Path, body)
	}
	t, err := s.editTarget(ctx, c, loc)
	if err != nil {
		return nil, err
	}
	if err := s.checkBodySize(body); err != nil {
		return nil, err
	}
	if mode == "keep_both" {
		return s.keepBoth(ctx, c, t, body)
	}
	if mode != "normal" && mode != "replace" {
		return nil, badRequest("mode_invalid", "The sync mode must be normal, replace or keep_both", "MID-20261130-29")
	}
	if !t.Exists {
		return nil, fail(http.StatusConflict, "file_gone", "The file no longer exists; save your text as a new file", "MID-20261130-32")
	}
	unlock := s.lock(t.Disk)
	defer unlock()
	if err := s.checkWritable(ctx, c, t); err != nil {
		return nil, err
	}
	current, _, ferr := fingerprintFile(t.Disk)
	if ferr != nil {
		return nil, fail(500, "internal", "The file could not be read", "MID-20261130-41")
	}
	if mode == "normal" && current != base {
		if s.syncs(t.Root) {
			s.event(ctx, s.originFor(ctx, c.UserID, SourceExplorer), t.Root, t.RootPath, EventConflict, "The file changed since editing began")
		}
		return nil, fail(http.StatusConflict, "changed_meanwhile", "The file changed since you began editing", "MID-20261130-47", "fingerprint", current)
	}
	if err := s.capture(ctx, t); err != nil {
		return nil, err
	}
	if werr := atomicWrite(t.Disk, []byte(body)); werr != nil {
		return nil, fail(500, "internal", "The file could not be written", "MID-20261130-53")
	}
	v, verr := s.recordFileVersion(ctx, t, "explorer", c.UserID)
	if verr != nil {
		return nil, verr
	}
	_ = s.Store.DeleteDraft(ctx, c.UserID, t.Root.ID, t.RootPath)
	return &SyncResult{Fingerprint: v.Fingerprint, VersionID: v.ID, Location: t.Loc}, nil
}

func (s *Service) keepBoth(ctx context.Context, c Caller, t *target, body string) (*SyncResult, *apiError) {
	folder, err := s.resolve(ctx, c, Location{Space: t.Loc.Space, RootID: t.Loc.RootID, Path: parentRel(t.Rel)})
	if err != nil {
		return nil, err
	}
	var name string
	for n := 1; n < 100; n++ {
		name = conflictName(baseRel(t.Rel), s.now(), n)
		if s.checkNewName(folder, name, "") == nil {
			break
		}
	}
	if childLevel(c, folder, name, false) < LevelEdit {
		return nil, fail(http.StatusForbidden, "not_allowed", "You may not make files here", "MID-20261130-76")
	}
	if err := s.checkNewName(folder, name, ""); err != nil {
		return nil, err
	}
	copyTarget := &target{Loc: Location{Space: t.Loc.Space, RootID: t.Loc.RootID, Path: joinRel(folder.Rel, name)}, Root: t.Root,
		Rel: joinRel(folder.Rel, name), RootPath: joinRel(folder.RootPath, name), Base: t.Base, Disk: filepath.Join(folder.Disk, name)}
	if werr := atomicWrite(copyTarget.Disk, []byte(body)); werr != nil {
		return nil, fail(500, "internal", "The conflict copy could not be written", "MID-20261130-84")
	}
	v, verr := s.recordFileVersion(ctx, copyTarget, "explorer", c.UserID)
	if verr != nil {
		return nil, verr
	}
	_ = s.Store.DeleteDraft(ctx, c.UserID, t.Root.ID, t.RootPath)
	return &SyncResult{Fingerprint: v.Fingerprint, VersionID: v.ID, Location: copyTarget.Loc}, nil
}

// BeaconSync is the sync sent as a browser tab closes: it stores the text as the draft when
// given (base is the fingerprint the edits began from, for a draft not saved yet), then syncs the
// draft normally. A conflict leaves the draft in place.
func (s *Service) BeaconSync(ctx context.Context, c Caller, loc Location, body *string, base, editorID string) *apiError {
	if loc.Space == "research" {
		if s.Research == nil {
			return fail(http.StatusNotFound, "not_found", "Research documents are not available", "MID-20261211-17")
		}
		if body != nil {
			_, err := s.Research.SaveDraft(ctx, c, loc.Path, *body, base, editorID)
			return err
		}
		return nil
	}
	t, err := s.editTarget(ctx, c, loc)
	if err != nil {
		return err
	}
	d, found, derr := s.Store.GetDraft(ctx, c.UserID, t.Root.ID, t.RootPath)
	if derr != nil {
		return fail(500, "internal", "Your draft could not be read", "MID-20261130-04")
	}
	if !found {
		if body == nil {
			return nil
		}
		d = Draft{BaseFingerprint: base, EditorID: editorID}
	}
	if body != nil && d.EditorID == editorID {
		if _, serr := s.SaveDraft(ctx, c, loc, *body, d.BaseFingerprint, editorID, false); serr != nil {
			return serr
		}
		d.Body = *body
	}
	_, err = s.Sync(ctx, c, loc, d.Body, d.BaseFingerprint, "normal")
	return err
}

// VersionView is a version as listed.
type VersionView struct {
	Version
	UserName string `json:"user_name"`
	Newest   bool   `json:"newest"`
}

// Versions lists a file's versions, newest first.
func (s *Service) Versions(ctx context.Context, c Caller, loc Location) ([]VersionView, *apiError) {
	if loc.Space == "research" {
		if s.Research == nil {
			return nil, fail(http.StatusNotFound, "not_found", "Research documents are not available", "MID-20261211-57")
		}
		return s.Research.ListVersions(ctx, c, loc.Path)
	}
	t, err := s.resolve(ctx, c, loc)
	if err != nil {
		return nil, err
	}
	if err := need(t, LevelView); err != nil {
		return nil, err
	}
	vs, verr := s.Store.ListVersions(ctx, t.Root.ID, t.RootPath)
	if verr != nil {
		return nil, fail(500, "internal", "The versions could not be read", "MID-20261130-40")
	}
	ids := []string{}
	for _, v := range vs {
		if v.UserID != "" {
			ids = append(ids, v.UserID)
		}
	}
	names := s.names(ctx, ids)
	out := make([]VersionView, 0, len(vs))
	for i, v := range vs {
		out = append(out, VersionView{Version: v, UserName: names[v.UserID], Newest: i == 0})
	}
	return out, nil
}

// versionTarget finds a version and its file, checking the caller's level on the file.
func (s *Service) versionTarget(ctx context.Context, c Caller, id int64, level Level) (Version, *target, *apiError) {
	v, found, err := s.Store.GetVersion(ctx, id)
	if err != nil {
		return Version{}, nil, fail(500, "internal", "The version could not be read", "MID-20261130-60")
	}
	if !found {
		return Version{}, nil, fail(http.StatusNotFound, "not_found", "This version does not exist", "MID-20261130-63")
	}
	root, ok, rerr := s.Store.GetRoot(ctx, v.RootID)
	if rerr != nil || !ok {
		return Version{}, nil, fail(http.StatusNotFound, "not_found", "This version does not exist", "MID-20261130-67")
	}
	loc, _, ok := s.placesOf(ctx, c).locate(root, v.Path)
	if !ok {
		return Version{}, nil, fail(http.StatusNotFound, "not_found", "This version does not exist", "MID-20261130-71")
	}
	t, terr := s.resolve(ctx, c, loc)
	if terr != nil {
		return Version{}, nil, terr
	}
	if err := need(t, LevelView); err != nil {
		return Version{}, nil, err
	}
	if err := need(t, level); err != nil {
		return Version{}, nil, err
	}
	return v, t, nil
}

// VersionFile returns the stored content of a version the caller may see.
func (s *Service) VersionFile(ctx context.Context, c Caller, id int64, download bool) (string, string, *apiError) {
	v, t, err := s.versionTarget(ctx, c, id, LevelView)
	if err != nil {
		return "", "", err
	}
	s.logRead(ctx, c, t, download, "An older version, from "+v.CreatedAt.UTC().Format(time.RFC3339))
	return s.blobPath(v.RootID, v.Fingerprint), baseRel(t.Rel), nil
}

// RestoreVersion writes a version's content to its file as a new version.
func (s *Service) RestoreVersion(ctx context.Context, c Caller, id int64) (*SyncResult, *apiError) {
	v, t, err := s.versionTarget(ctx, c, id, LevelEdit)
	if err != nil {
		return nil, err
	}
	data, rerr := os.ReadFile(s.blobPath(v.RootID, v.Fingerprint))
	if rerr != nil {
		return nil, fail(500, "internal", "The version's content could not be read", "MID-20261130-04")
	}
	unlock := s.lock(t.Disk)
	defer unlock()
	if err := s.checkWritable(ctx, c, t); err != nil {
		return nil, err
	}
	if err := s.capture(ctx, t); err != nil {
		return nil, err
	}
	if werr := atomicWrite(t.Disk, data); werr != nil {
		return nil, fail(500, "internal", "The file could not be written", "MID-20261130-15")
	}
	nv, verr := s.recordFileVersion(ctx, t, "restore", c.UserID)
	if verr != nil {
		return nil, verr
	}
	return &SyncResult{Fingerprint: nv.Fingerprint, VersionID: nv.ID, Location: t.Loc}, nil
}

// KeepVersion marks or unmarks a version as kept.
func (s *Service) KeepVersion(ctx context.Context, c Caller, id int64, kept bool) *apiError {
	v, t, err := s.versionTarget(ctx, c, id, LevelEdit)
	if err != nil {
		return err
	}
	if err := s.Store.SetVersionKept(ctx, id, kept); err != nil {
		return fail(500, "internal", "The version could not be changed", "MID-20261130-31")
	}
	if s.syncs(t.Root) {
		kind := EventKeep
		if !kept {
			kind = EventUnkeep
		}
		s.event(ctx, s.originFor(ctx, c.UserID, SourceExplorer), t.Root, t.RootPath, kind, "The version from "+v.CreatedAt.UTC().Format(time.RFC3339))
	}
	return nil
}
