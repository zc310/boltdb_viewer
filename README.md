# BoltDB Viewer

[![Listed on Awesome MyGo](https://awesomemygo.dev/badge.svg)](https://awesomemygo.dev/apps/boltdb-viewer)

A [bolt database](https://github.com/etcd-io/bbolt) viewer built with Go and [MyGo](https://github.com/egoist/mygo)'s native UI.

![BoltDB Viewer screenshot](https://github.com/zc310/boltdb_viewer/releases/download/v2.0.0/Screenshot.From.2026-12-01.15-49-55.png)

## Requirements

Go 1.27.3 or later. Desktop and mobile platform requirements are documented by
[MyGo](https://github.com/egoist/mygo).

## Run

```sh
go run .
go run . /path/to/database.db
```

Use **Open** to choose a file, or **Sample** to create a temporary example.
On narrow screens, toolbar actions that do not fit move into the overflow menu
at the end of the toolbar.

## Browse

- Expand a bucket to load its children and select a key to inspect it.
- **Copy** copies the value, the key, or the full path; right-click a tree row
  to copy its key or path.
- Values open in **Auto** mode: JSON objects and arrays use a read-only code
  editor with syntax highlighting and line numbers, and PNG, JPEG and GIF
  values show a thumbnail preview. Base64, raw text, hex and explicit JSON
  modes are also available, and **Pretty** pretty-prints JSON; invalid JSON
  falls back to the raw bytes. Text previews are limited to 4 KiB to keep
  rendering responsive; images are read whole up to 32 MiB and scaled to
  2048 px. **Export value** saves the complete value.
- Search finds key names by prefix across nested buckets. Results are limited
  to 500. Bucket listings are limited to 2,000 entries.
- **All keys** displays keys across buckets, 200 per page.
- On narrow screens, selecting an item opens its detail page; use **Back** to
  return to the tree.

## Editing and export

Files open read-only. Turn on **Allow edits** to reopen a file for writing.
Select a key or bucket and choose **Delete**; deleting a bucket deletes all of
its contents. Deletion requires confirmation and cannot be undone.

**Export database** writes a consistent snapshot of the current database.
On Android and iOS, the file picker gives the app a temporary copy of the
selected file. Edits affect that copy: export the database to save them.

## Tests

```sh
go test ./...
go test -race ./...
```

On a newly pushed tag, GitHub Actions runs tests and builds downloadable archives for Linux, Windows
and macOS on amd64 and arm64. Linux builds also include DEB and RPM packages,
Windows builds include per-user installers, and macOS builds include DMG images.
After all builds pass, the workflow creates a GitHub Release with the packages
and SHA-256 checksums. Packages are also available as workflow artifacts.
Windows installers are unsigned; macOS
applications are ad-hoc signed, without Apple notarization.
For tags in `v1.2.3` or `1.2.3` form, installer versions use the tag; other
tags use `0.0.<workflow run number>`.
