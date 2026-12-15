# Library Folders (Plan 1 of the SpinRack for Mac design) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The server finds series at any folder depth, serves several library folders from the Mac app, reports each folder's state, and says its version.

**Architecture:** Issue IDs become root-relative paths (identical to today's IDs for series directly under a root, so nothing existing changes). The store learns the library roots once (`store.SetLibraryRoots`) so `IssueDir` resolves nested series without changing its callers. The scanner walks each root recursively. File-moving actions (folder rename, template rename, organize) refuse nested series for now.

**Tech Stack:** Go 1.26 (stdlib `flag`, `io/fs`, `net/http`), SQLite store, existing `server`/`store`/`organize` packages.

**Spec:** `~/Projects/gutter/docs/superpowers/specs/2026-12-14-spinrack-mac-app-design.md` (sections "Server work" rows 1, 2, 9, 11; decision 4).

**Branch:** `claude/library-folders`, cut from `claude/project-thread-7902jw` (PR #15, which adds `-bookmark` and `macbridge`). Don't merge anything.

## Global Constraints

- Decision 4, verbatim: "The scanner looks inside nested folders: any folder that directly holds comic files is a series, at any depth."
- Issue ID = `store.PathToID(<path relative to its root>)`. A series directly under a root must keep exactly today's IDs (`PathToID("<Folder>/<file>")`).
- Writeback stays off by default. No task may change `WritebackDisabled` defaults.
- An unreadable root still aborts the scan without pruning (`server/scanner.go` ~97-108). An unreadable subfolder must never cause series to be deleted.
- Dot folders (`.bubbles`, `.ddl`, `.zzz_check`) and dot files are never series or comics, at any depth.
- `/healthz` stays plain text with status line `ok` first; 503 behavior for an unreadable root is unchanged (Docker autoheal depends on it).
- Every new mux route is listed in `RouteRegistry` (`server/routes.go`); `TestRouteRegistryMatchesMux` must pass.
- Don't `gofmt` unrelated code; keep diffs to what each task needs.
- Run tests with `go test ./...` from the repo root (CGO on; macOS).

## Review Focus

1. **A parent folder that holds comics and also has comic subfolders** (`Timeless Tales/Batman/` with loose files plus `Batman/Annuals/`): both become series; neither loses issues. → Task 2, `TestScanLibraryParentAndChildBothSeries`.
2. **An SMB hiccup on one subfolder mid-scan:** series under it are kept, not pruned. → Task 2, `TestScanUnreadableSubdirKeepsSeries`.
3. **Two nested folders with the same name under different parents** (`DC/Batman (2016)` and `Old/Batman (2016)`): they merge as twins as today, both issues' pages still open. → Task 2, `TestScanNestedTwinsResolvePages`.
4. **Renaming or organizing a nested series:** refused with a clear 409/skip, files untouched. → Task 3 tests.
5. **A library already scanned with today's code:** rescanning keeps every issue ID and reading progress. → Task 2, `TestScanLibraryTopLevelIDsUnchanged`.

---

### Task 1: Root-aware issue folders in the store

**Files:**
- Modify: `store/writeback.go:28-43` (`IssueDir`, `InTwinFolder`)
- Create: `store/roots.go`
- Test: `store/issuedir_test.go`

**Interfaces:**
- Produces:
  - `func SetLibraryRoots(roots []string)` (goroutine-safe; replaces the list; stores cleaned paths)
  - `func LibraryRoots() []string`
  - `func RootOf(folderPath string) (root string, ok bool)` — longest registered root that is `folderPath` or a parent of it (separator-aware: `/a/b` is not a parent of `/a/bc`)
  - `func NestedSeries(folderPath string) bool` — true when `RootOf` succeeds and `filepath.Dir(folderPath) != root`. False when no roots are registered.
  - `IssueDir(seriesFolder, issueID, filename string) string` keeps its signature. New rule: if `RootOf(seriesFolder)` finds a root and the decoded ID has a directory part, return `filepath.Join(root, filepath.Dir(rel))`; otherwise fall back to today's formula.

- [ ] **Step 1: Write the failing tests** in `store/issuedir_test.go` (each test calls `SetLibraryRoots` and restores with `t.Cleanup(func(){ SetLibraryRoots(nil) })`):

```go
func TestIssueDirNested(t *testing.T) {
	SetLibraryRoots([]string{"/lib"})
	t.Cleanup(func() { SetLibraryRoots(nil) })
	id := PathToID("DC/Batman (2016)/Batman 001.cbz")
	if got := IssueDir("/lib/DC/Batman (2016)", id, "Batman 001.cbz"); got != "/lib/DC/Batman (2016)" {
		t.Fatalf("got %q", got)
	}
	twin := PathToID("Old/Batman (2016)/Batman 002.cbz")
	if got := IssueDir("/lib/DC/Batman (2016)", twin, "Batman 002.cbz"); got != "/lib/Old/Batman (2016)" {
		t.Fatalf("twin got %q", got)
	}
	if !InTwinFolder("/lib/DC/Batman (2016)", twin, "Batman 002.cbz") { t.Fatal("want twin") }
}

func TestIssueDirTopLevelUnchanged(t *testing.T) // roots {"/lib"}: IssueDir("/lib/Saga", PathToID("Saga/Saga 01.cbz"), "Saga 01.cbz") == "/lib/Saga"; same result with SetLibraryRoots(nil)

func TestNestedSeries(t *testing.T)
// roots {"/lib", "/lib2"}: "/lib/Saga" false; "/lib/DC/Batman" true; "/lib2x/A/B" false (not under a root); no roots → false for "/lib/DC/Batman"
```

- [ ] **Step 2: Run** `go test ./store -run 'TestIssueDir|TestNestedSeries' -v` — expected FAIL: `undefined: SetLibraryRoots`.
- [ ] **Step 3: Implement** `store/roots.go` (package-level `sync.RWMutex` + `[]string`; `// ponytail: process-wide roots; pass roots explicitly if the store ever serves two libraries`) and the new `IssueDir` rule.
- [ ] **Step 4: Run** `go test ./store/... ./match/... ./server/...` — expected PASS (existing callers unchanged).
- [ ] **Step 5: Commit** `git commit -am "store: resolve issue folders against registered library roots"` (add `store/roots.go`).

### Task 2: Recursive scan with root-relative IDs

**Files:**
- Modify: `server/scanner.go` — phase 1 enumeration (~92-124), `comicFile` and `comicFile.id()` (~540), `seriesEntry.files` (~548-575), prune at ~327-348
- Test: `server/scanner_test.go`

**Interfaces:**
- Consumes: `store.PathToID`, `store.SetLibraryRoots` (Task 1).
- Produces: `ScanLibrary(comicDirs []string, st *store.Store, coverDir string, ss *admin.ScanState) error` (signature unchanged). It now calls `store.SetLibraryRoots(comicDirs)` at its start, so every scan path registers roots.
  - `comicFile` gains `root string`; `id()` = `pathToID(rel(root, dir)/name)` with `/` separators.
  - Phase 1: `filepath.WalkDir(root, …)`. Skip dot directories with `fs.SkipDir`. Every directory except the root itself whose `listComics` is non-empty becomes a `seriesEntry{name: filepath.Base(dir), dir, comics, root}`. Entries stay sorted by root then path.
  - A `WalkDir` error on anything below the root: `ss.AddLog("WARN", "skipping <path>: <err>")`, return `fs.SkipDir` for that subtree, and set `partial = true`. When `partial`, the scan finishes and updates what it found but **skips `DeleteSeriesNotIn`** and logs `WARN "scan incomplete: kept series that couldn't be read"`. `removedCount` is 0 then.

- [ ] **Step 1: Write the failing tests** (use `createTestCBZ`, `newTestServer`, temp `coverDir` as in `TestScanLibraryMultipleDirs`; `srv.ComicDirs = []string{root}` so `resolveComicPath` can be checked):

```go
func TestScanLibraryNested(t *testing.T)
// root/Publisher/SeriesA/a.cbz → ListSeries has 1 series named "SeriesA";
// its issue ID == store.PathToID("Publisher/SeriesA/a.cbz");
// srv.resolveComicPath(id) == filepath.Join(root, "Publisher/SeriesA/a.cbz")

func TestScanLibraryTopLevelIDsUnchanged(t *testing.T)
// root/SeriesA/a.cbz → issue ID == store.PathToID("SeriesA/a.cbz")

func TestScanLibraryParentAndChildBothSeries(t *testing.T)
// root/X/x.cbz and root/X/Y/y.cbz → 2 series named "X" and "Y", 1 issue each

func TestScanSkipsNestedDotDirs(t *testing.T)
// root/.bubbles/S/a.cbz and root/A/.ddl/b.cbz plus root/A/a.cbz → exactly 1 series "A" with 1 issue

func TestScanNestedTwinsResolvePages(t *testing.T)
// root/DC/Batman (2016)/Batman 001.cbz and root/Old/Batman (2016)/Batman 002.cbz
// → 1 series, 2 issues; resolveComicPath succeeds for both IDs

func TestScanUnreadableSubdirKeepsSeries(t *testing.T)
// scan root/Pub/A/a.cbz and root/B/b.cbz (2 series); os.Chmod(root/Pub, 0) (restore in Cleanup);
// rescan → still 2 series; scan state log contains "scan incomplete"
// (skip with t.Skip when os.Geteuid()==0)
```

- [ ] **Step 2: Run** `go test ./server -run 'TestScan' -v` — expected the six new tests FAIL (nested series not found / pruned).
- [ ] **Step 3: Implement** the walk, `comicFile.root`, root-relative `id()`, `SetLibraryRoots` call, and the partial-scan prune guard.
- [ ] **Step 4: Run** `go test ./...` — expected PASS, including every existing `TestScan*` and `organize/twins_test.go`.
- [ ] **Step 5: Commit** `git commit -am "scanner: find series at any depth; root-relative issue ids"`

### Task 3: Refuse file moves on nested series

**Files:**
- Modify: `server/rename_folder.go` (~56-75), `server/apply_template.go` (~45-60), `organize/organize.go` `Plan()` (~96-110)
- Test: `server/rename_folder_test.go`, `server/apply_template_test.go`, `organize/organize_test.go`

**Interfaces:**
- Consumes: `store.NestedSeries(folderPath string) bool` (Task 1); `series.FolderPath` from `st.GetSeries`.
- Produces: `const NestedRefusal = "This series is in a nested folder. Renaming and organizing nested series isn't supported yet."` in `store/roots.go`, reused by all three.

Behavior:
- Rename folder and apply template: before touching disk, load the series; if `store.NestedSeries(series.FolderPath)` → `writeJSONError(w, http.StatusConflict, store.NestedRefusal)`. Apply template's dry run refuses too.
- Organize `Plan()`: a confirmed series whose `FolderPath` is nested gets no ops, so it never appears in `Plan.Series`.

- [ ] **Step 1: Write the failing tests:**
  - `TestRenameFolderRefusesNested`: series folder `root/Pub/A` scanned; POST rename → 409, body contains `"nested folder"`, `root/Pub/A` still exists.
  - `TestApplyTemplateRefusesNested`: same setup, dry run and apply → 409 each; file names unchanged.
  - `TestPlanSkipsNestedSeries`: a confirmed nested series that would otherwise rename → `len(plan.Series) == 0`.
- [ ] **Step 2: Run** `go test ./server ./organize -run 'Nested' -v` — expected FAIL.
- [ ] **Step 3: Implement** the three guards.
- [ ] **Step 4: Run** `go test ./...` — expected PASS.
- [ ] **Step 5: Commit** `git commit -am "Refuse rename and organize on nested series for now"`

### Task 4: Several library folders from the Mac app

**Files:**
- Modify: `main.go` (~37-62), `server/admin/config.go` (`handleAddDir`, `handleRemoveDir`, ~110-135)
- Create: `flags.go`, `flags_test.go` (package `main`)

**Interfaces:**
- Produces: `type stringList []string` implementing `flag.Value` (`String() string` joins with `, `; `Set(v string) error` appends). `-bookmark` becomes `flag.Var(&bookmarks, "bookmark", "macOS: file with bookmark data for a comics folder (repeat for each folder)")`.
- `main`: when `len(bookmarks) > 0`, resolve each with `macbridge.Open` in order, `cfg.ComicDirs = dirs`, and start the parent watchdog once. A bookmark that fails to resolve logs `macbridge: skipping <file>: <err>` and is left out; if none resolve, `log.Fatal` as today.
- After `cfg.Validate()`: `store.SetLibraryRoots(cfg.ComicDirs)`. In both admin dir handlers, after `a.ComicDirs = snap.ComicDirs`: `store.SetLibraryRoots(a.ComicDirs)`.
- One `-bookmark` keeps today's behavior exactly (today's LCS app passes one; it needs no change).

- [ ] **Step 1: Write the failing test** `TestStringListRepeats`: `fs := flag.NewFlagSet("t", flag.ContinueOnError); var b stringList; fs.Var(&b, "bookmark", ""); fs.Parse([]string{"-bookmark", "a", "-bookmark", "b"})` → `b == stringList{"a", "b"}`, `b.String() == "a, b"`.
- [ ] **Step 2: Run** `go test . -run TestStringListRepeats -v` — expected FAIL: `undefined: stringList`.
- [ ] **Step 3: Implement** `flags.go` and the `main.go` / admin changes.
- [ ] **Step 4: Verify:** `go test ./...` PASS; `go build -o /tmp/lcs-check . && /tmp/lcs-check -h 2>&1 | grep -c bookmark` prints `1`.
- [ ] **Step 5: Commit** `git commit -am "Accept a -bookmark per library folder"` (add `flags.go`, `flags_test.go`).

### Task 5: Source state and server version for the app

**Files:**
- Create: `server/sources.go`, `server/sources_test.go`
- Modify: `server/router.go` (~90), `server/routes.go` (registry), `server/healthz.go`, `server/healthz_test.go`

**Interfaces:**
- Consumes: `writeback.Writable(dirs []string) bool`, `admin.Version`, `s.Store.ListSeries()`, `store.RootOf`.
- Produces: `GET /sources` (authenticated like other routes), JSON array:

```json
[{"path": "/Users/x/Mounts/Media/comics", "online": true, "writable": false, "series_count": 304}]
```

  - `online`: `os.ReadDir(path)` succeeds. `writable`: `online && writeback.Writable([]string{path})`. `series_count`: series whose `RootOf(FolderPath)` is this path.
  - RouteRegistry entry: `{"GET", "/sources", "Library", "Library folders with online and writable state"}`.
- `/healthz` appends two informational lines after the existing ones: `version: <admin.Version>` and `capabilities: nested_series, sources, multi_root`. Status codes and the first line are unchanged.

- [ ] **Step 1: Write the failing tests:**
  - `TestSourcesReportsState`: two temp roots, one with a scanned series, one `os.Chmod(dir, 0o555)` (restore in Cleanup; skip as root) → 200; entry 1 `online && writable && series_count == 1`; entry 2 `online && !writable && series_count == 0`.
  - `TestSourcesOfflineRoot`: `ComicDirs = {"/nonexistent-root"}` → 200, `online == false`, `writable == false`.
  - `TestHealthzReportsVersion`: body contains `"version: "` and `"capabilities: nested_series"`; existing `TestHealthzOK` and `TestHealthzUnreadableRoot` still pass.
- [ ] **Step 2: Run** `go test ./server -run 'TestSources|TestHealthz|TestRouteRegistry' -v` — expected FAIL.
- [ ] **Step 3: Implement** `HandleSources`, the route, the registry entry, and the healthz lines.
- [ ] **Step 4: Run** `go test ./...` — expected PASS.
- [ ] **Step 5: Commit** `git commit -am "Add /sources and version lines in /healthz"` (add new files).

### Task 6: Check it against the real library

No new code. Run on the Mac mini, against the read-only mount.

- [ ] **Step 1:** Build the helper: `go build -o /tmp/lcs-check .`
- [ ] **Step 2:** Run it on a throwaway config, port 18082, `comic_dirs: [~/Mounts/Media/comics/Timeless Tales, ~/Mounts/Media/comics/Comic Continuum]`, `db_path` and `cover_dir` in a temp dir. Don't touch the running LCS app or the homelab.
- [ ] **Step 3:** `POST /library/refresh`, wait for `last_scan` in `/healthz`. Expected: series count well above 304; `/sources` shows both roots `online: true, writable: false`; healthz shows `version:` and `capabilities:`.
- [ ] **Step 4:** Open one page of a nested series (`GET /comics/<id>/pages/0` → 200 image).
- [ ] **Step 5:** Stop the check server; report counts before/after in the PR description.
