package watch

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/fsnotify/fsnotify"
)

// change is one path that changed under a project folder.
type change struct {
	// rel is the path relative to the project folder, with forward
	// slashes ("" for the folder itself).
	rel string
	// created: the path appeared (created, or renamed to); removed: it
	// went away (deleted, or renamed from). Neither: written.
	created, removed bool
}

// sink takes a tree's news. Its methods may be called from any goroutine,
// one at a time per tree.
type sink interface {
	changed(c change)
	// overflow: events were lost; everything may have changed.
	overflow()
	// failed: the tree stopped watching.
	failed(err error)
}

// tree watches a project folder and everything below it that keep allows.
type tree interface {
	Close() error
}

// newTreeFunc opens a tree on root. keep says whether a folder (relative,
// forward slashes, "" for root) has to be watched; a tree that watches
// everything recursively may ignore it.
type newTreeFunc func(root string, keep func(rel string) bool, s sink) (tree, error)

// isDir says whether path is a folder now.
func isDir(path string) bool {
	st, err := os.Lstat(path)
	return err == nil && st.IsDir()
}

// ---- fsnotify: one watch per folder, added as folders appear ------------------

// fsTree watches with fsnotify: every kept folder is walked and added, a
// folder that appears is added with what it holds, and a folder that goes
// away (removed, or renamed from) is dropped with what was below it. An
// overflow re-walks the tree to add what was missed.
//
// fsnotify's reader is drained into a queue that another goroutine works
// through, so adding a folder (which needs fsnotify's own goroutine on
// Windows) never waits on an event nobody reads.
type fsTree struct {
	root string
	keep func(string) bool
	s    sink
	fw   *fsnotify.Watcher

	mu      sync.Mutex
	queue   []fsItem
	wake    chan struct{}
	done    chan struct{}
	stopped chan struct{}
	watched map[string]bool // absolute folder paths
}

type fsItem struct {
	ev  fsnotify.Event
	err error
}

func newFSTree(root string, keep func(string) bool, s sink) (tree, error) {
	fw, err := fsnotify.NewBufferedWatcher(1024)
	if err != nil {
		return nil, err
	}
	t := &fsTree{root: root, keep: keep, s: s, fw: fw, wake: make(chan struct{}, 1), done: make(chan struct{}),
		stopped: make(chan struct{}), watched: map[string]bool{}}
	if err := t.walk(root); err != nil {
		fw.Close()
		return nil, err
	}
	go t.read()
	go t.work()
	return t, nil
}

func (t *fsTree) Close() error {
	select {
	case <-t.done:
		return nil
	default:
	}
	close(t.done)
	err := t.fw.Close()
	<-t.stopped
	return err
}

func (t *fsTree) rel(abs string) (string, bool) {
	r, err := filepath.Rel(t.root, abs)
	if err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return "", false
	}
	if r == "." {
		return "", true
	}
	return filepath.ToSlash(r), true
}

// walk adds dir and every kept folder below it.
func (t *fsTree) walk(dir string) error {
	return filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == dir {
				return err
			}
			return nil // a folder that went away or cannot be read
		}
		if !d.IsDir() {
			return nil
		}
		rel, ok := t.rel(path)
		if !ok || !t.keep(rel) {
			return filepath.SkipDir
		}
		t.mu.Lock()
		seen := t.watched[path]
		t.mu.Unlock()
		if seen {
			return nil
		}
		if err := t.fw.Add(path); err != nil {
			if path == dir && dir == t.root {
				return err
			}
			return nil
		}
		t.mu.Lock()
		t.watched[path] = true
		t.mu.Unlock()
		return nil
	})
}

// forget drops the watches of a folder that went away and of everything
// below it.
func (t *fsTree) forget(abs string) {
	t.mu.Lock()
	var gone []string
	for p := range t.watched {
		if p == abs || strings.HasPrefix(p, abs+string(filepath.Separator)) {
			gone = append(gone, p)
			delete(t.watched, p)
		}
	}
	t.mu.Unlock()
	for _, p := range gone {
		t.fw.Remove(p) // gone already, mostly
	}
}

// read drains fsnotify into the queue.
func (t *fsTree) read() {
	for {
		var it fsItem
		select {
		case ev, ok := <-t.fw.Events:
			if !ok {
				t.signal()
				return
			}
			it.ev = ev
		case err, ok := <-t.fw.Errors:
			if !ok {
				t.signal()
				return
			}
			it.err = err
		case <-t.done:
			return
		}
		t.mu.Lock()
		t.queue = append(t.queue, it)
		t.mu.Unlock()
		t.signal()
	}
}

func (t *fsTree) signal() {
	select {
	case t.wake <- struct{}{}:
	default:
	}
}

// work handles the queued events.
func (t *fsTree) work() {
	defer close(t.stopped)
	for {
		select {
		case <-t.wake:
		case <-t.done:
			return
		}
		for {
			t.mu.Lock()
			if len(t.queue) == 0 {
				t.mu.Unlock()
				break
			}
			it := t.queue[0]
			t.queue = t.queue[1:]
			t.mu.Unlock()
			select {
			case <-t.done:
				return
			default:
			}
			t.handle(it)
		}
	}
}

func (t *fsTree) handle(it fsItem) {
	if it.err != nil {
		if errors.Is(it.err, fsnotify.ErrEventOverflow) {
			t.walk(t.root)
			t.s.overflow()
			return
		}
		t.s.failed(it.err)
		return
	}
	ev := it.ev
	if ev.Op == fsnotify.Chmod {
		return
	}
	rel, ok := t.rel(ev.Name)
	if !ok {
		return
	}
	c := change{rel: rel}
	switch {
	case ev.Op == fsnotify.Write && isDir(ev.Name):
		// A folder's own time changed because something in it did; that
		// something is reported by itself.
		return
	case ev.Has(fsnotify.Create):
		c.created = true
		if st, err := os.Lstat(ev.Name); err == nil && st.IsDir() && t.keep(rel) {
			t.walk(ev.Name)
		}
	case ev.Has(fsnotify.Remove), ev.Has(fsnotify.Rename):
		c.removed = true
		t.forget(ev.Name)
	}
	t.s.changed(c)
}
