# Upload storage protection

PixelHop pauses new uploads with HTTP **507** and `Retry-After: 60` if its data filesystem or system temporary filesystem is low on space or cannot be measured. This applies to normal uploads, URL imports, legacy ShareX, share-target uploads, avatars, AI upload tools and every phase of chunk uploads. Existing downloads and deletion remain available.

The default free-space reserve is the greater of **1024 MiB** and **5%** of filesystem capacity. Set `PIXELHOP_MIN_FREE_MB` and `PIXELHOP_MIN_FREE_PERCENT` to positive values to tune it; nonpositive values use the defaults. Admission also budgets three times the incoming data for temporary/processed copies. The free space is looked at when an upload begins, again every 4 MB while it arrives, and once more before the file is stored, so uploads that run side by side cannot fill the disk together. It is a capacity guard, not a filesystem quota: other services and background workers can consume space concurrently.

`GET /api/v1/upload-status` returns availability without caching. Upload pages display a warning and disable file selection while unavailable, checking again every 30 seconds. API checks remain authoritative for drag/drop and direct clients. Uploads resume automatically when capacity returns; no service restart is required. S3 installations still check the local data/temp filesystems used for SQLite and processing; this guard does not measure a remote bucket's capacity.

For recovery, inspect disk usage, remove expired/unwanted media through existing tools, check janitor operation or expand storage. Do not remove live SQLite/WAL files. The application does not delete active user content automatically just because the disk is low.

## Uploads in pieces

Videos and PDFs arrive in pieces of 8 MB. Until the upload is finished its bytes are in `uploads/<id>` in the data folder, next to `<id>.json` with the name, size and owner. Both stay there across a restart, so the client can go on: a piece with the wrong offset is answered with **409** and `received`, the position to continue from.

When the last step (`finish`) fails with **500** or **503** the pieces are kept, and `finish` can be called again. They are also kept when the account's storage is full, so there is time to make room. A file that is refused for what it is, such as a type PixelHop does not take, is deleted at once. An upload that got no new piece for 6 hours is removed.
