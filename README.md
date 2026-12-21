# LCS: Local Comic Server

**Your comics, your server, every screen you read on.** LCS is a free,
open-source comic server you run yourself. Point it at your comics folder and
read on iPad and iPhone with SpinRack, or in any OPDS reader.

<p>
  <a href="https://apps.apple.com/us/app/spinrack-comic-reader/id6831270255"><img alt="Get SpinRack for iPad and iPhone on the App Store" src="https://img.shields.io/badge/SpinRack-iPad%20%26%20iPhone-0A84FF?logo=apple&logoColor=white&style=for-the-badge"></a>
  <a href="LICENSE"><img alt="License: AGPL-3.0" src="https://img.shields.io/badge/license-AGPL--3.0-2E7D32?style=for-the-badge"></a>
</p>

![SpinRack on iPad, showing the comic you are reading](docs/images/spinrack-reading.jpg)

A self-hosted comic library server (Go + SQLite) for the
[SpinRack](https://github.com/rthaines211/gutter) iPad/iPhone reader. It was
called Gutter Server until December 2026; the repository, the Docker image
(`ghcr.io/rthaines211/gutter-server`), the Homebrew formula, the binary and
the `GUTTER_*` settings keep that name, so existing installs need no changes.
It scans a
comics folder laid out as one folder per series, CBZ/CBR files inside
(`<comics>/<Series>/*.cbz`), serves pages and covers, and syncs reading
progress. Loose files at the top level, deeper subfolders and PDFs are skipped.

## What LCS does

| | |
|---|---|
| **Serves your library** | Scans one folder per series with CBZ/CBR files inside, then serves pages and covers to your readers. It rescans every 30 minutes, or whenever you ask. |
| **Leaves your files alone** | The library is mounted read-only. Writing ComicInfo.xml back into your files is off unless you turn it on. |
| **Knows your comics** | Reads ComicInfo.xml from your files. Matching and enrichment work from your own ComicVine dump, with Metron, GCD and a ComicVine API key as extras. |
| **Keeps your place** | Reading progress syncs between SpinRack and KOReader, in both directions. SpinRack also syncs bookmarks. |
| **Speaks OPDS** | An OPDS 1.2 catalog with search, downloads and OPDS-PSE page streaming. |
| **Has an admin console** | `/_admin/` for folders, scans, metadata matching and logs. |
| **Is easy to share** | The status page has an App Store link and a QR code, so anyone you share the server with can get the reader. |
| **Runs light** | One Go binary with SQLite, in one Docker container. Reach it from outside your home with [Tailscale or a reverse proxy](docs/REMOTE-ACCESS.md). |

## Readers that work with LCS

| Reader | Runs on | What you get |
|---|---|---|
| [SpinRack](https://apps.apple.com/us/app/spinrack-comic-reader/id6831270255) | iPad, iPhone | The full library, progress and bookmark sync, collections and metadata editing. Reading and sync are free; Pro is one purchase. |
| [KOReader](https://koreader.rocks) | E-readers, Android and more | Browse, stream or download through OPDS, plus progress sync with SpinRack. |
| Panels, Chunky | iPad | Browse and stream pages through OPDS. |
| Other OPDS 1.2 readers | Anywhere | Browse, search and download. |

Setup for each is in [OPDS and KOReader sync](docs/OPDS-KOREADER.md).

## Quick start

1. Download [`compose.yaml`](compose.yaml).
2. Edit it: point the comics path (`/path/to/your/comics`) at the folder that
   holds one folder per series, with CBZ/CBR files inside, and set `GUTTER_PASSWORD`
   (the server refuses to start with the placeholder `change-me`).
3. Start it:

   ```sh
   docker compose up -d
   ```

4. Open `http://<host>:8081`. Sign in with any username and your password. The
   first scan of an empty library starts on its own, and this page shows its
   progress. The admin console is at `/_admin/`.
5. In SpinRack, add the server address (`http://<host>:8081`) and enter the
   password when asked.

Your library is mounted read-only, so LCS never changes your files.

## Docs

- [Configuration reference](docs/CONFIG.md)
- [Remote access](docs/REMOTE-ACCESS.md)
- [OPDS and KOReader sync](docs/OPDS-KOREADER.md)
- [Changelog and upgrade notes](CHANGELOG.md)

## License

[GNU AGPL-3.0](LICENSE).
