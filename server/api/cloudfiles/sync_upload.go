package cloudfiles

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"
)

// Resumable uploads from devices (openspec cloud-file-sync-service). A device begins an upload with
// the file's place, the fingerprint it last saw (empty for a new file), its size and sha256, sends
// the bytes in pieces at offsets, and commits. The pieces sit in <store_dir>/uploads/ and are
// removed on commit, on a failed checksum, or after uploadMaxAge.

const uploadMaxAge = 24 * time.Hour

var (
	sha256Pattern   = regexp.MustCompile(`^[0-9a-f]{64}$`)
	uploadIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

// uploadMeta is kept beside an upload's bytes as <id>.json.
type uploadMeta struct {
	ID        string    `json:"id"`
	UserID    string    `json:"user_id"`
	DeviceID  int64     `json:"device_id"`
	Location  Location  `json:"location"`
	Base      string    `json:"base_fingerprint"`
	Size      int64     `json:"size"`
	SHA256    string    `json:"sha256"`
	CreatedAt time.Time `json:"created_at"`
}

// UploadState is what a device learns about an upload: where to continue.
type UploadState struct {
	ID     string `json:"upload_id"`
	Offset int64  `json:"offset"`
	Size   int64  `json:"size"`
}

// PutResult is what a committed upload or a made folder answers.
type PutResult struct {
	Location    Location `json:"location"`
	Fingerprint string   `json:"fingerprint,omitempty"`
	Size        int64    `json:"size"`
	VersionID   int64    `json:"version_id,omitempty"`
}

func (s *Service) uploadsDir() string {
	return filepath.Join(s.Settings().Files.StoreDir, "uploads")
}

func (s *Service) uploadPart(id string) string { return filepath.Join(s.uploadsDir(), id+".part") }
func (s *Service) uploadMetaPath(id string) string {
	return filepath.Join(s.uploadsDir(), id+".json")
}

// syncSpace refuses places that do not sync: only Cloud Files and shared roots do.
func syncSpace(loc Location) *apiError {
	if loc.Space != "cloud" && loc.Space != "shared" {
		return badRequest("space_invalid", "The place must be cloud or shared", "MID-20261207-68")
	}
	return nil
}

// checkWritable refuses a change to a file that another user has locked.
func (s *Service) checkWritable(ctx context.Context, c Caller, t *target) *apiError {
	if s.SyncData == nil || t.Root.Kind != "shared" {
		return nil
	}
	l, found, err := s.SyncData.ActiveLock(ctx, t.Root.ID, t.RootPath, s.now())
	if err != nil {
		return fail(500, "internal", "The file's lock could not be read", "MID-20261207-80")
	}
	if found && l.UserID != c.UserID {
		names := s.names(ctx, []string{l.UserID})
		holder := names[l.UserID]
		if holder == "" {
			holder = l.UserID
		}
		until := l.ExpiresAt.UTC().Format(time.RFC3339)
		return fail(http.StatusLocked, "locked", "“"+baseRel(t.Rel)+"” is locked by "+holder+" until "+until, "MID-20261207-89",
			"holder", holder, "until", until)
	}
	return nil
}

// checkPut checks that the caller may write a file at loc whose server copy is still the one with
// fingerprint base (empty: no file there yet). It returns the file's target.
func (s *Service) checkPut(ctx context.Context, c Caller, loc Location, base string) (*target, *apiError) {
	if err := syncSpace(loc); err != nil {
		return nil, err
	}
	t, err := s.resolve(ctx, c, loc)
	if err != nil {
		return nil, err
	}
	if t.Rel == "" {
		return nil, badRequest("top_fixed", "The top folder cannot be written", "MID-20261207-06")
	}
	folder, err := s.folderTarget(ctx, c, Location{Space: t.Loc.Space, RootID: t.Loc.RootID, Path: parentRel(t.Rel)})
	if err != nil {
		return nil, err
	}
	name := baseRel(t.Rel)
	if lvl := childLevel(c, folder, name, false); lvl < LevelEdit {
		if lvl == LevelNone {
			return nil, fail(http.StatusNotFound, "not_found", "This item does not exist or is not shared with you", "MID-20261207-15")
		}
		return nil, fail(http.StatusForbidden, "not_allowed", "You may not change this item", "MID-20261207-17")
	}
	if t.Exists && t.IsDir {
		return nil, fail(http.StatusConflict, "name_taken", "“"+name+"” already exists in this folder", "MID-20261207-20", "name", name)
	}
	except := ""
	if t.Exists {
		except = name
	}
	if err := s.checkNewName(folder, name, except); err != nil {
		return nil, err
	}
	if err := s.checkWritable(ctx, c, t); err != nil {
		return nil, err
	}
	current := ""
	if t.Exists {
		fp, _, ferr := fingerprintFile(t.Disk)
		if ferr != nil {
			return nil, fail(500, "internal", "The file could not be read", "MID-20261207-36")
		}
		current = fp
	}
	if current != base {
		return nil, fail(http.StatusConflict, "conflict", "The server's copy changed since the device last synced it", "MID-20261207-41", "fingerprint", current)
	}
	return t, nil
}

// BeginUpload starts an upload after checking that it could be committed now.
func (s *Service) BeginUpload(ctx context.Context, c Caller, deviceID int64, loc Location, base string, size int64, sum string) (*UploadState, *apiError) {
	if err := s.syncReady(); err != nil {
		return nil, err
	}
	if size < 0 {
		return nil, badRequest("size_invalid", "The size is not valid", "MID-20261207-52")
	}
	if !sha256Pattern.MatchString(sum) {
		return nil, badRequest("sha256_invalid", "The sha256 must be 64 lowercase hex digits", "MID-20261207-55")
	}
	t, err := s.checkPut(ctx, c, loc, base)
	if err != nil {
		return nil, err
	}
	if mkErr := os.MkdirAll(s.uploadsDir(), 0o755); mkErr != nil {
		return nil, fail(500, "internal", "The upload could not be started", "MID-20261207-62")
	}
	m := uploadMeta{ID: randomHex(16), UserID: c.UserID, DeviceID: deviceID, Location: t.Loc, Base: base, Size: size, SHA256: sum, CreatedAt: s.now()}
	data, _ := json.Marshal(m)
	if werr := os.WriteFile(s.uploadPart(m.ID), nil, 0o644); werr != nil {
		return nil, fail(500, "internal", "The upload could not be started", "MID-20261207-67")
	}
	if werr := os.WriteFile(s.uploadMetaPath(m.ID), data, 0o644); werr != nil {
		_ = os.Remove(s.uploadPart(m.ID))
		return nil, fail(500, "internal", "The upload could not be started", "MID-20261207-71")
	}
	return &UploadState{ID: m.ID, Size: size}, nil
}

// upload reads an upload of the caller's device.
func (s *Service) upload(c Caller, deviceID int64, id string) (*uploadMeta, int64, *apiError) {
	if err := s.syncReady(); err != nil {
		return nil, 0, err
	}
	gone := fail(http.StatusNotFound, "upload_not_found", "This upload does not exist or has expired; begin again", "MID-20261207-81")
	if !uploadIDPattern.MatchString(id) {
		return nil, 0, gone
	}
	data, err := os.ReadFile(s.uploadMetaPath(id))
	if err != nil {
		return nil, 0, gone
	}
	var m uploadMeta
	if json.Unmarshal(data, &m) != nil || m.UserID != c.UserID || m.DeviceID != deviceID {
		return nil, 0, gone
	}
	info, err := os.Stat(s.uploadPart(id))
	if err != nil {
		return nil, 0, gone
	}
	return &m, info.Size(), nil
}

// UploadOffset returns how many bytes of an upload the server has.
func (s *Service) UploadOffset(c Caller, deviceID int64, id string) (*UploadState, *apiError) {
	m, have, err := s.upload(c, deviceID, id)
	if err != nil {
		return nil, err
	}
	return &UploadState{ID: id, Offset: have, Size: m.Size}, nil
}

// AppendUpload adds a piece at offset, which must be the number of bytes the server has.
func (s *Service) AppendUpload(c Caller, deviceID int64, id string, offset int64, body io.Reader) (*UploadState, *apiError) {
	part := s.uploadPart(id)
	unlock := s.lock(part)
	defer unlock()
	m, have, err := s.upload(c, deviceID, id)
	if err != nil {
		return nil, err
	}
	if offset != have {
		return nil, fail(http.StatusConflict, "offset_mismatch", "The server has "+strconv.FormatInt(have, 10)+" bytes of this upload", "MID-20261207-19",
			"offset", strconv.FormatInt(have, 10))
	}
	f, ferr := os.OpenFile(part, os.O_WRONLY|os.O_APPEND, 0o644)
	if ferr != nil {
		return nil, fail(500, "internal", "The piece could not be stored", "MID-20261207-24")
	}
	n, cerr := io.Copy(f, io.LimitReader(body, m.Size-have+1))
	closeErr := f.Close()
	if have+n > m.Size {
		_ = os.Truncate(part, have)
		return nil, badRequest("upload_too_long", "The piece goes past the declared size", "MID-20261207-30")
	}
	if cerr != nil || closeErr != nil {
		// The bytes that arrived stay; the device asks the offset and goes on from there.
		info, _ := os.Stat(part)
		got := have
		if info != nil {
			got = info.Size()
		}
		return &UploadState{ID: id, Offset: got, Size: m.Size}, nil
	}
	return &UploadState{ID: id, Offset: have + n, Size: m.Size}, nil
}

func (s *Service) removeUpload(id string) {
	_ = os.Remove(s.uploadPart(id))
	_ = os.Remove(s.uploadMetaPath(id))
}

// CommitUpload checks the bytes and stores the file, kept as a version from the device.
func (s *Service) CommitUpload(ctx context.Context, c Caller, deviceID int64, id string) (*PutResult, *apiError) {
	m, have, err := s.upload(c, deviceID, id)
	if err != nil {
		return nil, err
	}
	if have != m.Size {
		return nil, fail(http.StatusConflict, "upload_incomplete", "The server has "+strconv.FormatInt(have, 10)+" of "+strconv.FormatInt(m.Size, 10)+" bytes", "MID-20261207-56",
			"offset", strconv.FormatInt(have, 10))
	}
	part := s.uploadPart(id)
	f, ferr := os.Open(part)
	if ferr != nil {
		return nil, fail(500, "internal", "The upload could not be read", "MID-20261207-62")
	}
	h := sha256.New()
	_, cerr := io.Copy(h, f)
	_ = f.Close()
	if cerr != nil {
		return nil, fail(500, "internal", "The upload could not be read", "MID-20261207-68")
	}
	if hex.EncodeToString(h.Sum(nil)) != m.SHA256 {
		s.removeUpload(id)
		return nil, badRequest("checksum_mismatch", "The bytes received do not match the sha256; the upload was removed", "MID-20261207-72")
	}
	t0, err := s.resolve(ctx, c, m.Location)
	if err != nil {
		return nil, err
	}
	unlock := s.lock(t0.Disk)
	defer unlock()
	t, err := s.checkPut(ctx, c, m.Location, m.Base)
	if err != nil {
		s.putRefused(ctx, c, deviceID, m.Location, err)
		return nil, err
	}
	if t.Exists {
		if err := s.capture(ctx, t); err != nil {
			return nil, err
		}
	}
	tmp := filepath.Join(filepath.Dir(t.Disk), ".semos-upload-"+randomHex(8))
	if merr := moveAll(part, tmp); merr != nil {
		return nil, fail(500, "internal", "The file could not be stored", "MID-20261207-92")
	}
	if rerr := os.Rename(tmp, t.Disk); rerr != nil {
		_ = os.Remove(tmp)
		return nil, fail(500, "internal", "The file could not be stored", "MID-20261207-96")
	}
	s.removeUpload(id)
	v, verr := s.recordDeviceVersion(withDevice(ctx, deviceID), t, c.UserID, deviceID)
	if verr != nil {
		return nil, verr
	}
	return &PutResult{Location: t.Loc, Fingerprint: v.Fingerprint, Size: v.Size, VersionID: v.ID}, nil
}

// recordDeviceVersion keeps the file now on disk as a version from the device. It replaces the
// newest version instead when that one came from the same device and began less than
// version_window_minutes ago.
func (s *Service) recordDeviceVersion(ctx context.Context, t *target, userID string, deviceID int64) (Version, *apiError) {
	fp, size, err := s.putBlobFile(t.Root.ID, t.Disk)
	if err != nil {
		return Version{}, fail(500, "internal", "The new version could not be kept", "MID-20261207-12")
	}
	newest, found, err := s.Store.NewestVersion(ctx, t.Root.ID, t.RootPath)
	if err != nil {
		return Version{}, fail(500, "internal", "The file's versions could not be read", "MID-20261207-16")
	}
	window := time.Duration(s.Settings().Files.VersionWindowMinutes) * time.Minute
	var v Version
	if found && newest.Source == "device" && newest.DeviceID == deviceID && s.now().Sub(newest.CreatedAt) < window {
		err = s.Store.ReplaceVersion(ctx, newest.ID, fp, size)
		v = newest
		v.Fingerprint, v.Size = fp, size
	} else {
		v, err = s.Store.InsertVersion(ctx, Version{RootID: t.Root.ID, Path: t.RootPath, Fingerprint: fp, Size: size, Source: "device", UserID: userID, DeviceID: deviceID})
	}
	if err != nil {
		return Version{}, fail(500, "internal", "The new version could not be kept", "MID-20261207-28")
	}
	s.recordPut(ctx, t.Root, t.RootPath, false, t.Disk, userID, SourceDevice)
	return v, nil
}

// cleanUploads removes uploads begun more than uploadMaxAge ago.
func (s *Service) cleanUploads(now time.Time) int {
	entries, err := os.ReadDir(s.uploadsDir())
	if err != nil {
		return 0
	}
	removed := 0
	for _, e := range entries {
		info, ierr := e.Info()
		if ierr != nil || e.IsDir() || now.Sub(info.ModTime()) < uploadMaxAge {
			continue
		}
		if os.Remove(filepath.Join(s.uploadsDir(), e.Name())) == nil {
			removed++
		}
	}
	return removed
}

// putRefused records a refused device write in the history: a conflict as such, anything else as
// refused, with the reason.
func (s *Service) putRefused(ctx context.Context, c Caller, deviceID int64, loc Location, e *apiError) {
	kind := EventRefused
	if e.Code == "conflict" || e.Code == "changed_meanwhile" {
		kind = EventConflict
	}
	if s.Logger != nil {
		s.Logger.Info("sync write refused", "user", c.UserID, "device", deviceID, "space", loc.Space, "root", loc.RootID,
			"path", loc.Path, "code", e.Code, "loc", e.Loc)
	}
	ev := SyncEvent{UserID: c.UserID, DeviceID: deviceID, Kind: kind, Source: SourceDevice, Reason: plainReason(e.Msg)}
	if t, err := s.resolve(ctx, c, loc); err == nil {
		ev.RootID, ev.Path = t.Root.ID, t.RootPath
	}
	if _, err := s.SyncData.InsertEvent(ctx, ev); err != nil {
		s.syncLogError("sync history event not recorded", "MID-20261207-69", "user", c.UserID, "device", deviceID, "kind", kind, "error", err)
	}
}
