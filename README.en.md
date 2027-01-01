# MusicLibDoc

Lyrics and tag cleanup for a local music library on fnOS / NAS. Every file stays on your own device.

[![CI](https://github.com/fanyan1026/MusicLibDoc/actions/workflows/ci.yml/badge.svg)](https://github.com/fanyan1026/MusicLibDoc/actions/workflows/ci.yml)
[![License](https://img.shields.io/github/license/fanyan1026/MusicLibDoc)](LICENSE)

> Third-party community project, not affiliated with fnOS. Platform APIs may change; always verify matched lyrics by listening.

## What it does

- **Scan first**: check FLAC / MP3 / M4A / OGG / WAV / APE / WMA / DSF / DFF, pair same-name `.lrc`, and list missing lyrics, mojibake, missing or broken timelines, tag mismatches and wrong lyrics; export a CSV.
- **Then fix lyrics**: search LRCLIB, NetEase Cloud Music, QQ Music, Kuwo and Kugou, score by title / artist / album / duration, fill the missing, replace the wrong, repair encoding, and normalize Traditional/Simplified and bilingual lyrics.
- **Write in place**: pre-checks before writing, a single `LYRICS` field, read-back verification, and automatic restore on failure.
- **Tags and organizing**: album / artist views, batch tag and cover edits, automatic organizing; low-confidence matches go to Review, and Recent intake lets you fix paths, ingest a whole album or undo a confirmation.
- **Region classification**: group artists by country code and a built-in list (Chinese / Japanese-Korean / Western / Other), with manual overrides.
- **Lossless check**: full-track segment analysis, plus a spectrogram and an average curve.
- **Clear permissions**: fnOS admins can write, regular users are read-only; writes are logged without cookies or passwords.
- **Light to run**: one Go binary, no Python needed, installs as an fnOS app or runs standalone; first login forces a password change.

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
go test ./cmd/... ./internal/... -coverprofile=coverage.out
go vet ./cmd/... ./internal/...
cd webapp && npm ci && npm run build    # writes cmd/musiclibdoc/web/dist
python3 tools/check_hardcode.py
python3 tools/check_docs.py
python3 tools/check_coverage.py coverage.out --targets --strict   # per-package coverage ratchet
go build -trimpath -o build/MusicLibDoc ./cmd/musiclibdoc
python3 tools/build_fpk.py --arch all --build
```

The UI is a single React + Vite project in `webapp/src`; `npm run build` emits `cmd/musiclibdoc/web/dist` (single-entry SPA: one `index.html` shell plus hashed assets; `/login.html` serves the same `index.html` and the front end renders sign-in or the main UI by path). Dictionaries live under `webapp/src/i18n/` and are bundled by Vite; the output is embedded into the binary via `go:embed`.

The FPK is written to `dist/MusicLibDoc-<version>-amd64.fpk` (x86_64) or `dist/MusicLibDoc-<version>-arm64.fpk` (ARM64).

## Documentation

- [Install and upgrade (Chinese)](docs/INSTALL.md)
- [Configuration (Chinese)](docs/CONFIGURATION.md)
- [Development (Chinese)](docs/DEVELOPMENT.md)
- [Architecture (Chinese)](docs/ARCHITECTURE.md)
- [Modules and gates (Chinese)](docs/MODULES.md)
- [Refactoring status and verification baseline (Chinese)](docs/REFACTORING.md)
- [App services and HTTP dependencies (Chinese)](docs/APP_API.md)
- [Track ownership (Chinese)](docs/TRACK_OWNERSHIP.md)
- [Track codec contract (Chinese)](docs/TRACK_CODEC_CONTRACT.md)
- [Architecture decision records (Chinese)](docs/adr/)
- [Internationalization (Chinese)](docs/I18N.md)

## Security

Do not expose the service directly to the public internet. Cookies are stored only in the local data directory. Report vulnerabilities privately as described in [SECURITY.md](SECURITY.md).

## License

[MIT](LICENSE) © 2026 fanyan1026
