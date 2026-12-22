package server

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/rthaines211/gutter-server/store"
)

// fakeDevices puts every folder on device 1 except those in the returned map.
func fakeDevices(t *testing.T) map[string]uint64 {
	t.Helper()
	devs := map[string]uint64{}
	real := deviceOf
	deviceOf = func(p string) (uint64, bool) {
		if _, err := os.Stat(p); err != nil {
			return 0, false
		}
		if d, ok := devs[p]; ok {
			return d, true
		}
		return 1, true
	}
	t.Cleanup(func() { deviceOf = real })
	return devs
}

func emptyDir(t *testing.T, dir string) {
	t.Helper()
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
}

func TestDeviceOfReal(t *testing.T) {
	dir := t.TempDir()
	d, ok := deviceOf(dir)
	if !ok || d == 0 {
		t.Errorf("deviceOf(temp dir) = %d, %v", d, ok)
	}
	if _, ok := deviceOf(filepath.Join(dir, "missing")); ok {
		t.Error("deviceOf(missing) = ok")
	}
}

// A share that unmounted after the server started leaves an empty, readable
// folder on another device.
func TestScanEmptyFolderOnAnotherDeviceKeepsRows(t *testing.T) {
	srv, a, b := twoFolders(t)
	devs := fakeDevices(t)
	RecordRootDevices([]string{a, b})
	emptyDir(t, b)
	devs[b] = 2
	os.RemoveAll(filepath.Join(a, "Gone"))
	addComics(t, a, "New/New 001.cbz")

	for range 2 { // the second scan must not take the empty folder as normal
		scanAgain(t, srv, a, b)
		wantRows(t, srv.Store, "beta", 2)
	}
	wantGone(t, srv.Store, "gone")
	if _, err := srv.Store.GetSeries("new"); err != nil {
		t.Errorf("new series: %v", err)
	}
}

// Same device: the person really emptied the folder.
func TestScanEmptyFolderOnSameDevicePrunes(t *testing.T) {
	srv, a, b := twoFolders(t)
	fakeDevices(t)
	RecordRootDevices([]string{a, b})
	emptyDir(t, b)
	scanAgain(t, srv, a, b)
	wantGone(t, srv.Store, "beta")
}

// Something wrote into the leftover mount point: that is not the library.
func TestScanStrayFilesOnAnotherDeviceKeepRows(t *testing.T) {
	srv, a, b := twoFolders(t)
	addComics(t, b, "Delta/Delta 001.cbz", "Echo/Echo 001.cbz")
	scanAgain(t, srv, a, b)
	addUserRows(t, srv.Store)
	devs := fakeDevices(t)
	RecordRootDevices([]string{a, b})
	emptyDir(t, b)
	addComics(t, b, "Beta/Beta 003.cbz")
	devs[b] = 2

	scanAgain(t, srv, a, b)

	wantRows(t, srv.Store, "beta", 2)
	wantRows(t, srv.Store, "delta", 1)
	wantRows(t, srv.Store, "echo", 1)
}

// A drive unplugged and plugged back in gets a new device id. It holds the
// library, so scanning goes on as normal, pruning included.
func TestScanRemountedFolderScansNormally(t *testing.T) {
	srv, a, b := twoFolders(t)
	addComics(t, b, "Delta/Delta 001.cbz", "Echo/Echo 001.cbz")
	scanAgain(t, srv, a, b)
	devs := fakeDevices(t)
	RecordRootDevices([]string{a, b})
	devs[b] = 2
	os.RemoveAll(filepath.Join(b, "Echo"))
	addComics(t, b, "Fox/Fox 001.cbz")

	scanAgain(t, srv, a, b)

	wantGone(t, srv.Store, "echo")
	if _, err := srv.Store.GetSeries("fox"); err != nil {
		t.Errorf("new series on the remounted folder: %v", err)
	}
	// The new device is the known one now.
	emptyDir(t, b)
	devs[b] = 1
	addUserRows(t, srv.Store)
	scanAgain(t, srv, a, b)
	wantRows(t, srv.Store, "beta", 2)
}

