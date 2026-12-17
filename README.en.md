# MusicLibDoc

A lyric health-check, matching, repair and embedding tool for local music libraries on fnOS / NAS.

[![CI](https://github.com/fanyan1026/MusicLibDoc/actions/workflows/ci.yml/badge.svg)](https://github.com/fanyan1026/MusicLibDoc/actions/workflows/ci.yml)
[![License](https://img.shields.io/github/license/fanyan1026/MusicLibDoc)](LICENSE)

> Third-party community project, not affiliated with fnOS. Platform APIs may change; always verify matched lyrics by listening.

## Features

- Scan FLAC / MP3 / M4A / OGG / WAV / APE / WMA / DSF / DFF files, pair same-name `.lrc` lyrics, and detect missing lyrics, encoding issues, missing or broken timelines, tag mismatches and mismatched lyrics; export a CSV report.
- Match lyrics from LRCLIB, NetEase Cloud Music and QQ Music using title / artist / album / duration scoring.
- Repair missing or mismatched lyrics, fix encoding and title prefixes, convert between Simplified and Traditional Chinese, and merge bilingual lyrics.
- Embed lyrics with pre-write checks, keeping a single `LYRICS` field and preserving lyricist fields.
- Album and artist views, issue lists, batch matching, batch repair, batch tag and cover editing, automatic organization and a background job queue.
- **Review** queue for low-confidence or version-different album matches.
- **Recent intake** workbench for automatically or manually ingested tracks: review pending / confirmed items separately, edit target paths and tags, ingest a whole album, batch-edit tags, undo a confirmation; confirmed records are archived after 30 days.
- **Region classification** by country code and a built-in artist list, grouping artists into Chinese / Japanese-Korean / Western / Other; category folder names and country codes are configurable, and the region assignment table supports manual overrides.
- Retry only failed items after repair, download or album-matching jobs, without reprocessing successful tracks.
- **Write transaction**: stage a copy beside the file, write, read back and verify, and restore automatically on failure; the staged copy is removed after a successful check, so no long-term backup batches are kept.
- Append-only **operation audit** at `data/audit.jsonl`, viewable in Settings, without request bodies, cookies or passwords.
- **Bilingual UI**: switch between Simplified Chinese and English in Settings; page copy, task details, error messages and repair notes all share one translation table.
- **Skins & appearance**: built-in light and dark skins with follow-system switching, five accent color presets plus a custom color picker, and adjustable opacity (30%–100%) that enables an Apple-style frosted glass effect below 100%; also applies to the login page.
- **Lossless detection**: full-track five-segment analysis for fake-lossless detection with forced re-check, plus a spectrum dialog with spectrogram, average curve, reference lines and single-frame view.
- Single Go binary; no Python runtime required on the NAS.
- Built-in administrator must change the initial password after first login.

## Install

Install **乐库医生 (MusicLibDoc)** directly from the fnOS App Center. This project is listed on the fnOS App Center; GitHub hosts source code and issue tracking only, and no FPK packages are distributed through GitHub Releases.

For direct binary usage:

```bash
chmod +x MusicLibDoc-linux-amd64
./MusicLibDoc-linux-amd64 --data-dir ./data --port 8899 --serve
```

Open `http://127.0.0.1:8899` and complete the first-run setup.

## Build

```bash
go test ./... -coverprofile=coverage.out
go vet ./...
cd webapp && npm ci && npm run build    # writes cmd/musiclibdoc/web/dist
python3 tools/check_hardcode.py
python3 tools/check_docs.py
python3 tools/check_coverage.py coverage.out   # per-package coverage ratchet
go build -trimpath -o build/MusicLibDoc ./cmd/musiclibdoc
python3 tools/build_fpk.py
```

The UI is a single React + Vite project in `webapp/src`; `npm run build` emits `cmd/musiclibdoc/web/dist` (single-entry SPA: one `index.html` shell plus hashed assets; `/login.html` serves the same `index.html` and the front end renders sign-in or the main UI by path), which is embedded into the binary via `go:embed`. The old `web-src` segment scripts, `web/native/`, `web/index.html`, `web/style.css`, `web/login.html` and `tools/build_web.py` have been removed. The former standalone `web/i18n.js` has also been folded into the React front end: dictionaries live under `webapp/src/i18n/` and are bundled by Vite.

The FPK is written to `dist/MusicLibDoc-<version>-amd64.fpk` (x86_64) or `dist/MusicLibDoc-<version>-arm64.fpk` (ARM64).

## Documentation

- [Install and upgrade (Chinese)](docs/INSTALL.md)
- [Configuration (Chinese)](docs/CONFIGURATION.md)
- [Development (Chinese)](docs/DEVELOPMENT.md)
- [Architecture (Chinese)](docs/ARCHITECTURE.md)
- [Internationalization (Chinese)](docs/I18N.md)

## Security

Do not expose the service directly to the public internet. Cookies are stored only in the local data directory. Report vulnerabilities privately as described in [SECURITY.md](SECURITY.md).

## License

[MIT](LICENSE) © 2026 fanyan1026
