# MusicLibDoc

A lyric health-check, matching, repair and embedding tool for local music libraries on fnOS / NAS.

[![CI](https://github.com/fanyan1026/MusicLibDoc/actions/workflows/ci.yml/badge.svg)](https://github.com/fanyan1026/MusicLibDoc/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/fanyan1026/MusicLibDoc)](https://github.com/fanyan1026/MusicLibDoc/releases)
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
- Single Go binary; no Python runtime required on the NAS.
- Built-in administrator must change the initial password after first login.

## Install

Download `MusicLibDoc-<version>-amd64.fpk` for x86 or `MusicLibDoc-<version>-arm64.fpk` for ARM64 from [Releases](https://github.com/fanyan1026/MusicLibDoc/releases), then install it from the fnOS App Center via **Manual Install**.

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
python3 tools/build_web.py --check
python3 tools/check_hardcode.py
python3 tools/check_i18n.py
python3 tools/check_docs.py
python3 tools/check_coverage.py coverage.out   # per-package coverage ratchet
go build -trimpath -o build/MusicLibDoc ./cmd/musiclibdoc
python3 tools/build_fpk.py
```

Frontend sources live in `cmd/musiclibdoc/web-src/NN-*.js` and are concatenated into `web/app.js` plus `web/i18n.js`. After editing `web-src`, run `python3 tools/build_web.py` to regenerate the embedded assets; `--check` only verifies they are in sync.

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
