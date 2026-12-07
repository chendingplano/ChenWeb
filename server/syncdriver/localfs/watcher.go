package localfs

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/fsnotify/fsnotify"
)

// Watcher reports changes anywhere below a folder as slash-separated paths relative to it.
// fsnotify is not recursive, so the watcher adds every folder as it appears and reports what a
// new folder already holds. Systems drop events now and then; Rescan tells the driver to compare
// the whole folder.
type Watcher struct {
	root    string
	w       *fsnotify.Watcher
	Paths   chan string   // a path that may have changed
	Rescan  chan struct{} // events were lost; compare everything
	Errors  chan error    // a folder could not be watched
	mu      sync.Mutex
	watched map[string]bool
	done    chan struct{}
}

// Watch starts watching root and every folder below it.
func Watch(root string) (*Watcher, error) {
	fw, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	w := &Watcher{root: root, w: fw, Paths: make(chan string, 4096), Rescan: make(chan struct{}, 1),
		Errors: make(chan error, 16), watched: map[string]bool{}, done: make(chan struct{})}
	if err := w.addTree(root, false); err != nil {
		fw.Close()
		return nil, err
	}
	go w.loop()
	return w, nil
}

// Close stops watching.
func (w *Watcher) Close() error {
	select {
	case <-w.done:
	default:
		close(w.done)
	}
	return w.w.Close()
}

func (w *Watcher) rel(abs string) (string, bool) {
	r, err := filepath.Rel(w.root, abs)
	if err != nil || r == "." || strings.HasPrefix(r, "..") {
		return "", false
	}
	return filepath.ToSlash(r), true
}

func (w *Watcher) emit(abs string) {
	r, ok := w.rel(abs)
	if !ok {
		return
	}
	select {
	case w.Paths <- r:
	default:
		w.rescan()
	}
}

func (w *Watcher) rescan() {
	select {
	case w.Rescan <- struct{}{}:
	default:
	}
}

func (w *Watcher) fail(err error) {
	select {
	case w.Errors <- err:
	default:
	}
}

// addTree watches dir and every folder below it. report emits the paths found, for a folder that
// appeared after watching began.
func (w *Watcher) addTree(dir string, report bool) error {
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == dir {
				return err
			}
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			w.mu.Lock()
			seen := w.watched[p]
			w.watched[p] = true
			w.mu.Unlock()
			if !seen {
				if err := w.w.Add(p); err != nil {
					w.fail(err)
				}
			}
		}
		if report && p != dir {
			w.emit(p)
		}
		return nil
	})
}

func (w *Watcher) forget(abs string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for p := range w.watched {
		if p == abs || strings.HasPrefix(p, abs+string(filepath.Separator)) {
			delete(w.watched, p)
		}
	}
}

func (w *Watcher) loop() {
	for {
		select {
		case <-w.done:
			return
		case ev, ok := <-w.w.Events:
			if !ok {
				return
			}
			w.emit(ev.Name)
			if ev.Has(fsnotify.Create) {
				if info, err := os.Lstat(ev.Name); err == nil && info.IsDir() {
					_ = w.addTree(ev.Name, true)
				}
			}
			if ev.Has(fsnotify.Remove) || ev.Has(fsnotify.Rename) {
				w.forget(ev.Name)
			}
		case err, ok := <-w.w.Errors:
			if !ok {
				return
			}
			if errors.Is(err, fsnotify.ErrEventOverflow) {
				w.rescan()
				continue
			}
			w.fail(err)
		}
	}
}
