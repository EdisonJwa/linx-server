# linx-server

Self-hosted file and paste sharing: drop a file or a paste, get one link, set
an expiry, a deletion key or a password on it. A Go binary with the web
interface embedded, backed by the local filesystem or an S3-compatible bucket.

This is a maintained fork of [andreimarcu/linx-server](https://github.com/andreimarcu/linx-server),
where development is frozen. It keeps the API, the configuration and the
storage format of upstream, and replaces the interface and a large part of
the server around them. The differences are listed under
[Changes from upstream](#changes-from-upstream).

## Features

- A single-page interface for the browser (React, embedded in the binary), and
  the same pages as plain HTML for a client without JavaScript.
- Displays images, video, audio, PDF and Markdown, and code with syntax
  highlighting.
- Paste type detection: send `extension=auto` and the server names the file
  from its content.
- Per-file expiry, deletion key, access key (password) and random filenames.
- A text or a story file can be saved as a new paste from its own page.
- Uploads and deletions can require an API key.
- Torrent download of any file (web seeding).
- Local filesystem or S3-compatible storage.
- Built-in HTTPS with TLS 1.3 as the minimum and a post-quantum key exchange
  preferred; or plain HTTP, or FastCGI behind a proxy.
- Installable in a domain root or in a subdirectory.

## Getting started

### Docker

The release workflow publishes an image when a `v*` tag is pushed, to the
GitHub Container Registry as `ghcr.io/edisonjwa/linx-server` (a fork publishes
under its own `ghcr.io/<owner>/<repo>`, or wherever the `DOCKER_IMAGE`
repository variable points). Until a release is published, build it yourself:

```sh
docker build -t linx-server .
docker run --rm -p 8080:8080 \
  -v linx-files:/data/files -v linx-meta:/data/meta \
  linx-server -sitename=myLinx -siteurl=https://mylinx.example.org/
```

The image listens on `0.0.0.0:8080` and keeps files under `/data/files` and
metadata under `/data/meta`. Every argument after the image name is a
command-line flag; pass `-config /data/linx-server.conf` (with the file
mounted) to configure it from a file instead. A compose file:

```yaml
services:
  linx-server:
    image: ghcr.io/edisonjwa/linx-server:latest
    command: -config /data/linx-server.conf
    volumes:
      - ./files:/data/files
      - ./meta:/data/meta
      - ./linx-server.conf:/data/linx-server.conf
    ports:
      - "8080:8080"
    restart: unless-stopped
```

The two data directories are bind-mounted here; the entrypoint takes care of
their ownership (below), so the host side needs no preparation.

The server runs as uid 65534 (`nobody`). Started as root, the image's
entrypoint gives `/data/files` and `/data/meta` to that uid and sets
`/data/meta` to 0700 before dropping the privilege, so a bind mount
(`./files:/data/files`) works without preparing the host directories. A
stack that sets `user:` to another uid runs the server directly as that
uid instead; make sure that uid owns the two directories. If the mode of
`/data/meta` cannot be narrowed from inside the container (a volume owned
by a different uid, a read-only mount), the server logs a warning and
keeps serving: set the mode to 0700 from the host, because the metadata
holds the deletion and access keys in plaintext.

### From source

Building needs Go; the module pins the 1.27 toolchain and downloads it when
the installed `go` command is older. The interface's build (`ui/dist`) is
part of the repository, so Go alone is enough; Node 26 is only needed after
a change under `ui/` (see [Development](#development)).

```sh
git clone https://github.com/EdisonJwa/linx-server.git
cd linx-server
go build -o linx-server .
./linx-server -sitename=myLinx -siteurl=https://mylinx.example.org/
```

`./linx-server -version` prints the build's version, commit and date.

## Configuration

Every setting is a command-line flag. A setting can also be written to a file
that is passed with `-config`; see
[linx-server.conf.example](linx-server.conf.example) for a commented one.

```ini
bind = 127.0.0.1:8080
sitename = myLinx
siteurl = https://mylinx.example.org/
maxsize = 4294967296
maxexpiry = 86400
```

Rules of the config file:

- One `key = value` per line. Keys are flag names; case and dashes do not
  matter (`force-random-filename`, `forceRandomFilename` and
  `forcerandomfilename` are the same setting).
- A flag given on the command line wins over the file.
- `#` and `;` start a comment, as does either after whitespace. Quote a value
  that itself contains them (a Content-Security-Policy, for example):
  `contentsecuritypolicy = "default-src 'self'; ..."`. Section headers such as
  `[main]` are accepted and ignored.
- An unknown key or an invalid value stops the server at start, with the file
  name and the line number.

A relative `-config` path is resolved against the executable's directory
unless it starts with `./` or is absolute.

### Options

Serving:

| Option | Description |
|--------|-------------|
| `bind = 127.0.0.1:8080` | What to bind to. |
| `sitename = myLinx` | The site name shown in the interface (default: taken from the request's Host header). |
| `siteurl = https://mylinx.example.org/` | The public address of the instance, with its path when it is served under a subdirectory. Set it when the instance is behind a proxy; links in the API responses are built from it. |
| `selifpath = selif` | The path files are served from directly: `<siteurl><selifpath><filename>`. One path segment. |
| `maxsize = 4294967296` | Maximum upload size in bytes (default 4 GiB). |
| `maxexpiry = 86400` | Maximum expiry in seconds (default 0: no limit). |
| `allowhotlink = false` | Serve files to pages on other sites (default: off). |
| `force-random-filename = true` | Give every upload a random name. |
| `nologs = true` | Do not log requests. |
| `addheader = "X-Name: value"` | Add a header to every response. May be repeated. |
| `custompagespath = custom_pages/` | A directory of `.md` files served as pages and listed in the navigation (`My_Page.md` becomes "My Page"). |
| `cleanup-every-minutes = 5` | How often a background pass removes expired files (default 0: an expired file is removed when it is requested). |

Headers:

| Option | Description |
|--------|-------------|
| `contentsecuritypolicy = "..."` | `Content-Security-Policy` for the site's pages. |
| `filecontentsecuritypolicy = "..."` | `Content-Security-Policy` for served files. |
| `refererpolicy = same-origin` | `Referrer-Policy` for the site's pages. |
| `filereferrerpolicy = same-origin` | `Referrer-Policy` for served files. |
| `xframeoptions = SAMEORIGIN` | `X-Frame-Options`. |

HTTPS and proxies:

| Option | Description |
|--------|-------------|
| `certfile = /path/to/cert.pem` | Certificate for the built-in HTTPS server. |
| `keyfile = /path/to/key.pem` | Key for the built-in HTTPS server. |
| `tlsminversion = 1.3` | Minimum TLS version: `1.3` (default) or `1.2`. |
| `tlspostquantum = prefer` | `prefer` (default): offer the post-quantum key exchange X25519MLKEM768 first, with X25519 and P-256 as fallbacks. `require`: refuse clients that cannot use it. |
| `realip = true` | Take the client address from `X-Real-IP` / `X-Forwarded-For` (only behind a proxy that sets them). |
| `fastcgi = true` | Serve through FastCGI instead of HTTP. |

Uploads and keys:

| Option | Description |
|--------|-------------|
| `authfile = /path/to/authfile` | Require an API key for uploads and deletions. See [API keys](#api-keys). |
| `basicauth = true` | With `authfile`, also accept the key as the password of HTTP Basic auth, so the browser can upload. |
| `remoteauthfile = /path/to/remoteauthfile` | Require a separate key for remote uploads. |
| `remoteuploads = true` | Enable remote uploads. The server fetches a URL and stores the result. |
| `remoteuploadsallowprivate = true` | Let remote uploads fetch loopback, private and link-local addresses. |
| `remoteuploadtimeout = 600` | Timeout in seconds for the fetch of a remote upload (0: no timeout). |
| `nodirectagents = true` | Do not serve files directly to `curl` and `wget`; they get the file's page instead. |
| `access-cookie-expiry = 0` | Lifetime of the access-key cookie in seconds (default 0: a session cookie). |

Storage:

| Option | Description |
|--------|-------------|
| `filespath = files/` | Local storage: where uploads are kept. |
| `metapath = meta/` | Local storage: where their metadata is kept. |
| `s3-endpoint = https://...` | S3 storage: endpoint. |
| `s3-region = us-east-1` | S3 storage: region. |
| `s3-bucket = mybucket` | S3 storage: the bucket. Setting it selects S3 storage. |
| `s3-force-path-style = true` | S3 storage: address the bucket as a path instead of a subdomain. |

## API

The complete documentation is also served at `/API/`. [`linx-client`](https://github.com/andreimarcu/linx-client)
and [`golinx`](https://github.com/mutantmonkey/golinx) use it; the request
format is unchanged from upstream.

### Upload a file

```sh
curl -T myphoto.jpg https://mylinx.example.org/upload/
https://mylinx.example.org/myphoto.jpg
```

`PUT /upload/` uses the name of the uploaded file; `PUT /upload/<name>` sets
it. The response body is the file's URL and a newline, or the metadata as
JSON when the request has `Accept: application/json`:

```json
{"url":"https://mylinx.example.org/myphoto.jpg","direct_url":"https://mylinx.example.org/selif/myphoto.jpg","filename":"myphoto.jpg","delete_key":"...","access_key":"","expiry":"0","size":"12345","mimetype":"image/jpeg","sha256sum":"..."}
```

Every value is a string, as in upstream. Optional request headers:

| Header | Effect |
|--------|--------|
| `Linx-Api-Key: <key>` | The API key, when `-authfile` is set. |
| `Linx-Delete-Key: <secret>` | Set the deletion key (generated when omitted; a chosen one needs at least 8 characters). To overwrite a file, send the key it was stored with. |
| `Linx-Access-Key: <secret>` | Protect the file with a password of at least 8 characters. |
| `Linx-Expiry: <seconds>` | Expire the file after this many seconds. |
| `Linx-Randomize: yes` | Give the file a random name. |

A request larger than `-maxsize` or an empty body is answered with `400`.

### Upload a paste

`POST /upload/` as a form:

| Field | Meaning |
|-------|---------|
| `content` | The text. Required. |
| `extension` | An explicit extension such as `md`; `auto` to detect the type from the text (JSON, HTML, XML, Markdown, YAML, CSV, a shell script, Go, and more; `txt` when nothing matches); omitted for `txt`. |
| `filename` | The name without its extension (random when omitted). |
| `expires` | Expiry in seconds. |
| `randomize` | `true` for a random name. |
| `access_key` | A password for the paste, at least 8 characters. |

```sh
curl -H "X-Requested-With: curl" -s -o /dev/null -w '%{redirect_url}\n' \
  --data-urlencode "content@notes.txt" -d "extension=auto" https://mylinx.example.org/upload/
https://mylinx.example.org/notes.md
```

The form may be `application/x-www-form-urlencoded` or
`multipart/form-data` (where the text is the `content` part). Text is
limited to 8 MiB or `-maxsize`, whichever is smaller. The answer is a `303`
redirect to the paste's page, or the metadata as JSON with
`Accept: application/json`.

A POST that carries neither an `Origin` nor a `Referer` header (as `curl`
does) is refused with `400` unless it sends `X-Requested-With`; see
[Requests from other sites](#requests-from-other-sites).

### Information about a file

```sh
curl -H "Accept: application/json" https://mylinx.example.org/myphoto.jpg
{"filename":"myphoto.jpg","direct_url":"...","expiry":"0","size":"12345","mimetype":"image/jpeg","sha256sum":"..."}
```

`GET` on a file's URL with `Accept: application/json` returns its metadata as
JSON: `filename`, `direct_url`, `expiry` (Unix time, `0` for never), `size`,
`mimetype` and `sha256sum`. The deletion key and the access key are not
included.

### Delete a file

```sh
curl -H "Linx-Delete-Key: <secret>" -X DELETE https://mylinx.example.org/myphoto.jpg
DELETED
```

A wrong or missing key gives `401`. An unknown file gives `404`.
With `Accept: application/json`, a key failure includes the `error` message
and a `code` of `api_key_required` or `invalid_delete_key`.

### Fetch a remote URL

With `-remoteuploads`, send a URL-encoded POST to `/upload/remote` with an
`X-Requested-With` header.

```sh
curl -H 'X-Requested-With: curl' \
  --data-urlencode 'url=https://example.org/a.jpg' \
  -d 'direct_url=yes' https://mylinx.example.org/upload/remote
```

The `url` field is required. The server takes the filename from its last path
segment. Optional fields include `expiry`, `randomize=yes` and `access_key`.
`Linx-Access-Key` and `Linx-Delete-Key` can also carry the file's credentials.
The response redirects to the file's page, or to the file itself with
`direct_url=yes`. With `Accept: application/json` it returns the metadata.

The compatibility `GET /upload?url=…` route accepts `Linx-Api-Key` and
`Linx-Remote-Key` when their corresponding key files are configured. Send
`X-Requested-With` for an instance with neither key file configured.
HTTP Basic applies to the POST when enabled. Both routes refuse passwords and
keys in the query string.

Only `http` and `https` URLs are fetched, with at most five redirects.
Loopback, private and link-local addresses are refused at dial time unless
`-remoteuploadsallowprivate` is set.

### Torrent

`GET /<filename>/torrent` returns a `.torrent` for the file, with the direct
URL as its web seed.

### Requests from other sites

The POST upload routes refuse cross-site browser requests using
`Sec-Fetch-Site`, `Origin` and `Referer`. The remote POST also requires
`X-Requested-With` on every request, so a page cannot start an upload just
by loading a resource. Scripts sending a regular upload POST without an
`Origin` or `Referer` can use `X-Requested-With` as well.

## API keys

With `-authfile`, every request other than `GET`, `HEAD`, `OPTIONS` and
`TRACE` needs an `Linx-Api-Key` header, as does `GET /upload?url=`. `GET /auth` answers
`302` for a valid key and `401` otherwise, which lets a browser store the
credentials of `-basicauth`. The home and paste pages redirect to `/API/`
unless `-basicauth` is set.

The auth file holds one key per line, hashed. Create lines with `linx-genkey`:

```sh
echo "mysecretkey" | linx-genkey
scrypt$<base64 salt>$<base64 hash>
```

The format is scrypt (N=16384, r=8, p=1) with a random 16-byte salt per key.
The upstream format (the bare base64 digest made with the fixed salt
`linx-server`) is still accepted, so an existing auth file keeps working; new
keys get the salted format.

The file is read once at start; restart the server to change it. Results are
cached in memory: a key that verified is remembered for 5 minutes, a key that
was refused for 30 seconds. At most four keys are checked at once (fewer on a
smaller machine); a request arriving beyond that waits up to 5 seconds and is
then refused.

## HTTPS

With `-certfile` and `-keyfile` the server speaks HTTPS itself. TLS 1.3 is the
minimum by default and the post-quantum key exchange X25519MLKEM768 (a hybrid
with X25519) is offered first, so a client that supports it gets a key
exchange that a store-now-decrypt-later adversary cannot break with a
quantum computer. `-tlspostquantum = require` drops the classical fallbacks
and refuses clients without it; `-tlsminversion = 1.2` admits TLS 1.2 clients,
none of which has a post-quantum key exchange.

This covers the connection only. Files, metadata and keys at rest are not
encrypted by linx-server; they are protected by the permissions of the
storage directory (the server creates `metapath` with mode `0700`) and, for a
single file, by its access key.

Behind a reverse proxy, leave `certfile` and `keyfile` unset and let the proxy
terminate TLS.

## Storage

| Backend | Notes | Options |
|---------|-------|---------|
| Local | The default. Uploads are counted and hashed while writing a temporary file. Publication pairs the complete content with its metadata. A pending publication can be recovered after restart, and protected uploads use private file permissions from the first write. | `filespath`, `metapath` |
| S3 | Any S3-compatible provider. An upload is spooled to a temporary local file and then sent to the bucket; every download is streamed through the linx instance. Metadata is stored with the object, as user metadata. | `s3-endpoint`, `s3-region`, `s3-bucket`, `s3-force-path-style` |

The S3 backend takes its credentials from the AWS default chain:
`AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY` and `AWS_SESSION_TOKEN`, a shared
credentials or config file, or the instance or pod role.

Expired files are removed when they are requested. With
`-cleanup-every-minutes` a background pass also removes them, and it removes
a file stored without its metadata once that file is an hour old (so an
upload in progress is never mistaken for an orphan). The `linx-cleanup` tool
in this repository does the same pass from cron or a timer.

## Deployment

linx-server can be installed in a domain root (`example.org/`) or in a
subdirectory (`example.org/mylinx/`); set `siteurl` accordingly.

### Behind a reverse proxy

```nginx
server {
    listen 443 ssl;
    server_name yourlinx.example.org;

    client_max_body_size 4096M;   # at least -maxsize
    proxy_request_buffering off;  # stream uploads instead of spooling them

    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    }
}
```

Run linx-server with `-realip` so that logs show the visitor's address.

### FastCGI

```nginx
location / {
    fastcgi_pass 127.0.0.1:8080;
    include fastcgi_params;
}
```

Run linx-server with `-fastcgi`.

### systemd

The example `linx-server.service` and `linx-cleanup/linx-cleanup.service`
units share `/var/lib/linx`, created by systemd for the `linx` account. If you
already store files under `/srv/linx` or another path, configure both units
with the existing paths or migrate the files and metadata together. The
cleanup timer runs after boot and hourly, with a catch-up run after downtime.

Over HTTP, the server stops gracefully on `SIGINT` and `SIGTERM`. It waits
up to 10 seconds for active requests to finish before exiting. Over FastCGI
it removes its Unix socket on the same signals.

## Changes from upstream

For anyone moving from `andreimarcu/linx-server`.

Interface and pages:

- The interface is a new single-page app (React, TypeScript, Vite). The
  pages it renders are also produced by the server as HTML, so uploading,
  reading a paste and unlocking a file work without JavaScript.
- The vendored `dropzone`, `clipboard` and `highlight.js` copies under
  `static/`, the pongo2 templates under `templates/` and the assets are
  replaced by the interface's build under `ui/dist`, embedded in the binary
  with `go:embed`. `go.rice` is no longer used and the `rice` tool is not
  needed to build.
- The interface's files are served from `/assets/` (the design kit, cached
  for an hour and revalidated) and `/app/` (the app's hashed build, cached
  for a year). `/static/**` and `/favicon.ico` are gone: the icon is
  `favicon.svg`, linked from every page.
- Every page carries Open Graph tags and a link-preview picture,
  `share.jpg` (a still of the home page; replace `ui/public/share.jpg` and
  rebuild to change it).
- The interface follows the system's light or dark theme. A control in the bar walks
  system → light → dark; the choice is kept in a cookie, the server writes it on the
  page before its first paint, and the no-JavaScript pages follow the system too.
- The front page is the application itself: the upload window on one screen, with the
  instance's name in the bar and its limit above the window. The introduction, the
  how-it-works section, the feature cards and the closing pitch of the old landing page are
  gone: an instance is a tool someone deploys, not a page selling one.
- The pages after the first end on their own content: the bar already carries the
  instance's links, so there is no second list at the foot and no rule above it.
- The HTML of every page is new. Scripts that read the pages' markup should
  use the JSON answers (`Accept: application/json`) or the API instead.
- The server's code outside the handlers is in packages of its own:
  `internal/config` (the settings, the flags and the config file),
  `internal/web` (the HTML shell and the page state), `internal/markdown`,
  `internal/pastetype`, `internal/remote` (the remote-fetch client and its
  address policy) and `internal/middleware` (CSP, the cross-site check,
  headers, request logs, the panic guard, the path guard and the real-IP
  rewrite). The handlers, the routes and the start-up code are in
  `internal/server`; the repository root holds only `main.go` (the
  `ui/dist` embed) and `version.go`.
- The page of a text or story file has a *Save a new copy* form (upstream's
  edit form, kept). A copy of a password-protected file starts protected:
  its password is written again, or the protection is turned off on purpose,
  so no copy loses it by oversight.
- A wide table in a Markdown file or a custom page scrolls inside the page
  instead of widening it.
- After a wrong access password the page says `Incorrect password. Try
  again.`; a script still gets `invalid access key` in the JSON answer.
- A delete key or an access password chosen at upload must be at least 8
  characters (the interface says so under the field). A file stored with a
  shorter one can still be opened, overwritten or deleted with it: the check
  applies to new keys only.

Server:

- Routing uses the standard library's `http.ServeMux`. An unknown path is
  `404` whatever the method; a known path with the wrong method is `405`
  with an `Allow` header. `OPTIONS` requests get `405` too, where they used
  to get `200`.
- A path with a `.` or `..` segment, or with a double slash (including
  URL-encoded), is refused before it reaches a handler.
- `-selifpath` must be a single path segment; anything else stops the server
  at start. An invalid `-addheader`, an invalid `-tlsminversion` or
  `-tlspostquantum`, or an unparsable `-siteurl` does the same.
- The config file is read by the server itself instead of `iniflags`: an
  unknown key stops the server instead of being ignored, and a `#` in an
  unquoted value is a comment only after whitespace.
- New flags: `-version`, `-tlsminversion`, `-tlspostquantum`,
  `-remoteuploadsallowprivate`, `-remoteuploadtimeout`.
- TLS 1.3 is the minimum (upstream accepted TLS 1.2), with the post-quantum
  key exchange preferred.
- The server shuts down gracefully on `SIGINT`/`SIGTERM`.
- HTTP timeouts are set (30 s for the request headers, 120 s idle), so an
  idle connection no longer stays open indefinitely.
- Request logs show the method, the path, the client, the status and the
  duration, e.g. `PUT "/upload/" from 192.0.2.1:51000 -> 200 in 1.2s`. The
  query string is never logged.
- Local uploads are written in one pass and counted and hashed as they are
  written. An upload that replaces a stored name is written to a temporary
  file and renamed over it once complete, so the old file is served until the
  last moment; a `PUT` larger than `-maxsize` is refused before its body is
  read. Archive listings (the list of entries in a `.zip`, `.tar`, `.tar.gz`
  or `.tar.bz2`, kept in the metadata) are bounded: 1000 entries, 256 KiB of
  names, 64 MiB expanded. The S3 backend no longer leaves its spool file
  behind on Windows after every upload.
- `DELETE` without a `Linx-Delete-Key` header is always `401`.
- A download reads the file's metadata once and serves the file from the one
  open handle (`http.ServeContent`), where the old backend read the metadata a
  second time before `http.ServeFile` opened the file again. On Windows, where
  the standard library cannot send a file to the socket without a copy, the
  body is copied in 1 MiB pieces instead of 32 KiB, and an S3 body is copied
  the same way.
- A file read for its display page is closed once the page is drawn
  (upstream left it open until the garbage collector ran).
- A paste may be posted as `multipart/form-data` as well as url-encoded (a
  multipart body without a `file` part used to fail with `500`), and a
  request the cross-site check refuses explains why instead of answering
  an empty `400`.
- Remote uploads only store what the remote answered with a `2xx` status,
  refuse non-public addresses at dial time (including through redirects),
  follow at most 5 redirects and time out after `-remoteuploadtimeout`.
- Custom pages are rendered with goldmark and sanitised with bluemonday.
- `If-None-Match` and `If-Modified-Since` on a file are evaluated by the
  server itself (answering `304`) instead of by a vendored copy of Go's
  implementation.
- API keys are verified with a cached key set (see
  [API keys](#api-keys)), so a request with a valid key no longer costs a
  scrypt computation each (tens to hundreds of milliseconds, growing with
  the number of keys in the file).

Dependencies:

- `aws-sdk-go` v1 is replaced by `aws-sdk-go-v2` (v1 is past its end of
  support), `blackfriday` by `goldmark`, `goji` by `net/http`, `iniflags`,
  `uniuri` and `go.rice` are removed.

## Layout

```
main.go        the ui/dist embed, and server.Main
version.go     the build's identity (written in with -ldflags)
internal/
  server/      the handlers, the routes and the start-up code
  config/      the settings, the flags and the INI file
  web/         the HTML shell and the page state
  middleware/  CSP, the cross-site check, headers, logs, the guards
  remote/      the remote-fetch client and its address policy
  markdown/    Markdown to sanitized HTML
  pastetype/   a paste's type read from its text
auth/          API keys          backends/  local files and S3
cleanup/       the cleanup job   helpers/   the archive reader, the hasher
expiry/        expiry choices    torrent/   the torrent writer
linx-cleanup/  the cleanup tool   linx-genkey/  the key tool
ui/            the interface (React; `ui/dist` is embedded)
```

Everything is `internal/` except the two root files, so nothing outside
this module can import the server's packages.

## Development

```sh
# Go: build and test everything
go build ./... && go vet ./... && go test ./...

# The interface: lint, type-check, test and rebuild ui/dist
cd ui && npm ci && npm run lint && npm test && npm run build
```

The interface lives in `ui/` and is embedded from `ui/dist`; `ui/README.md`
describes how a page is served and where everything is. After changing
anything under `ui/src` or `ui/public`, run `npm run build` in `ui/` and
commit the result. CI rebuilds the production bundle and checks it against
`ui/dist`, which a plain `go build` embeds.

`./build.sh <version>` validates the target matrix and builds `linx-server`,
`linx-genkey` and `linx-cleanup` into `binaries/<version>/`. The macOS targets
are Intel and Apple Silicon. The server binary includes the version, commit
and build date.

## License

Copyright (C) 2015 Andrei Marcu

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU General Public License as published by
the Free Software Foundation, either version 3 of the License, or
(at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU General Public License for more details.

You should have received a copy of the GNU General Public License
along with this program. If not, see <http://www.gnu.org/licenses/>.

## Author

Andrei Marcu, https://andreimarcu.net/

Maintained in this fork by Edison Jwa.
