# How PixelHop works

One static Go binary and one SQLite file. This page is the map: what runs, what is stored where, and why it stays fast and steady under load.

```mermaid
flowchart LR
  B[Browser, ShareX, CLI] -->|upload| S[PixelHop HTTP server]
  S --> V{Checks}
  V -->|size, type, pixels, rate limit, blocked hash| P[Strip metadata, make thumbnail]
  P --> ST[(Storage: disk or S3)]
  P --> DB[(SQLite: images, albums, users)]
  S -->|video, PDF| Q[Background worker]
  Q --> ST
  V2[Visitor] -->|/i/id.jpg| CDN[CDN or browser cache]
  CDN -->|miss| S
  S -->|file under a fixed name| ST
  S -->|count view in memory| M[View counter]
  M -->|every 10 s, one transaction| DB
```

## What happens on upload

1. **Admission.** Size, type (by the file's own header, not its name), pixel count (a 1 MB PNG that decodes to 50 000 × 50 000 pixels is refused before it is decoded), per-address rate limit, free disk space, and the list of files that were taken down before (by SHA-256).
2. **Processing.** Location and camera data are removed from JPEG, PNG and WebP files by rewriting the container, so the compressed picture data is copied unchanged. The exception is a JPEG with an EXIF rotation: it is turned upright and saved again at quality 92. GIFs are stored as uploaded. A thumbnail and a dominant colour (the placeholder shown while the image loads) are made.
3. **Storage.** The file goes to disk or any S3-compatible bucket under a name that never changes. Browsers and CDNs may keep a copy of a public file but ask before using it (`Cache-Control: no-cache` with an ETag), so a file that is deleted, made private or taken down is gone at the next look and one that is still there costs a 304. With `S3_PUBLIC_URL` the bucket is read directly, and copies there live for a minute.
4. **Heavy work leaves the request.** Videos are stripped of metadata without re-encoding, by `ffmpeg` when it is installed and by `internal/video` when not. With `ffmpeg` a background worker then shrinks them one at a time, so a burst of videos cannot exhaust memory. PDFs are compressed with Ghostscript when `gs` is installed and keep their document properties; without it they are stored as uploaded. The link works at once.

## What happens on a view

- A direct file comes from the browser's or the CDN's own copy after a short check with the server (a 304 without the file), so a file that is seen often is sent once.
- Views are **counted in memory** and written together every ten seconds in one transaction, so a viral image costs one write per flush instead of three per visitor. A crash loses at most the last few seconds of counts.
- Referrers are stored by host name only, and no visitor profile is kept.

## Keeping it steady

| Risk | What PixelHop does |
|---|---|
| Out of memory on many uploads | Files wait on disk. The memory for a picture is worked out from its header and taken from a shared budget before it is decoded, for uploads, profile photos and sizes made by address alike. Who gets no room within 45 seconds is told to try again (503). Media jobs run in one background worker |
| One person holding up the rest | One member or address has at most 8 uploads running at a time, and a slow one holds nothing that others need |
| Decompression bombs | Pixel limit read from the header before decoding (`PIXELHOP_MAX_MEGAPIXELS`), and lower for files that need more memory per pixel, such as 16-bit PNG |
| Disk full | Uploads pause by themselves; files already online keep working |
| Maintenance or upgrade | `PIXELHOP_READ_ONLY=true` (or the control center) pauses uploads only |
| A key leaks | Keys can be limited to **Upload only**; they are stored hashed |
| Other sites eating bandwidth | Owners can refuse embedding on other websites; `Vary: Referer` keeps a CDN honest |
| Abuse | Report button; the queue, IP bans and takedowns (which also block the file's hash) run in the HOP control center through the signed `/hop/*` API |
| Monitoring | `/healthz`, Prometheus `/metrics`, `/status` page |

## Where things are

| Path | What |
|---|---|
| `cmd/pixelhop` | The binary: server, CLI uploader (`push`), admin commands |
| `internal/app` | HTTP handlers, upload pipeline, moderation, HOP App Protocol |
| `internal/db` | SQLite schema, migrations, queries, the view counter |
| `internal/imaging` | Metadata stripping, thumbnails |
| `internal/video` | Metadata stripping for videos when `ffmpeg` is not installed |
| `internal/storage` | Disk and S3 back ends |
| `web/templates`, `web/static`, `web/i18n` | Pages, scripts, the nine languages (embedded in the binary) |
| `tools/ai-server.py` | Optional server-side AI tools (background removal, upscale, …) |

## Running it

See the [README](../README.md#install) for the one-command installer, Docker and systemd. Put nginx or Caddy in front for HTTPS (`deploy/nginx.conf`), set `PIXELHOP_TRUSTED_PROXIES`, and, if you like, serve the files from a separate cookie-less host with `PIXELHOP_LINK_URL`.
