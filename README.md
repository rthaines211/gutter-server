# LCS: Local Comic Server

A self-hosted comic library server (Go + SQLite) for the
[SpinRack](https://github.com/rthaines211/spinrack) iPad/iPhone reader. It was
called Gutter Server until December 2026, and this repository was
gutter-server. The Docker image (`ghcr.io/rthaines211/gutter-server`), the
Homebrew formula, the binary and the `GUTTER_*` settings keep that name, so
existing installs need no changes.
It scans a
comics folder laid out as one folder per series, CBZ/CBR files inside
(`<comics>/<Series>/*.cbz`), serves pages and covers, and syncs reading
progress. Loose files at the top level, deeper subfolders and PDFs are skipped.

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
