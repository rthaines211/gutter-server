# Server Admin API (Plan 2 of the SpinRack for Mac design) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Serve every admin action, a live job event stream, logs and activity, page manifests, page thumbnails, a seen-devices list and issue search as JSON, so SpinRack for Mac can build its Inbox, Server area, reader scrubber and ⌘K on the HTTP API alone.

**Architecture:** The admin package's HTML handlers keep working; each action's logic moves into a shared method that both the form handler and a new JSON handler call, so the mutual-exclusion guards (`canStartMatchRun`, `canStartOrganize`, `BeginWriteback`) stay in exactly one place. JSON admin routes live under `/admin/` (no underscore; `/_admin/` stays HTML) and are mounted by `Admin.RegisterAPI`. An in-process `EventHub` fans job events out to `GET /admin/events` (SSE). Reader-facing additions (manifest, thumbnails, search, devices) are ordinary `server` routes.

**Tech Stack:** Go 1.x stdlib `net/http` (1.22 patterns), SQLite via `store`, `golang.org/x/image` (already a dependency; add its `webp` decoder).

**Spec:** `/Users/ryanhaines/Projects/.build-loop/context/spec.md` ("Server work (gutter-server)" table). Roadmap entry: `server-admin-api`. Not split: 11 tasks.

## Decisions

