package cloudfiles

import "sync"

// Notice tells the sync event streams that something happened (openspec cloud-file-sync-service).
// It carries no file content. Kind is "change", "lock", "settings", "resync" or
// "device_removed"; Cursor is the newest change ID for a "change"; UserID, when set, limits a
// "lock" or "resync" to one user; DeviceID names the device whose stream must close for
// "device_removed".
type Notice struct {
	Kind     string
	Cursor   int64
	RootID   int64
	UserID   string
	Path     string
	DeviceID int64
	// Detail says what happened to a lock: locked, extended, unlocked, expired, ending (to the
	// holder only), released (by an administrator) or deleted.
	Detail string
}

// Kinds of Notice.
const (
	NoticeChange   = "change"
	NoticeLock     = "lock"
	NoticeSettings = "settings"
	// NoticeResync tells devices to compare again: access or a folder choice changed. UserID
	// limits it to one user; RootID names the root whose access changed.
	NoticeResync = "resync"
	// NoticeDeviceRemoved tells the removed device's open event stream to close.
	NoticeDeviceRemoved = "device_removed"
)

// SyncHub fans notices out to the open event streams. A stream that cannot keep up misses
// notices, which is safe: every notice names only the newest state, and a device reads
// /changes from its own cursor.
type SyncHub struct {
	mu   sync.Mutex
	subs map[chan Notice]struct{}
}

// Subscribe returns a channel of notices and a function that ends the subscription.
func (h *SyncHub) Subscribe() (<-chan Notice, func()) {
	ch := make(chan Notice, 32)
	h.mu.Lock()
	if h.subs == nil {
		h.subs = map[chan Notice]struct{}{}
	}
	h.subs[ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		delete(h.subs, ch)
		h.mu.Unlock()
	}
}

// Publish sends a notice to every subscriber without blocking.
func (h *SyncHub) Publish(n Notice) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs {
		select {
		case ch <- n:
		default:
		}
	}
}
