//go:build !windows

package watch

// newTree elsewhere watches each folder with fsnotify (inotify, kqueue,
// FEN), adding folders as they appear.
var newTree newTreeFunc = newFSTree