- Ryan's answers to earlier questions: none yet.
- Claude's calls (the spec leaves JSON shapes and SSE format to the builder):
  - JSON admin routes are under `/admin/`; errors are `{"error": "..."}` (existing `apiError`). A refused guard is `409 {"error":"busy","reason":<busyReason()>}`. Matching off is the existing `412` from `matchingOn`.
  - Times in new JSON are RFC 3339 (`time.Time`), matching `ScanSnapshot`.
  - SSE frames are `event: <type>\ndata: <json>\n\n`, with `: ping` keepalives every 25 s and a `state` event first on connect.
  - JSON organize apply **requires** `series_id` (anti-goal: never bulk by default). The HTML form keeps today's behavior.
  - The writeback toggle is live: turning it on starts the worker without a restart; turning it off stops it. It persists `writeback_disabled` like `SetScanInterval` persists the interval. It's refused while `GUTTER_WRITEBACK` is set or the library isn't writable.
  - Devices are keyed by the `X-Device-ID` header SpinRack already sends, falling back to user agent + IP for OPDS/KOReader. Only authenticated requests count.
  - Not built (YAGNI, nothing in the spec's server table asks for it): scan cancel, per-file scan events. `scan.progress` events carry counts; clients refetch `/library` for covers.

## Global Constraints

- Keep the mutual-exclusion guards in `server/admin/admin.go` (~70-122). No new code path may start match, organize or writeback without going through them.
- Writeback stays off by default. No task changes `WritebackDisabled`'s default (`config.go:113`).
- "Anything that renames, moves or writes files without the user asking" is out: organize apply over JSON is one series per call.
- `/healthz` stays plain text, `ok` first, and its 503 behavior is unchanged.
- Every new route in `s.routes()` is listed in `RouteRegistry` (`server/routes.go`). JSON admin routes are listed there with Group `"Admin API"`, and `TestRouteRegistryMatchesMux` skips that group the same way it skips `"Review"`.
- All new routes sit behind `RequireAuth` (one shared password). No new unauthenticated route.
- Long-lived streams call `http.NewResponseController(w).SetWriteDeadline(time.Time{})` (the server's `WriteTimeout` is 5 min), as `server/remote.go:109` does.
- Don't `gofmt` unrelated code. Run `go test ./...` from the repo root.

## Review Focus

1. **Busy guard across HTML and JSON:** a JSON `POST /admin/match/run` while an HTML organize apply holds the gate gets 409 with reason "an organize apply is already running", and the reverse holds too. Test in Task 1 and Task 2.
2. **A slow or vanished SSE client** must never block a publisher (scan, writeback) or leak a goroutine. Test in Task 5: a subscriber that never reads, then 1,000 publishes return promptly; after cancel, the subscriber count is 0.
3. **Long comic IDs:** IDs are base64 of the relative path and can pass 255 bytes, so a thumbnail cache filename built from the ID breaks on deep folders. Test in Task 9 with a 400-character ID.
4. **Odd pages:** a WebP page, or bytes that don't decode, must not fail the whole manifest or crash thumbnails. Test in Task 8 (manifest entry `0×0`, other pages fine) and Task 9 (`422`).
5. **Writeback toggle on a read-only library or with `GUTTER_WRITEBACK` set** returns 409 and leaves both the config file and the worker unchanged. Test in Task 3.

---

### Task 1: Match actions as JSON

**Files:**
- Modify: `server/admin/match.go` (`handleMatchRun` ~179, `handleMatchConfirmAll` ~242, `handleMatchMarkCollection` ~370, `handleMatchRepin` ~428)
- Modify: `server/admin/review_api.go` (`RegisterAPI`, `apiFail`)
- Create: `server/admin/admin_api.go`, `server/admin/admin_api_test.go`
- Modify: `server/routes.go`, `server/routes_test.go` (skip Group `"Admin API"`)

**Interfaces:**
- Produces (in `match.go`, HTML handlers call these and keep their redirects and messages):
  - `func (a *Admin) startMatchRun() bool`: acquires via `canStartMatchRun`, launches the detached 30-minute run (body moved from `handleMatchRun`), returns false when busy.
  - `type ConfirmAllResult struct { Confirmed, Failed, Total int; FirstError string }` (JSON `confirmed, failed, total, first_error`) and `func (a *Admin) confirmAll() (ConfirmAllResult, error)`.
  - `func (a *Admin) markCollection(id string) error` and `func (a *Admin) repin(seriesID, issueID, upstreamID, repinVolume string) error`.
  - New sentinels: `ErrNoIssueMatches`, `ErrNoNumber`, `ErrNotInVolume`, `ErrRepinTarget` ("upstream_id or repin_volume required"). `apiFail` maps the four new ones to 400 and keeps its existing mappings (`ErrAlreadyConfirmed` → 409 "already confirmed", `ErrNoVolume`/`ErrBadSource` → 400, `store.ErrNotFound` → 404). Every new handler reports errors through `apiFail`.
  - `func apiBusy(w http.ResponseWriter, reason string)` writes `409 {"error":"busy","reason":reason}`.
- Routes (`RegisterAPI`):
  - `POST /admin/match/run` → `202 {"started":true}`, 409 busy, 412 off
  - `POST /admin/match/confirm-all` → `200 ConfirmAllResult`
  - `POST /admin/match/{id}/unconfirm` → 204
  - `POST /admin/match/{id}/volume` body `{"source":"comicvine","volume_id":"123"}` → 204 (pin only, no confirm; `source` defaults to comicvine)
  - `POST /admin/match/{id}/collection` → 204
  - `POST /admin/match/{id}/repin` body `{"issue_id":"..","upstream_id":"..","repin_volume":".."}` → 204

- [ ] **Step 1: Write failing tests** in `admin_api_test.go` (reuse the store/admin setup from `match_test.go`; set `a.runMatch` to a func that blocks on a channel):
  - `TestAPIMatchRunBusyWhenOrganizing`: `a.organizeRunning.Store(true)`; POST → 409, JSON `reason == "an organize apply is already running"`, `runMatch` never called.
  - `TestAPIMatchRunStartsOnce`: first POST → 202; second while blocked → 409 with reason "a match run is in progress"; after the channel closes, `matchRunning` is false.
  - `TestAPIConfirmAllCounts`: two high_confidence series, one with empty volume → `{"confirmed":1,"failed":1,"total":2}` and `first_error` non-empty.
  - `TestAPIUnconfirm`: confirmed series → 204 and state becomes high_confidence; unknown id → 404.
  - `TestAPISetVolumeRefusedWhenConfirmed` → 409; `TestAPIMarkCollectionNoIssueMatches` → 400.
  - `TestAPIRepinNeedsTarget`: neither `upstream_id` nor `repin_volume` → 400.
  - `TestAPIMatchOff`: `a.Match = nil` → run, volume and repin return 412.
- [ ] **Step 2: Run** `go test ./server/admin -run TestAPI -v`. Expected: FAIL (`404` / undefined).
- [ ] **Step 3: Implement** the shared methods, the six handlers in `admin_api.go`, and the `RouteRegistry` rows (Group `"Admin API"`).
- [ ] **Step 4: Run** `go test ./server/... -v -run 'TestAPI|TestMatch|TestRouteRegistry'` then `go test ./...`. Expected: PASS, existing HTML match tests unchanged.
- [ ] **Step 5: Commit** `admin: match actions as JSON under /admin/match`

### Task 2: Organize plan and apply as JSON

**Files:**
- Modify: `server/admin/organize.go` (`handleOrganizeApply` ~140)
- Modify: `server/admin/admin_api.go`, `server/admin/admin_api_test.go`, `server/routes.go`

**Interfaces:**
- Produces: `func (a *Admin) applyOrganize(seriesID string) (*organize.Report, error)` (guard, `SetOrganizeRunning`, `Apply`), returning `ErrBusy` (new sentinel) when `canStartOrganize` fails. The HTML handler uses it.
- DTOs (organize types have no JSON tags; don't add tags to package `organize`): `OrganizePlanJSON{Series []OrganizeSeriesJSON "series"; Totals {FolderRenames "folder_renames", Moves "moves", Renames "renames", Flags "flags"}}`, `OrganizeSeriesJSON{SeriesID "series_id", SeriesName "series_name", Ops []OrganizeOpJSON "ops"}`, `OrganizeOpJSON{Kind "kind", IssueID "issue_id", Old "old", New "new", Reason "reason"}`.
- Routes: `GET /admin/organize/plan` → `OrganizePlanJSON` (412 when matching off). `POST /admin/organize/apply` body `{"series_id":".."}` → `200 {"applied":n,"skipped":n,"errors":[...]}` (`errors` is `[]` not null); 400 without `series_id`; 409 busy.

- [ ] **Step 1: Write failing tests:** `TestAPIOrganizeApplyRequiresSeries` (empty body → 400, no apply ran); `TestAPIOrganizeApplyBusyWhenMatching` (`matchRunning` true → 409 reason "a match run is in progress"); `TestAPIOrganizeApplyBusyWhenScanning` (`ScanState.StartScan()` → 409); `TestAPIOrganizePlanShape` (use the fixture from `organize_test.go`/`pipeline_test.go` that yields one rename_folder op → `series[0].ops[0].kind == "rename_folder"`, `totals.folder_renames == 1`).
- [ ] **Step 2: Run** `go test ./server/admin -run TestAPIOrganize -v`. Expected: FAIL.
- [ ] **Step 3: Implement** `applyOrganize`, the DTO mapping and both handlers, plus `RouteRegistry` rows.
- [ ] **Step 4: Run** `go test ./...`. Expected: PASS.
- [ ] **Step 5: Commit** `admin: organize plan and per-series apply as JSON`

### Task 3: Writeback status, live toggle and enqueue

**Files:**
- Modify: `config/config.go` (add setter + lock check), `config/config_test.go`
- Modify: `server/admin/admin.go` (fields), `server/admin/match.go` (`handleMatchWriteback` ~636), `main.go` (~223-235)
- Modify: `writeback/worker.go` (result hook)
- Create: `server/admin/writeback_api.go`, `server/admin/writeback_api_test.go`

**Interfaces:**
- `func (c *Config) SetWritebackEnabled(on bool) error`: sets `WritebackDisabled = !on`, persists (`Save`). `func (c *Config) WritebackEnvLocked() bool`: true when `fileVals["GUTTER_WRITEBACK"]` is present (env set at start).
- `writeback.Worker` gains `OnResult func(comicID string, err error)`, called after `MarkWritebackDone`/`MarkWritebackError` in `ProcessOne` (nil-safe). Task 6 wires it.
- Admin gains `NewWritebackWorker func() WritebackRunner` (set by `main`) with `type WritebackRunner interface{ Start(); Stop() }`, plus unexported `wbMu sync.Mutex` and `wbWorker WritebackRunner`.
- `func (a *Admin) SetWritebackEnabled(on, persist bool) error`: under `wbMu`, start or stop the worker. Enabling returns `ErrWritebackLocked` when `Config.WritebackEnvLocked()` and persist is true, and `ErrReadOnly` when `!writeback.Writable(a.ComicDirs)`. Persists only when `persist`. Idempotent.
- `func (a *Admin) enqueueWriteback() (int, error)`: the body of `handleMatchWriteback` (Apply backfills + `EnqueueWritebackForConfirmed`), returning its count.
- `main.go`: replace the inline worker start with `adm.NewWritebackWorker = func() admin.WritebackRunner { return writeback.New(db, cfg.ComicDirs, cfg.CoverDir, 500*time.Millisecond, adm) }`, then, unless dirs are empty or `cfg.WritebackDisabled`, `adm.SetWritebackEnabled(true, false)` (the same log lines as today on each branch), and `defer adm.SetWritebackEnabled(false, false)`.
- Routes: `GET /admin/writeback` → `{"enabled":bool,"writable":bool,"env_locked":bool,"counts":{"pending":n,"done":n,"error":n}}` (counts from `CountWritebackByStatus`). `PUT /admin/writeback` body `{"enabled":bool}` → the same body after the change; 409 `{"error":..}` for locked/read-only. `POST /admin/writeback/enqueue` → `{"enqueued":n}`.

- [ ] **Step 1: Write failing tests:**
  - `config`: `TestSetWritebackEnabledPersists` (load temp yaml, enable, reload → `WritebackDisabled == false`); `TestWritebackEnvLocked` (`t.Setenv("GUTTER_WRITEBACK","false")` → locked).
  - `admin` (fake `WritebackRunner` counting Start/Stop; temp writable dir in `ComicDirs`): `TestAPIWritebackToggle` (PUT true → Start once, GET `enabled:true`; PUT true again → still one Start; PUT false → Stop once); `TestAPIWritebackReadOnly` (dir `chmod 0555` → PUT true is 409, Start never called, config file bytes unchanged); `TestAPIWritebackEnvLocked` → 409, file unchanged; `TestAPIWritebackEnqueue` (one confirmed series with two issues → `{"enqueued":2}`).
- [ ] **Step 2: Run** `go test ./config ./server/admin -run 'Writeback' -v`. Expected: FAIL.
- [ ] **Step 3: Implement** config methods, worker hook, Admin toggle, handlers, `main.go` wiring, `RouteRegistry` rows. `handleMatchWriteback` calls `enqueueWriteback`.
- [ ] **Step 4: Run** `go test ./...` and `go build ./...`. Expected: PASS.
- [ ] **Step 5: Commit** `admin: writeback status, live opt-in toggle and enqueue as JSON`

### Task 4: Scan schedule and library folders as JSON

**Files:**
- Modify: `server/admin/scanner.go` (`handleSetSchedule`), `server/admin/config.go` (`handleAddDir`, `handleRemoveDir`)
- Modify: `server/admin/admin_api.go`, `server/admin/admin_api_test.go`

**Interfaces:**
- `func (a *Admin) setSchedule(interval string) error`: accepts `""`, `"off"` (stored as `""`), `30m0s`, `1h0m0s`, `6h0m0s`, `24h0m0s`; else `ErrBadInterval`. The HTML handler keeps accepting what it does today (don't validate there).
- `func (a *Admin) addDir(dir string) error` / `removeDir(dir string) error`: `Config.AddDir/RemoveDir`, then `a.ComicDirs = snap.ComicDirs` and `store.SetLibraryRoots(a.ComicDirs)` (as the HTML handlers do now).
- Routes: `GET /admin/scan/schedule` → `{"interval":"1h0m0s"}` (`""` = manual). `PUT /admin/scan/schedule` body `{"interval":".."}` → same; 400 on bad value. `GET /admin/dirs` → `{"dirs":[...]}`. `POST /admin/dirs` body `{"dir":".."}` → `{"dirs":[...]}`; 400 unless the path is absolute and `os.Stat` says it's a directory, or the config refuses it ("directory already exists"). `DELETE /admin/dirs?dir=..` → `{"dirs":[...]}`; 400 for the last dir.

- [ ] **Step 1: Write failing tests:** `TestAPIScheduleRoundTrip` (PUT `6h0m0s` → GET returns it, `Config.ScanInterval == "6h0m0s"`); `TestAPIScheduleRejectsJunk` (`"5s"` → 400); `TestAPIAddDirValidates` (relative path → 400; missing path → 400; temp dir → 200 and listed); `TestAPIRemoveLastDir` → 400.
- [ ] **Step 2: Run** `go test ./server/admin -run 'TestAPISchedule|TestAPI.+Dir' -v`. Expected: FAIL.
- [ ] **Step 3: Implement** the shared methods and handlers, plus `RouteRegistry` rows.
- [ ] **Step 4: Run** `go test ./...`. Expected: PASS.
- [ ] **Step 5: Commit** `admin: scan schedule and library folders as JSON`

### Task 5: Event hub and SSE stream

**Files:**
- Create: `server/admin/events.go`, `server/admin/events_test.go`
- Modify: `server/admin/admin.go` (field `Events *EventHub`, set in `New`), `server/admin/scanstate.go` (field), `server/admin/admin_api.go`, `server/routes.go`

**Interfaces:**
- `type Event struct { Type string; Data any }`. `type EventHub struct` (mutex + `map[chan Event]struct{}`), `func NewEventHub() *EventHub`, `func (h *EventHub) Publish(typ string, data any)` (nil-receiver safe; non-blocking send, drops for a full subscriber: `// ponytail: drop on full buffer; clients resync from the state event on reconnect`), `Subscribe() (chan Event, func())` with buffer 64, `Subscribers() int`.
- `ScanState` gains `Events *EventHub` (main sets `scanState.Events = adm.Events`; Task 6 publishes from it).
- `type JobsSnapshot struct { Scan ScanSnapshot "scan"; MatchRunning "match_running"; OrganizeRunning "organize_running"; WritebackRunning "writeback_running"; WritebackEnabled "writeback_enabled" bool }`, with `Scan.LogEntries` emptied. `func (a *Admin) jobs() JobsSnapshot`.
- Routes: `GET /admin/jobs` → `JobsSnapshot`. `GET /admin/events` → SSE: headers as `server/remote.go:101-111`, write-deadline cleared, first frame `event: state` with `JobsSnapshot`, then each event as `event: <Type>\ndata: <json(Data)>\n\n`, `: ping\n\n` every 25 s (`eventsKeepalive` var so tests can shorten it), and return on `r.Context().Done()` or a write error.

- [ ] **Step 1: Write failing tests:** `TestEventHubNeverBlocks` (subscribe, never read, 1,000 `Publish` calls finish within 1 s); `TestEventHubUnsubscribe` (cancel → `Subscribers() == 0`; `Publish` on a nil hub doesn't panic); `TestAPIEventsStream` (`httptest.NewServer` around the handler; read the first frame → `event: state`; `Publish("scan.started", map[string]int{"total":3})` → the next frame is `event: scan.started` with `data: {"total":3}`; close the client → `Subscribers()` reaches 0 within 1 s).
- [ ] **Step 2: Run** `go test ./server/admin -run 'TestEventHub|TestAPIEvents' -v`. Expected: FAIL.
- [ ] **Step 3: Implement** `events.go`, the two handlers and `RouteRegistry` rows.
- [ ] **Step 4: Run** `go test -race ./server/admin`. Expected: PASS.
- [ ] **Step 5: Commit** `admin: event hub and /admin/events SSE stream`

### Task 6: Publish scan, pipeline, match, organize and writeback events

**Files:**
- Modify: `server/admin/scanstate.go`, `server/admin/match.go` (`startMatchRun`), `server/admin/organize.go` (`applyOrganize`), `server/admin/writeback_api.go` (worker factory wiring), `main.go`
- Test: `server/admin/events_test.go`

**Interfaces:**
- Consumes: `EventHub.Publish` (Task 5), `Worker.OnResult` (Task 3).
- Event types and data (exact names; SpinRack will switch on them):
  - `scan.started` `{}` from `StartScan`; `scan.progress` `{"scanned":n,"total":n}` from `SetTotal` and `IncrScanned`, at most one per 250 ms (always one when `scanned == total`); `scan.finished` `{"new":n,"removed":n,"warnings":n,"duration_ms":n}` from `FinishScan`.
  - `pipeline.started` / `pipeline.finished` `{}` from `SetPipelineRunning` on a change of value only.
  - `match.started` `{}` / `match.finished` `{"error":""}` around the detached run in `startMatchRun`.
  - `organize.started` `{"series_id":..}` / `organize.finished` `{"series_id":..,"applied":n,"skipped":n,"errors":[...]}` in `applyOrganize`.
  - `writeback.done` `{"comic_id":..}` / `writeback.error` `{"comic_id":..,"error":..}` from `OnResult`, which `SetWritebackEnabled` sets on the worker it creates. Make `NewWritebackWorker` return `*writeback.Worker` via a small adapter if needed. The hook must reach the worker without `main` doing it.
- Publishing happens outside `ScanState.mu` (compute under the lock, publish after unlock).

- [ ] **Step 1: Write failing tests:** `TestScanEvents` (`ss.Events = hub`; `StartScan`, `SetTotal(3)`, `IncrScanned`×3, `FinishScan` → received types in order start with `scan.started` and end with `scan.progress` `{"scanned":3,"total":3}` then `scan.finished`); `TestScanProgressThrottled` (`SetTotal(10000)` + 10,000 `IncrScanned` in a tight loop → fewer than 50 `scan.progress` events); `TestMatchEvents` (blocking `runMatch` → `match.started`, then after release `match.finished`); `TestPipelineEventsOnChangeOnly` (`SetPipelineRunning(true)` twice → one `pipeline.started`).
- [ ] **Step 2: Run** `go test ./server/admin -run 'Events|Throttled' -v`. Expected: FAIL.
- [ ] **Step 3: Implement** the publishes and the `main.go` line `scanState.Events = adm.Events`.
- [ ] **Step 4: Run** `go test -race ./...`. Expected: PASS.
- [ ] **Step 5: Commit** `admin: publish scan, pipeline, match, organize and writeback events`

### Task 7: Logs and activity as JSON

**Files:**
- Create: `server/admin/serverlog.go`, `server/admin/serverlog_test.go`
- Modify: `server/admin/admin.go` (field `ServerLog *LineRing`), `server/admin/admin_api.go`, `main.go` (first lines of `main`), `server/routes.go`

**Interfaces:**
- `type LineRing struct` (mutex, capacity 1000, `[]ServerLogLine`), `func NewLineRing(n int) *LineRing`, `Write(p []byte) (int, error)` (an `io.Writer` that splits on `\n`, keeps partial lines until the newline, stamps `time.Now()`), `Recent(n int) []ServerLogLine` oldest-first. `type ServerLogLine struct { Time time.Time "time"; Message string "message" }`.
- `main.go`: `serverLog := admin.NewLineRing(1000)`; `log.SetOutput(io.MultiWriter(os.Stderr, serverLog))` before `config.Load`, so startup lines (match disabled, writeback off) are captured; then `adm.ServerLog = serverLog`.
- Routes: `GET /admin/logs?limit=200` (default 200, max 1000) → `{"server":[ServerLogLine...],"requests":[{"time","method","path","status","duration_ms"}]}` from `ServerLog.Recent` and `RequestLog.Recent`. `GET /admin/activity?limit=100` (max 500) → `{"runs":[{"id","started_at","finished_at","series_count","skipped_reason","attention","events":[...]}]}`, times RFC 3339 from the ms fields, `attention` from the existing `attention()`, events as snake_case copies of `store.PipelineEvent`'s fields.

- [ ] **Step 1: Write failing tests:** `TestLineRingSplitsAndCaps` (write `"a\nb"`, then `"c\n"` → `["a","bc"]`; 1,005 lines into a 1,000 ring → first kept is line 6); `TestAPILogsShape` (two ring lines + one `RequestLog.Add` → both arrays have them, `status` is an int); `TestAPILogsLimitClamped` (`limit=99999` → at most 1000); `TestAPIActivity` (one run with a `flagged` event → `attention:true`, `started_at` parses as RFC 3339).
- [ ] **Step 2: Run** `go test ./server/admin -run 'LineRing|TestAPILogs|TestAPIActivity' -v`. Expected: FAIL.
- [ ] **Step 3: Implement** the ring, handlers, `main.go` wiring and `RouteRegistry` rows.
- [ ] **Step 4: Run** `go test ./...`. Expected: PASS.
- [ ] **Step 5: Commit** `admin: server log ring, logs and activity as JSON`

### Task 8: Page manifest

**Files:**
- Create: `server/manifest.go`, `server/manifest_test.go`
- Modify: `server/router.go` (route), `server/routes.go`

**Interfaces:**
- Route: `GET /comics/{id}/manifest` → `{"pages":[{"width":w,"height":h}, ...]}`, array index = the `{num}` used by `GET /comics/{id}/pages/{num}` (same `PageAt` index). 404 for an unknown id (as `HandleComicPage`).
- `func (s *Server) HandleComicManifest(w, r)`: `resolveComicPath`, `getArchive`, then per page `image.DecodeConfig` under `cached.mu` (header bytes only). A page that fails to decode gets `{0,0}` and the rest continue. Cache in `s.Cache` under `"manifest:" + id + ":" + strconv.FormatInt(mtimeUnixNano, 10)`, so a rewritten archive recomputes. `Cache-Control: no-cache`.
- Register WebP: `_ "golang.org/x/image/webp"` in `server/thumbnail.go` (covers this task and Task 9).

- [ ] **Step 1: Write failing tests** (build CBZs with the helpers in `scanner_test.go`/`comic_test.go`, writing real PNG bytes of known sizes): `TestManifestSizes` (pages 800×1200 and 1600×1200 → exactly those, in page order); `TestManifestBadPage` (second entry is junk bytes named `.jpg` → `{0,0}` there, 200 overall); `TestManifestWebP` (a WebP page from a checked-in `testdata/page.webp`, or skip if adding a binary fixture is refused → real size); `TestManifestUnknownComic` → 404.
- [ ] **Step 2: Run** `go test ./server -run TestManifest -v`. Expected: FAIL.
- [ ] **Step 3: Implement** the handler, route and `RouteRegistry` row (Group `"Comics"`; Task 9's thumbnail row too).
- [ ] **Step 4: Run** `go test ./...`. Expected: PASS.
- [ ] **Step 5: Commit** `server: per-comic page manifest with page sizes`

### Task 9: Page thumbnails

**Files:**
- Create: `server/page_thumbnail.go`, `server/page_thumbnail_test.go`
- Modify: `server/router.go`, `server/routes.go`

**Interfaces:**
- Route: `GET /comics/{id}/pages/{num}/thumbnail` → `image/jpeg`, 300 px wide (`GenerateThumbnail`). 404 for an unknown comic or page out of range, 422 `{"error":"page is not a decodable image"}` when decode fails.
- Disk cache: `<CoverDir>/page_thumbs/<hex(sha256(id))>/<num>.jpg` (never the raw ID: base64 IDs pass the 255-byte filename limit). Regenerate when the archive's mtime is newer than the thumbnail's. Write to a temp file in the same dir and `os.Rename` into place, so two concurrent requests never serve a half-written JPEG. `Cache-Control: public, max-age=86400`.
- Calls `s.notePageServed()` like `HandleComicPage`, so the tagger yields while someone scrubs.

- [ ] **Step 1: Write failing tests:** `TestPageThumbnail` (1200×1800 PNG page → 200, decodes as JPEG 300×450, a file exists under `page_thumbs/`); `TestPageThumbnailCached` (second request doesn't reopen the archive: delete the CBZ after the first request, the second still returns 200); `TestPageThumbnailLongID` (series folder name of 300 characters → 200); `TestPageThumbnailBadPage` → 422; `TestPageThumbnailOutOfRange` → 404.
- [ ] **Step 2: Run** `go test ./server -run TestPageThumbnail -v`. Expected: FAIL.
- [ ] **Step 3: Implement.** Note for `TestPageThumbnailCached`: check the cache before `resolveComicPath`'s archive open, but still `os.Stat` the archive for the mtime when it exists; a missing archive with a cached thumbnail serves the cache.
- [ ] **Step 4: Run** `go test ./...`. Expected: PASS.
- [ ] **Step 5: Commit** `server: cached page thumbnails for the reader scrubber`

### Task 10: Device registry with last seen

**Files:**
- Create: `store/devices_seen.go`, `store/devices_seen_test.go`, `server/devices_seen.go`, `server/devices_seen_test.go`
- Modify: `store/db.go` (schema), `server/router.go` (`NewRouter` middleware, CORS allow header `X-Device-Name`), `server/routes.go`

**Interfaces:**
- Schema: `CREATE TABLE IF NOT EXISTS devices_seen (id TEXT PRIMARY KEY, name TEXT NOT NULL DEFAULT '', user_agent TEXT NOT NULL DEFAULT '', ip TEXT NOT NULL DEFAULT '', first_seen INTEGER NOT NULL, last_seen INTEGER NOT NULL)`.
- `type SeenDevice struct { ID, Name, UserAgent, IP string; FirstSeen, LastSeen time.Time }` (JSON `id, name, user_agent, ip, first_seen, last_seen`). `func (s *Store) TouchDevice(d SeenDevice) error` (upsert; keeps `first_seen`, updates the rest; ms in the DB). `func (s *Store) ListSeenDevices() ([]SeenDevice, error)`, newest `last_seen` first.
- Middleware `func (s *Server) recordDevice(next http.Handler) http.Handler`, applied as `handler = s.recordDevice(mux)` **before** `RequireAuth` wraps it (so only authenticated requests reach it). Key: `X-Device-ID` header, else `"ua:" + hex(sha256(User-Agent + " " + host of RemoteAddr))[:16]`. Name: `X-Device-Name` header, else the User-Agent. Skips `OPTIONS` and `/healthz`. Writes at most once per key per minute (in-memory `sync.Map` of last write: `// ponytail: per-process throttle; a restart just writes once more`), in a goroutine so a slow DB never delays the request. Nil `s.Store` → pass-through.
- Route: `GET /devices/seen` → `{"devices":[SeenDevice...]}`. (`POST /devices` and `DELETE /devices/{token}` stay the push-token endpoints.)

- [ ] **Step 1: Write failing tests:** store: `TestTouchDeviceKeepsFirstSeen` (touch twice with later time → `FirstSeen` unchanged, `LastSeen` updated, name updated); server: `TestRecordDeviceByHeader` (request with `X-Device-ID: ipad-1`, `X-Device-Name: Ryan's iPad` through `NewRouter` with auth → `/devices/seen` lists it), `TestRecordDeviceFallbackUA` (no header, UA `KOReader/2024` → one device named `KOReader/2024`), `TestRecordDeviceUnauthenticatedIgnored` (wrong password → 401 and no device), `TestRecordDeviceThrottled` (10 requests in a row → one DB write; check via a counter seam or `LastSeen` unchanged).
- [ ] **Step 2: Run** `go test ./store ./server -run 'Device' -v`. Expected: FAIL.
- [ ] **Step 3: Implement** the schema, store methods, middleware, handler and `RouteRegistry` row.
- [ ] **Step 4: Run** `go test ./...`. Expected: PASS, existing `devices_test.go` unchanged.
- [ ] **Step 5: Commit** `server: record devices with last seen; GET /devices/seen`

### Task 11: Issue search, and capabilities in /healthz

**Files:**
- Create: `store/search.go`, `store/search_test.go`, `server/search.go`, `server/search_test.go`
- Modify: `server/router.go` (replace the `// {"GET /search", ...} // TODO` line ~93), `server/routes.go`, `server/healthz.go`, `server/healthz_test.go`

**Interfaces:**
- `type IssueHit struct { ID, SeriesID, SeriesName, Number, Filename, Title string }` (JSON `id, series_id, series_name, number, filename, title`). `func (s *Store) SearchIssues(q string, limit int) ([]IssueHit, error)`: split `q` into lowercase words; every word must appear (`LIKE '%' || ? || '%'`, with `%`, `_` and `\` escaped and `ESCAPE '\'`) in `lower(series.name || ' ' || issues.number || ' ' || issues.filename || ' ' || coalesce(issue_enrichment.title,''))`. Order by series name, then `issues.position`. No words → empty, nil.
- Route: `GET /search?q=..&limit=20` (default 20, max 100) → `{"series":[{"id","name","publisher","year","cover_url"}],"issues":[{...IssueHit,"cover_url"}]}`. Series come from the existing `opdsFilterSeries` (trimmed to `limit`), `cover_url` is `/library/{id}/cover` for series and `/comics/{id}/cover` for issues. Both arrays are `[]`, never null.
- `/healthz` capabilities line becomes `capabilities: nested_series, sources, multi_root, admin_api, events, page_manifest, page_thumbnails, devices_seen, search`.

- [ ] **Step 1: Write failing tests:** store: `TestSearchIssuesAllWords` ("saga 12" finds `Saga #12`, not `Saga #11` or `Batman #12`); `TestSearchIssuesByTitle` (enrichment title "The Long Halloween" found by "halloween"); `TestSearchIssuesEscapesWildcards` (`"%"` and `"_"` match only literal characters); `TestSearchIssuesLimit`. server: `TestSearchHandlerShape` (both keys present; empty `q` → `{"series":[],"issues":[]}`); healthz: update the existing capabilities assertion to the new line.
- [ ] **Step 2: Run** `go test ./store ./server -run 'Search|Healthz' -v`. Expected: FAIL.
- [ ] **Step 3: Implement** store search, handler, route + `RouteRegistry` row, healthz line.
- [ ] **Step 4: Run** `go test -race ./...` and `go vet ./...`. Expected: PASS.
- [ ] **Step 5: Commit** `server: issue search at /search; advertise new capabilities in /healthz`
