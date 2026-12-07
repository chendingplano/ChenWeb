package engine

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/chendingplano/deepdoc/server/syncdriver/client"
	"github.com/chendingplano/deepdoc/server/syncdriver/localfs"
	"github.com/chendingplano/deepdoc/server/syncdriver/state"
)

// pieceSize is how much of a file one upload request carries.
const pieceSize = 8 << 20

// partName is the hidden file a download is written to before it is moved into place.
func partName(p string) string {
	dir, name := filepath.Split(p)
	return filepath.Join(dir, "."+name+".semos-part")
}

// progressWriter reports a transfer's progress to the status.
type progressWriter struct {
	e     *Engine
	rel   string
	done  int64
	total int64
}

func (w *progressWriter) Write(b []byte) (int, error) {
	w.done += int64(len(b))
	w.e.setTransfer(w.rel, "fetch", w.done, w.total)
	return len(b), nil
}

// download fetches a server file into place. expect is the local fingerprint the decision was made
// on ("" = no local file); if the local file changed meanwhile, the path is looked at again
// instead of being overwritten.
func (e *Engine) download(ctx context.Context, k state.Key, r *Root, rel string, remote *client.TreeEntry, expect string) error {
	p := e.abs(rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	part := partName(p)
	var offset int64
	if fi, err := os.Stat(part); err == nil {
		offset = fi.Size()
	}
	body, want, start, err := e.o.API.Download(ctx, r.loc(k.Path), offset)
	if client.StatusOf(err) == 404 {
		return nil // gone meanwhile; the change feed says so next
	}
	if client.StatusOf(err) == 416 {
		_ = os.Remove(part)
		return e.again(ctx, k, e.now())
	}
	if err != nil {
		return err
	}
	defer body.Close()
	defer e.setTransfer(rel, "", -1, 0)
	flags := os.O_CREATE | os.O_WRONLY | os.O_APPEND
	if start == 0 {
		flags = os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	}
	f, err := os.OpenFile(part, flags, 0o644)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, io.TeeReader(body, &progressWriter{e: e, rel: rel, done: start, total: remote.Size}))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err // the partial file stays, to continue from
	}
	sum, size, _, err := localfs.Fingerprint(part)
	if err != nil {
		return err
	}
	if want != "" && sum != want {
		_ = os.Remove(part)
		return fmt.Errorf("the download of %s did not match the server's fingerprint; it was discarded (MID-20261207-91)", rel)
	}
	// The local file must still be what the decision was made on.
	cur, err := lstat(p)
	if err != nil {
		return err
	}
	changed := cur.exists != (expect != "")
	if !changed && cur.exists {
		fp, _, _, ferr := localfs.Fingerprint(p)
		changed = ferr != nil || fp != expect
	}
	if changed {
		_ = os.Remove(part)
		e.o.Log.Info("local file changed during the download; looking again", "path", rel, "loc", "MID-20261207-05")
		return e.again(ctx, k, e.now())
	}
	if cur.exists && cur.readOnly {
		localfs.MakeWritable(p)
	}
	if err := os.Rename(part, p); err != nil {
		return err
	}
	if r.ReadOnly || e.lockedByOther(k) {
		if err := localfs.SetReadOnly(p, true); err != nil {
			e.o.Log.Warn("file not made read-only", "path", rel, "error", err, "loc", "MID-20261207-16")
		}
	}
	fi, err := os.Lstat(p)
	if err != nil {
		return err
	}
	if err := e.o.DB.PutEntry(ctx, state.Entry{Key: k, Fingerprint: sum, Size: size, MtimeNS: fi.ModTime().UnixNano(), SyncedAt: e.now()}); err != nil {
		return err
	}
	delete(e.refused, k)
	e.activity(ctx, "fetched", rel, "")
	e.o.Log.Info("file fetched", "path", rel, "size", size, "loc", "MID-20261207-28")
	return nil
}

// upload sends a file in pieces, continuing an earlier upload of the same content.
func (e *Engine) upload(ctx context.Context, k state.Key, r *Root, rel, base, lfp string, loc localInfo) error {
	if err := e.makeParents(ctx, k, r); err != nil {
		return err
	}
	var id string
	var offset int64
	if u, ok, err := e.o.DB.Upload(ctx, k); err != nil {
		return err
	} else if ok && u.SHA256 == lfp && u.Size == loc.size {
		off, err := e.o.API.UploadOffset(ctx, u.ID)
		switch {
		case err == nil:
			id, offset = u.ID, off
		case isNetwork(err) || client.StatusOf(err) == 401:
			return err
		}
	}
	if id == "" {
		up, err := e.o.API.BeginUpload(ctx, r.loc(k.Path), base, loc.size, lfp)
		if err != nil {
			return err
		}
		id, offset = up.ID, up.Offset
		if err := e.o.DB.PutUpload(ctx, state.Upload{Key: k, ID: id, SHA256: lfp, Size: loc.size}); err != nil {
			return err
		}
	}
	f, err := os.Open(e.abs(rel))
	if err != nil {
		return err
	}
	defer f.Close()
	defer e.setTransfer(rel, "", -1, 0)
	for offset < loc.size {
		n := min(int64(pieceSize), loc.size-offset)
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			return err
		}
		up, err := e.o.API.AppendUpload(ctx, id, offset, io.LimitReader(f, n), n)
		if err != nil {
			if st := client.StatusOf(err); st == 404 || st == 410 {
				_ = e.o.DB.DeleteUpload(ctx, k)
			}
			return err
		}
		if up.Offset <= offset {
			return fmt.Errorf("the server did not take the piece of %s at %d (MID-20261207-79)", rel, offset)
		}
		offset = up.Offset
		e.setTransfer(rel, "send", offset, loc.size)
	}
	// A file that changed while it was sent is not committed; it is sent again once stable.
	if cur, err := lstat(e.abs(rel)); err != nil || !cur.exists || cur.size != loc.size || cur.mtime != loc.mtime {
		_ = e.o.DB.DeleteUpload(ctx, k)
		return e.again(ctx, k, e.now().Add(e.stable()))
	}
	res, err := e.o.API.CommitUpload(ctx, id)
	if err != nil {
		if st := client.StatusOf(err); st != 0 {
			_ = e.o.DB.DeleteUpload(ctx, k)
		}
		return err
	}
	_ = e.o.DB.DeleteUpload(ctx, k)
	fp := res.Fingerprint
	if fp == "" {
		fp = lfp
	}
	if err := e.o.DB.PutEntry(ctx, state.Entry{Key: k, Fingerprint: fp, Size: loc.size, MtimeNS: loc.mtime, SyncedAt: e.now()}); err != nil {
		return err
	}
	e.activity(ctx, "sent", rel, "")
	e.o.Log.Info("file sent", "path", rel, "size", loc.size, "loc", "MID-20261207-05")
	return nil
}

