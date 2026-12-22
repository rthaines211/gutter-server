package server

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"

	"github.com/rthaines211/gutter-server/store"
)

// An unmounted share can leave its mount point behind as an empty, readable
// folder, which looks like a library somebody emptied. What gives it away is
// the device: the leftover folder is on the startup disk.

var errRootMoved = errors.New("folder is on another device than before, its drive looks disconnected")

// deviceOf returns the device id of the volume path is on; a var so a test
// can move a folder to another device.
var deviceOf = func(path string) (uint64, bool) {
	fi, err := os.Stat(path)
	if err != nil {
		return 0, false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return uint64(st.Dev), true // int32 on macOS, uint64 on Linux
}

var (
	rootDevicesMu sync.Mutex
	rootDevices   = map[string]uint64{} // library root -> device it was last seen on
)

// RecordRootDevices remembers which device each library root is on, at start.
// Folders declared offline are not touched.
func RecordRootDevices(roots []string) {
	for _, root := range roots {
		if store.RootOffline(root) {
			continue
		}
		if dev, ok := deviceOf(root); ok {
			setRootDevice(root, dev)
		}
	}
}

func setRootDevice(root string, dev uint64) {
	rootDevicesMu.Lock()
	rootDevices[filepath.Clean(root)] = dev
	rootDevicesMu.Unlock()
}

// checkRootDevice returns the device root is on now, and false when root
// can't be trusted to be the library. A changed or unknown device is accepted when the
// library is there: a drive that was unplugged and plugged back in, or a
// share mounted again, gets a new id.
func checkRootDevice(st *store.Store, root string) (uint64, bool) {
	dev, ok := deviceOf(root)
	if !ok {
		return 0, false
	}
	rootDevicesMu.Lock()
	was, known := rootDevices[filepath.Clean(root)]
	rootDevicesMu.Unlock()
	if (!known || was != dev) && !holdsLibrary(st, root) {
		return dev, false
	}
	setRootDevice(root, dev)
	return dev, true
}

// holdsLibrary reports whether most of the series stored under root have
// their folder there. Most, not one: a downloader can write a few folders
// into a leftover mount point.
func holdsLibrary(st *store.Store, root string) bool {
	all, err := st.ListSeries()
	if err != nil {
		return false
	}
	total, there := 0, 0
	listings := map[string][]os.DirEntry{}
	for _, s := range all {
		if r, ok := store.RootOf(s.FolderPath); !ok || r != filepath.Clean(root) {
			continue
		}
		total++
		if rel, err := filepath.Rel(root, s.FolderPath); err == nil && existsFold(root, rel, listings) {
			there++
		}
	}
	return total == 0 || there*2 > total
}

// existsFold reports whether rel exists under dir, ignoring case: a folder
// renamed only in case is still there, and the scan adopts its new spelling.
// listings caches the folders it had to read.
func existsFold(dir, rel string, listings map[string][]os.DirEntry) bool {
	if _, err := os.Stat(filepath.Join(dir, rel)); err == nil {
		return true
	}
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		entries, ok := listings[dir]
		if !ok {
			entries, _ = os.ReadDir(dir) // unreadable: nothing found there
			listings[dir] = entries
		}
		i := slices.IndexFunc(entries, func(e os.DirEntry) bool { return strings.EqualFold(e.Name(), part) })
		if i < 0 {
			return false
		}
		dir = filepath.Join(dir, entries[i].Name())
	}
	return true
}
