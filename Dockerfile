# syntax=docker/dockerfile:1
# Base images are pinned by manifest-list digest so a moved or re-pushed
# upstream tag cannot change what a release builds. To refresh a digest:
#   curl -s "https://hub.docker.com/v2/repositories/library/<image>/tags/<tag>" \
#     | jq -r .digest
# (or: docker buildx imagetools inspect <image>:<tag>)

# The web interface. The Go binary embeds its build (ui/dist), so the image is
# built from the interface's source, never from the copy kept in ui/dist.
# The build is platform-independent, so it runs on the builder's own platform:
# node:26-alpine has no linux/arm/v6 or linux/386 image, and running this
# stage under QEMU for every target is slow and pointless.
FROM --platform=$BUILDPLATFORM node:26-alpine@sha256:0b8e30cad39525bc7475b098af04fae90f37a981945a51bc129288087ec9129f AS ui

WORKDIR /src/ui
COPY ui/package.json ui/package-lock.json ./
RUN npm ci
COPY ui/ ./
# A production build: no sample state and no development fixtures in it.
RUN npm run build

# The server, with that build embedded.
FROM golang:1.27-alpine@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS build

WORKDIR /go/src/github.com/andreimarcu/linx-server

COPY go.mod go.sum ./
RUN go mod download

COPY . .
COPY --from=ui /src/ui/dist ./ui/dist

# Written into the binary with -ldflags (version.go); the release workflow
# passes them, a local build keeps the defaults.
ARG VERSION=dev
ARG BUILD_DATE=unknown
ARG VCS_REF=unknown
RUN CGO_ENABLED=0 go build -trimpath \
      -ldflags "-s -w -X main.version=${VERSION} -X main.buildDate=${BUILD_DATE} -X main.commit=${VCS_REF}" \
      -o /go/bin/linx-server .

# Runtime image, pinned the same way (see the note above):
FROM alpine:3.25@sha256:69447917796609cfd4bc55d0e4989e311549510ca3c5ee4eb768e25dce5f78bc

COPY --from=build /go/bin/linx-server /usr/local/bin/linx-server

# The system certificate bundle, for S3 over TLS and for remote uploads.
ENV SSL_CERT_FILE /etc/ssl/cert.pem

# The server applies 0700 to -metapath only when it creates the directory
# itself (os.MkdirAll), and MkdirAll does not tighten a directory that already
# exists. Pre-creating these at the umask default (0755) would leave meta/ -
# which holds plaintext delete and access keys - readable by any uid that can
# traverse /data, so apply the mode explicitly and give both directories to
# the uid the image runs as (65534, "nobody"). /data itself stays root-owned
# 0755 so that uid can still traverse into them.
# The certificate bundle. SSL_CERT_FILE below replaces Go's default search
# list, so a missing file is not a fallback to the system store: TLS to S3
# and remote uploads would fail closed.
# The entrypoint fixes the ownership of the two data directories when the
# container starts as root, which is what a bind mount from the host needs.
RUN apk add --no-cache ca-certificates su-exec \
 && mkdir -p /data/files /data/meta \
 && chown 65534:65534 /data/files /data/meta \
 && chmod 0700 /data/files /data/meta

COPY docker-entrypoint.sh /usr/local/bin/docker-entrypoint.sh
RUN chmod 0755 /usr/local/bin/docker-entrypoint.sh

VOLUME ["/data/files", "/data/meta"]

EXPOSE 8080
# No USER line: the entrypoint drops to "nobody" itself after fixing data
# ownership, and a stack that sets "user: 1000" runs the server directly as
# that uid (its own directories, its own modes).
ENTRYPOINT ["/usr/local/bin/docker-entrypoint.sh", "-bind=0.0.0.0:8080", "-filespath=/data/files/", "-metapath=/data/meta/"]
CMD ["-sitename=linx"]