// makeParents makes sure the folders above a path exist on the server.
func (e *Engine) makeParents(ctx context.Context, k state.Key, r *Root) error {
	sub := r.sub(k)
	parts := strings.Split(sub, "/")
	for i := 1; i < len(parts); i++ {
		pk := r.key(strings.Join(parts[:i], "/"))
		if e.made[pk] {
			continue
		}
		if rec, ok, err := e.o.DB.Entry(ctx, pk); err != nil {
			return err
		} else if ok && rec.IsDir {
			e.made[pk] = true
			continue
		}
		if err := e.makeFolder(ctx, pk, r); err != nil {
			return err
		}
	}
	return nil
}

// makeFolder makes one folder on the server (one that is there already is fine) and records it.
func (e *Engine) makeFolder(ctx context.Context, k state.Key, r *Root) error {
	if err := e.o.API.Folder(ctx, r.loc(k.Path)); err != nil {
		return err
	}
	e.made[k] = true
	return e.o.DB.PutEntry(ctx, state.Entry{Key: k, IsDir: true, SyncedAt: e.now()})
}

// conflict keeps the local version as a conflict copy, brings the server's version under the
// original name and sends the copy as a new file.
func (e *Engine) conflict(ctx context.Context, k state.Key, r *Root, rel, reason string) error {
	remote, err := e.o.API.Stat(ctx, r.loc(k.Path))
	if err != nil {
		return err
	}
	p := e.abs(rel)
	dst := uniquePath(filepath.Join(filepath.Dir(p), conflictName(filepath.Base(p), e.o.DeviceName, e.now(), e.settings.NameMaxChars)))
	if err := os.Rename(p, dst); err != nil {
		return err
	}
	localfs.MakeWritable(dst)
	copyRel := path.Join(path.Dir(rel), filepath.Base(dst))
	e.notice(ctx, "warn", NoticeConflict, rel, map[string]string{"copy": copyRel, "reason": reason})
	e.activity(ctx, "conflict", rel, copyRel)
	e.o.Log.Info("conflict: local version kept as a copy", "path", rel, "copy", copyRel, "reason", reason, "loc", "MID-20261207-56")
	if remote != nil && !remote.IsFolder {
		if err := e.download(ctx, k, r, rel, remote, ""); err != nil {
			return err
		}
	} else if err := e.o.DB.DeleteEntry(ctx, k); err != nil {
		return err
	}
	e.NoteLocal(ctx, copyRel)
	return nil
}

// conflictName is <stem>-conflict-<device>-<yyyymmdd>-<hhmm><ext>, shortened to fit maxChars.
func conflictName(name, device string, at time.Time, maxChars int) string {
	ext := path.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	if stem == "" {
		stem, ext = name, ""
	}
	tail := "-conflict-" + safeDevice(device) + "-" + at.Format("20060102-1504") + ext
	if maxChars > 0 {
		room := maxChars - utf8.RuneCountInString(tail)
		if r := []rune(stem); room > 0 && len(r) > room {
			stem = string(r[:room])
		}
	}
	return stem + tail
}

// safeDevice turns a device name into lower-case letters, digits and hyphens.
func safeDevice(device string) string {
	var b strings.Builder
	dash := false
	for _, c := range strings.ToLower(device) {
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' {
			b.WriteRune(c)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	s := strings.TrimSuffix(b.String(), "-")
	if len(s) > 24 {
		s = strings.TrimSuffix(s[:24], "-")
	}
	if s == "" {
		return "device"
	}
	return s
}

// uniquePath adds " (2)", " (3)" … before the extension until the path is free.
func uniquePath(p string) string {
	if _, err := os.Lstat(p); os.IsNotExist(err) {
		return p
	}
	ext := filepath.Ext(p)
	stem := strings.TrimSuffix(p, ext)
	for i := 2; ; i++ {
		c := stem + " (" + strconv.Itoa(i) + ")" + ext
		if _, err := os.Lstat(c); os.IsNotExist(err) {
			return c
		}
	}
}

// makeTreeWritable gives write permission back to every file below p before it leaves the
// SemOS folder, so the user can use it from the trash.
func makeTreeWritable(p string) {
	_ = filepath.WalkDir(p, func(q string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			localfs.MakeWritable(q)
		}
		return nil
	})
}
