# Changelog

## Unreleased

### New

- **Let an AI app suggest what to read next.** `-mcp` starts LCS as a
  helper that answers an AI app (such as Claude) over standard input and
  output, using your reading history from another LCS server. It changes
  only two things, each behind its own switch in the LCS Mac app: it can
  add a series to a queue, and save a match for a series that needs one.
  Saving a match rewrites the series' files if that server writes metadata
  into files. It ends when the app closes it. It needs no config file, database or port.
  The LCS Mac app starts it and sets `LCS_READING_URL` (the server's
  address) and `LCS_READING_PASSWORD` itself; you only set them to run it by
  hand.
- **Start with some comics folders offline.** `-offline <path>` (repeat for
  each folder, alongside `-bookmark`) names a folder whose drive or share is
  away. The server starts and scans the other folders, and keeps the offline
  folder's series, matches and reading progress. Its pages answer 404 until
  the server is started without the flag for that folder.

### Fixed

- Picking a match in Review saves that match or nothing. The server could
  confirm another series than the one picked, or a Grand Comics Database
  series that has none of the issues.
- A scan no longer removes the series of a share that unmounted while the
  server was running and left an empty folder behind. A drive plugged back in
  is recognized by the series on it and scans as normal.

### Renamed

- **Gutter Server is now LCS: Local Comic Server.** The status page, the
  admin console, the OPDS catalog title, the browser sign-in prompt and the
  docs say LCS. Nothing you set up changes: the Docker image
  (`ghcr.io/rthaines211/gutter-server`), the Homebrew formula
  (`gutter-server`), the binary, `config.yaml`, the database file and every
  `GUTTER_*` variable keep their names. A browser may ask for the password
  once, because the sign-in prompt's name changed. KOReader now shows
  progress from the app as coming from "SpinRack".

## v0.2.0

Upgrading from v0.1.0 needs no config changes. See [Upgrading](#upgrading-from-v010) below.

### New

- **OPDS catalog** at `/opds/`, with OPDS-PSE page streaming. KOReader,
  Panels, Chunky and other OPDS readers can browse, search, download and
  stream your library with your Gutter password. (#2)
- **KOReader sync server** at `/kosync`. Point KOReader's progress sync at it
  and your place carries between KOReader and the Gutter app, in both
  directions. Setup: [docs/OPDS-KOREADER.md](docs/OPDS-KOREADER.md). (#2)
- **Get the app** block on the status page (`GET /`): an App Store link and a
  QR code, so people you share the server with can find the reader. (#6)
- **Reading orders you make yourself**: `PUT /arcs/{id}` and
  `DELETE /arcs/{id}` save your own reading orders, which reach the app
  through `/sync` like imported story arcs. Imported arcs can't be changed
  this way (409). (#8)

### Fixed

- **Bookmarks now save.** v0.1.0 rejected the app's bookmark payload, so
  bookmarks were never stored and progress saves failed while a bookmark was
  set on that issue. (#5)
- **Pages show in the right order.** Pages inside a CBZ/CBR were served in
  raw byte order, so `page10.jpg` came before `page2.jpg`. They now follow
  natural, case-insensitive order, the same rule the app uses for files it
  imports. Your reading progress, bookmarks and chapter marks move with the
  pages, so nobody loses their place (see below). (#7)

## Upgrading from v0.1.0

1. Back up `/data` (`./data` next to your `compose.yaml`). Either stop the
   container and copy the folder, or snapshot it while it runs:

   ```sh
   VOLUME=$PWD/data scripts/gutter-db-backup.sh
   ```

2. Pull and restart:

   ```sh
   docker compose pull && docker compose up -d
   ```

   The compose file uses `latest`. To pin this release instead, set the
   image to `ghcr.io/rthaines211/gutter-server:0.2.0`.

3. Check the version on the status page (`http://<host>:8081`) reads
   0.2.0.

### What happens on the first start

- **A one-time page-order pass runs in the background.** It only opens
  comics that have saved progress, bookmarks or chapter marks, reads their
  page names (not the images), and moves each saved page number to that
  page's new position. Comics that were already in the right order are left
  alone, and finished comics stay finished. The log shows
  `page order: remapped N comics` when it's done. If your library folder
  isn't mounted or a file can't be read, it logs that and tries again on the
  next start.
- **CBR files that were already unpacked are unpacked again** the next time
  they're opened, so their pages use the new order. The first open of each
  CBR after the upgrade is a little slower.
- **New tables for KOReader sync** are created the first time KOReader
  connects. Nothing to do if you don't use it.

### Comics downloaded to the app

Only comics whose page files were named out of order are affected (in one
4,700-issue library, 17 were). If you downloaded one of those to your iPad or
iPhone before upgrading, its pages stay in the old order on the device while
your saved page moves to the new order. Delete the download and download it
again.

### Going back to v0.1.0

Set the image to `ghcr.io/rthaines211/gutter-server:0.1.0` and restore the
`/data` backup from step 1. Running v0.1.0 on a database that v0.2.0 has
already opened puts saved pages back on the old order for the affected
comics, so restore the backup rather than just switching the image.

## v0.1.0

First public release: Docker image on GHCR, password auth, compose file,
first-run library scan.
