# bcdl – Bandcamp collection downloader

CLI tool that downloads all tracks from all albums in a Bandcamp user’s **collection**. It uses the same flow as the site: resolve the user’s collection via Bandcamp’s fan/collection APIs, then for each album fetches the album page, parses the embedded track data (e.g. `TralbumData` / `trackinfo`), and downloads each track’s stream URL (e.g. `mp3-128`).

## Usage

```bash
bcdl -user <username> [-dir <directory>]
```

- **`-user`** – Bandcamp username (e.g. `andyh2` for https://bandcamp.com/andyh2).
- **`-dir`** – Directory to save files (default: `downloads`). Files are written under `downloads/<Artist>/<Album>/<NN> <Title>.mp3`.

## Examples

```bash
# Download andyh2’s collection into ./downloads
bcdl -user andyh2

# Use a custom directory
bcdl -user andyh2 -dir "C:\Music\bandcamp"
```

## How it works

1. **Collection** – Fetches `https://bandcamp.com/<username>`, reads the `data-blob` in `#pagedata` to get `fan_id` (and token), then calls `POST https://bandcamp.com/api/fancollection/1/collection_items` to get all collection items (album URLs, titles, artist names).
2. **Albums** – For each album URL (e.g. `https://vinylwilliams.bandcamp.com/album/azure`), fetches the album page HTML.
3. **Tracks** – Parses the page for embedded track data (`data-tralbum`, `trackinfo` array, or `TralbumData` object) and reads each track’s stream URL (e.g. `file["mp3-128"]`).
4. **Download** – Downloads each track with a browser-like `User-Agent` and `Referer` (album origin) into `dir/<Artist>/<Album>/<NN> <Title>.mp3`. Skips files that already exist.

## Requirements

- **Go 1.21+** to build.
- Network access to `bandcamp.com` and the relevant artist subdomains (e.g. `*.bandcamp.com`), and to the stream host (e.g. `t4.bcbits.com`).

## Build

```bash
go build -o bcdl .
# or
go build -o bcdl.exe .
```

## Notes

- This uses the same **stream URLs** that the Bandcamp web player uses (e.g. 128 kbps MP3). For full-quality or purchased-only downloads you would need to be logged in (cookies) and use Bandcamp’s download endpoints; this tool does not implement that.
- Bandcamp’s HTML/APIs are unofficial and may change; if collection or album parsing breaks, the code may need to be updated (e.g. `pagedata`, `collection_items`, or `trackinfo` / `TralbumData` extraction).
