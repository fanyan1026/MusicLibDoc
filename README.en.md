# MusicLibDoc

A lyric health-check, matching, repair and embedding tool for local music libraries on fnOS / NAS.

[![CI](https://github.com/fanyan1026/MusicLibDoc/actions/workflows/ci.yml/badge.svg)](https://github.com/fanyan1026/MusicLibDoc/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/fanyan1026/MusicLibDoc)](https://github.com/fanyan1026/MusicLibDoc/releases)
[![License](https://img.shields.io/github/license/fanyan1026/MusicLibDoc)](LICENSE)

> Third-party community project, not affiliated with fnOS. Platform APIs may change; always verify matched lyrics by listening.

## Features

- Scan local audio files and pair same-name `.lrc` files.
- Detect missing lyrics, encoding issues, missing timelines, timeline errors, tag mismatches and mismatched lyrics.
- Match from LRCLIB, NetEase Cloud Music and QQ Music with title / artist / album / duration scoring.
- Repair, convert between Simplified and Traditional Chinese, merge bilingual lyrics, and embed lyrics into audio tags.
- Album and artist views, batch operations, background job queue and automatic backups.
- A dedicated **Review** queue for low-confidence or version-different album matches.
- Retry only failed items after repair, download or album-matching jobs, without reprocessing successful tracks.
- **Backup center** in Settings: browse backup batches, restore a single file, or roll back a whole batch; the current file is backed up again before restore.
- Append-only **operation audit** at `data/audit.jsonl`, viewable in Settings, without request bodies, cookies or passwords.
- Single Go binary; no Python runtime required on the NAS.

## Install

Download `MusicLibDoc-<version>.fpk` from [Releases](https://github.com/fanyan1026/MusicLibDoc/releases), then install it from the fnOS App Center via **Manual Install**.

For direct binary usage:

```bash
chmod +x MusicLibDoc-linux-amd64
./MusicLibDoc-linux-amd64 --data-dir ./data --port 8899 --serve
```

Open `http://127.0.0.1:8899` and complete the first-run setup.

## Build

```bash
go test ./...
go vet ./...
go build -trimpath -o build/MusicLibDoc ./cmd/musiclibdoc
python3 tools/build_fpk.py
```

The FPK is written to `dist/MusicLibDoc-<version>-amd64.fpk` (x86_64) or `dist/MusicLibDoc-<version>-arm64.fpk` (ARM64).

## Documentation

- [Install and upgrade (Chinese)](docs/INSTALL.md)
- [Configuration (Chinese)](docs/CONFIGURATION.md)
- [Development (Chinese)](docs/DEVELOPMENT.md)

## Security

Do not expose the service directly to the public internet. Cookies are stored only in the local data directory. Report vulnerabilities privately as described in [SECURITY.md](SECURITY.md).

## License

[MIT](LICENSE) © 2026 fanyan1026
