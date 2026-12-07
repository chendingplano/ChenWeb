// Package client speaks the SemOS sync API (/api/v1/sync) for the Cloud File driver (openspec
// cloud-file-driver). It holds no sync logic; the engine depends on the API interface, so tests
// can replace the server.
package client

import "time"

// Spaces of a location.
const (
	SpaceCloud  = "cloud"
	SpaceShared = "shared"
)

// Loc names a file or folder: the space, the root (0 in Cloud Files) and the path in it.
type Loc struct {
	Space string `json:"space"`
	Root  int64  `json:"root"`
	Path  string `json:"path"`
}

// Change is one entry of the change log.
type Change struct {
	ID          int64     `json:"id"`
	Space       string    `json:"space"`
	Root        int64     `json:"root"`
	Path        string    `json:"path"`
	OldPath     string    `json:"old_path,omitempty"`
	Kind        string    `json:"kind"` // put, delete or move
	IsFolder    bool      `json:"is_folder"`
	Fingerprint string    `json:"fingerprint,omitempty"`
	Size        int64     `json:"size"`
	DeviceID    int64     `json:"device_id,omitempty"`
	At          time.Time `json:"at"`
}

// Changes is a page of the change log.
type Changes struct {
	Cursor  int64    `json:"cursor"`
	More    bool     `json:"more"`
	Changes []Change `json:"changes"`
}

// TreeEntry is one file or folder in a tree listing.
type TreeEntry struct {
	Path        string    `json:"path"`
	IsFolder    bool      `json:"is_folder"`
	Fingerprint string    `json:"fingerprint,omitempty"`
	Size        int64     `json:"size"`
	ModifiedAt  time.Time `json:"modified_at"`
}

// Tree is a page of a tree listing. Cursor is the newest change when the listing began.
type Tree struct {
	Cursor  int64       `json:"cursor"`
	Space   string      `json:"space"`
	Root    int64       `json:"root"`
	Entries []TreeEntry `json:"entries"`
	Next    string      `json:"next,omitempty"`
}

// SharedFolder is a Shared Files top entry and whether the user syncs it.
type SharedFolder struct {
	RootID   int64  `json:"root_id"`
	RootName string `json:"root_name"`
	Path     string `json:"path"`
	Name     string `json:"name"`
	Level    string `json:"level"`
	Sync     bool   `json:"sync"`
	ReadOnly bool   `json:"read_only"`
}

// Settings are the server's settings that every device follows.
type Settings struct {
	StableSeconds      int      `json:"stable_seconds"`
	FullScanMinutes    int      `json:"full_scan_minutes"`
	LockDefaultMinutes int      `json:"lock_default_minutes"`
	LockMaxHours       int      `json:"lock_max_hours"`
	LockWarningMinutes int      `json:"lock_warning_minutes"`
	NameMaxChars       int      `json:"name_max_chars"`
	PathMaxChars       int      `json:"path_max_chars"`
	SharedSyncDefault  string   `json:"shared_sync_default"`
	Ignore             []string `json:"ignore"`
}

// Lock is an active lock on a file.
type Lock struct {
	ID         int64     `json:"id"`
	Space      string    `json:"space"`
	Root       int64     `json:"root"`
	Path       string    `json:"path"`
	Holder     string    `json:"holder"`
	HolderName string    `json:"holder_name"`
	Mine       bool      `json:"mine"`
	ExpiresAt  time.Time `json:"expires_at"`
	CreatedAt  time.Time `json:"created_at"`
}

// Upload is the state of a resumable upload.
type Upload struct {
	ID     string `json:"upload_id"`
	Offset int64  `json:"offset"`
	Size   int64  `json:"size"`
}

// PutResult is what a commit, move or folder answers.
type PutResult struct {
	Location    Loc    `json:"location"`
	Fingerprint string `json:"fingerprint,omitempty"`
	Size        int64  `json:"size"`
	VersionID   int64  `json:"version_id,omitempty"`
}

// Device is a signed-in computer.
type Device struct {
	ID         int64     `json:"id"`
	Name       string    `json:"name"`
	OS         string    `json:"os"`
	CreatedAt  time.Time `json:"created_at"`
	LastSeenAt time.Time `json:"last_seen_at"`
}

// NewDevice is a sign-in's answer: the key, shown this once, and the device.
type NewDevice struct {
	Key    string `json:"key"`
	Device Device `json:"device"`
}

// HistoryEvent is one entry of the activity log.
type HistoryEvent struct {
	ID          int64     `json:"id"`
	Kind        string    `json:"kind"`
	Source      string    `json:"source"`
	Reason      string    `json:"reason,omitempty"`
	Space       string    `json:"space,omitempty"`
	Root        int64     `json:"root,omitempty"`
	RootName    string    `json:"root_name,omitempty"`
	Path        string    `json:"path,omitempty"`
	OldPath     string    `json:"old_path,omitempty"`
	UserName    string    `json:"user_name,omitempty"`
	Mine        bool      `json:"mine"`
	DeviceName  string    `json:"device_name,omitempty"`
	Assistant   string    `json:"assistant,omitempty"`
	Attribution string    `json:"attribution,omitempty"`
	At          time.Time `json:"at"`
}

// HistoryPage is a page of the activity log, newest first.
type HistoryPage struct {
	Events     []HistoryEvent `json:"events"`
	NextBefore int64          `json:"next_before,omitempty"`
}

// ReleaseFile is one download of the driver.
type ReleaseFile struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	OS      string `json:"os"`
	Arch    string `json:"arch"`
	Size    int64  `json:"size"`
	SHA256  string `json:"sha256"`
	URL     string `json:"url"`
}

// Releases is the server's list of driver downloads with the signed SHA256SUMS.
type Releases struct {
	Published bool          `json:"published"`
	Files     []ReleaseFile `json:"files"`
	Sums      string        `json:"sums,omitempty"`
	Signature string        `json:"signature,omitempty"`
}

// Event is one message of the event stream.
type Event struct {
	Kind string // settings, change, lock, resync, heartbeat, revoked
	Data []byte // the JSON payload
}

// LockEvent is the payload of a "lock" event.
type LockEvent struct {
	Space  string `json:"space"`
	Root   int64  `json:"root"`
	Path   string `json:"path"`
	Detail string `json:"detail"` // locked, extended, unlocked, expired, released, deleted, ending
}
