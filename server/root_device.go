package server

import (
	"errors"
	"os"
	"path/filepath"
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
	for _, s := range all {
		if r, ok := store.RootOf(s.FolderPath); !ok || r != filepath.Clean(root) {
			continue
		}
		total++
		if _, err := os.Stat(s.FolderPath); err == nil {
			there++
		}
	}
	return total == 0 || there*2 > total
}