// The share goes away while its folders are being listed. Listing errors are
// covered by skip; here the listing just comes back short.
func TestScanFolderVanishingDuringWalkKeepsRows(t *testing.T) {
	for _, after := range []string{"unmounted", "missing", "remounted", "remounted, short listing"} {
		t.Run(after, func(t *testing.T) {
			srv, a, b := twoFolders(t)
			devs := fakeDevices(t)
			RecordRootDevices([]string{a, b})
			readComicDir = func(dir string) ([]os.DirEntry, error) {
				if dir != filepath.Join(b, "Beta") {
					return os.ReadDir(dir)
				}
				switch after {
				case "missing":
					os.RemoveAll(b)
				case "unmounted":
					emptyDir(t, b)
					devs[b] = 2
				case "remounted": // back before the scan looks again
					devs[b] = 2
				default:
					devs[b] = 2
					all, _ := os.ReadDir(dir)
					return all[:1], nil
				}
				return nil, nil
			}
			t.Cleanup(func() { readComicDir = os.ReadDir })

			scanAgain(t, srv, a, b)
			wantRows(t, srv.Store, "beta", 2)
		})
	}
}

// The share goes away after its folders were listed: the check runs again
// just before pruning.
func TestScanFolderVanishingBeforePruneKeepsRows(t *testing.T) {
	srv, a, b := twoFolders(t)
	addComics(t, b, "Delta/Delta 001.cbz")
	scanAgain(t, srv, a, b)
	addUserRows(t, srv.Store)
	fakeDevices(t)
	RecordRootDevices([]string{a, b})
	fake := deviceOf
	deviceOf = func(p string) (uint64, bool) {
		if _, err := srv.Store.GetSeries("new"); err == nil && p == b {
			return 2, true // processing has begun
		}
		return fake(p)
	}
	addComics(t, a, "New/New 001.cbz")
	os.RemoveAll(filepath.Join(b, "Delta"))

	scanAgain(t, srv, a, b)

	wantRows(t, srv.Store, "delta", 1)
	wantRows(t, srv.Store, "beta", 2)
	if _, err := srv.Store.GetSeries("new"); err != nil {
		t.Fatal("test never reached processing")
	}
}

// A folder with no recorded device (added while running) is recorded by its
// first scan.
func TestScanRecordsDeviceOfNewFolder(t *testing.T) {
	devs := fakeDevices(t)
	srv, a, b := twoFolders(t) // scans both, nothing recorded before
	emptyDir(t, b)
	devs[b] = 2
	scanAgain(t, srv, a, b)
	wantRows(t, srv.Store, "beta", 2)
}

// The folder couldn't be read at start, so no device was recorded, and it is
// an empty leftover now.
func TestScanEmptyFolderOnUnknownDeviceKeepsRows(t *testing.T) {
	srv, a, b := twoFolders(t)
	fakeDevices(t)
	rootDevicesMu.Lock()
	delete(rootDevices, b)
	rootDevicesMu.Unlock()
	emptyDir(t, b)
	scanAgain(t, srv, a, b)
	wantRows(t, srv.Store, "beta", 2)
}

// A remounted folder whose names changed only in case since they were stored
// still holds the library. (Only a case-sensitive disk can fail this.)
func TestHoldsLibraryIgnoresCase(t *testing.T) {
	root := t.TempDir()
	addComics(t, root, "Marvel/X-Men By Gillen/X-Men 001.cbz")
	srv := newTestServer(t)
	store.SetLibraryRoots([]string{root})
	t.Cleanup(func() { store.SetLibraryRoots(nil) })
	put := func(id, rel string) {
		if err := srv.Store.UpsertSeries(store.Series{ID: id, Name: id, FolderPath: filepath.Join(root, rel)}); err != nil {
			t.Fatal(err)
		}
	}
	put("x", "marvel/X-Men by Gillen")
	if !holdsLibrary(srv.Store, root) {
		t.Error("a folder that differs in case was not found")
	}
	put("gone", "Marvel/Gone")
	if holdsLibrary(srv.Store, root) {
		t.Error("half of the series is not most of them")
	}
}
