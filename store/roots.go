package store

import (
	"path/filepath"
	"strings"
	"sync"
)

// ponytail: process-wide roots; pass roots explicitly if the store ever serves two libraries
var (
	rootsMu      sync.RWMutex
	libraryRoots []string
)

// SetLibraryRoots replaces the registered library roots (stored cleaned).
func SetLibraryRoots(roots []string) {
	cleaned := make([]string, 0, len(roots))
	for _, r := range roots {
		cleaned = append(cleaned, filepath.Clean(r))
	}
	rootsMu.Lock()
	libraryRoots = cleaned
	rootsMu.Unlock()
}

// LibraryRoots returns a copy of the registered library roots.
func LibraryRoots() []string {
	rootsMu.RLock()
	defer rootsMu.RUnlock()
	return append([]string(nil), libraryRoots...)
}

// RootOf returns the longest registered root that is folderPath or a parent
// of it. Separator-aware: "/a/b" is not a parent of "/a/bc".
func RootOf(folderPath string) (string, bool) {
	p := filepath.Clean(folderPath)
	rootsMu.RLock()
	defer rootsMu.RUnlock()
	best, ok := "", false
	for _, r := range libraryRoots {
		if (p == r || strings.HasPrefix(p, strings.TrimSuffix(r, string(filepath.Separator))+string(filepath.Separator))) && (!ok || len(r) > len(best)) {
			best, ok = r, true
		}
	}
	return best, ok
}

// NestedSeries reports whether folderPath sits below an intermediate folder
// rather than directly under its library root.
func NestedSeries(folderPath string) bool {
	root, ok := RootOf(folderPath)
	return ok && filepath.Dir(filepath.Clean(folderPath)) != root
}

// OfflineRefusal is the user-facing reason a change to a series' files is
// refused while its folder is offline.
const OfflineRefusal = "This series is in a folder that's offline. Connect it and try again."

// NestedRefusal is the user-facing reason rename, template and organize
// refuse a series that sits below an intermediate folder.
const NestedRefusal = "This series is in a nested folder. Renaming and organizing nested series isn't supported yet."

var offlineRoots = map[string]bool{} // guarded by rootsMu

// SetOfflineRoots replaces the library roots the launching app declared
// unreachable (-offline). They stay in the library roots, so ids and paths
// still resolve, but nothing may open them: their mount point can be missing,
// hung, or an empty leftover folder.
func SetOfflineRoots(roots []string) {
	m := make(map[string]bool, len(roots))
	for _, r := range roots {
		m[filepath.Clean(r)] = true
	}
	rootsMu.Lock()
	offlineRoots = m
	rootsMu.Unlock()
}

// RootOffline reports whether root was declared offline.
func RootOffline(root string) bool {
	rootsMu.RLock()
	defer rootsMu.RUnlock()
	return offlineRoots[filepath.Clean(root)]
}

// FolderOffline reports whether folderPath is in a root declared offline.
func FolderOffline(folderPath string) bool {
	root, ok := RootOf(folderPath)
	return ok && RootOffline(root)
}
