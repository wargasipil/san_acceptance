//go:build windows

package watch

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"sync"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// newTree on Windows watches the project folder with one recursive
// ReadDirectoryChangesW. Watching every folder on its own (fsnotify's way)
// keeps a handle open on each, and Windows then refuses to rename any
// folder that holds a watched one ("Access is denied"): with Watch on, an
// editor could not rename a package folder. One handle on the project
// folder only blocks renaming the project folder's parents.
var newTree newTreeFunc = newWinTree

// winBufSize is the change buffer: 64 KiB is the most that works on every
// file system (network shares included).
const winBufSize = 64 << 10

const winMask = windows.FILE_NOTIFY_CHANGE_FILE_NAME | windows.FILE_NOTIFY_CHANGE_DIR_NAME |
	windows.FILE_NOTIFY_CHANGE_LAST_WRITE | windows.FILE_NOTIFY_CHANGE_SIZE | windows.FILE_NOTIFY_CHANGE_CREATION

type winTree struct {
	root    string
	h       windows.Handle
	ioEvent windows.Handle
	stop    windows.Handle
	s       sink
	// buf holds FILE_NOTIFY_INFORMATION records; uint64s keep it aligned
	// for Windows (DWORD alignment is required).
	buf  []uint64
	ov   windows.Overlapped
	once sync.Once
	done chan struct{}
}

func newWinTree(root string, _ func(string) bool, s sink) (tree, error) {
	p, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.FILE_LIST_DIRECTORY,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OVERLAPPED, 0)
	if err != nil {
		return nil, fmt.Errorf("watch %s: %w", root, err)
	}
	ioEvent, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		windows.CloseHandle(h)
		return nil, err
	}
	stop, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		windows.CloseHandle(ioEvent)
		windows.CloseHandle(h)
		return nil, err
	}
	t := &winTree{root: root, h: h, ioEvent: ioEvent, stop: stop, s: s, buf: make([]uint64, winBufSize/8), done: make(chan struct{})}
	// The first read is issued here, so changes right after New are seen.
	if err := t.read(); err != nil {
		t.closeHandles()
		return nil, fmt.Errorf("watch %s: %w", root, err)
	}
	go t.loop()
	return t, nil
}

// bytes is buf as bytes.
func (t *winTree) bytes() []byte {
	return unsafe.Slice((*byte)(unsafe.Pointer(&t.buf[0])), winBufSize)
}

// read issues one asynchronous ReadDirectoryChangesW.
func (t *winTree) read() error {
	windows.ResetEvent(t.ioEvent)
	t.ov = windows.Overlapped{HEvent: t.ioEvent}
	return windows.ReadDirectoryChanges(t.h, &t.bytes()[0], winBufSize, true, winMask, nil, &t.ov, 0)
}

func (t *winTree) loop() {
	defer close(t.done)
	defer t.closeHandles()
	for {
		r, err := windows.WaitForMultipleObjects([]windows.Handle{t.ioEvent, t.stop}, false, windows.INFINITE)
		if err != nil {
			t.s.failed(err)
			return
		}
		if r == windows.WAIT_OBJECT_0+1 {
			windows.CancelIoEx(t.h, &t.ov)
			var n uint32
			windows.GetOverlappedResult(t.h, &t.ov, &n, true)
			return
		}
		var n uint32
		err = windows.GetOverlappedResult(t.h, &t.ov, &n, false)
		switch {
		case errors.Is(err, windows.ERROR_NOTIFY_ENUM_DIR):
			t.s.overflow()
		case err != nil:
			// The project folder went away, or the handle broke.
			t.s.failed(err)
			return
		case n == 0:
			t.s.overflow() // the buffer overflowed
		default:
			t.parse(n)
		}
		if err := t.read(); err != nil {
			t.s.failed(err)
			return
		}
	}
}

// parse reads the FILE_NOTIFY_INFORMATION records in the first n bytes.
func (t *winTree) parse(n uint32) {
	b := t.bytes()[:n]
	for off := uint32(0); off+12 <= n; {
		next := binary.LittleEndian.Uint32(b[off:])
		action := binary.LittleEndian.Uint32(b[off+4:])
		nameLen := binary.LittleEndian.Uint32(b[off+8:])
		start := off + 12
		if start+nameLen > n {
			break
		}
		u := make([]uint16, nameLen/2)
		for i := range u {
			u[i] = binary.LittleEndian.Uint16(b[start+uint32(2*i):])
		}
		name := string(utf16.Decode(u))
		c := change{rel: strings.ReplaceAll(name, `\`, "/")}
		switch action {
		case windows.FILE_ACTION_ADDED, windows.FILE_ACTION_RENAMED_NEW_NAME:
			c.created = true
		case windows.FILE_ACTION_REMOVED, windows.FILE_ACTION_RENAMED_OLD_NAME:
			c.removed = true
		}
		// A folder's own time changed because something in it did; that
		// something is reported by itself.
		if c.created || c.removed || !isDir(t.root+`\`+name) {
			t.s.changed(c)
		}
		if next == 0 {
			break
		}
		off += next
	}
}

func (t *winTree) Close() error {
	t.once.Do(func() { windows.SetEvent(t.stop) })
	<-t.done
	return nil
}

func (t *winTree) closeHandles() {
	windows.CloseHandle(t.h)
	windows.CloseHandle(t.ioEvent)
	windows.CloseHandle(t.stop)
}
