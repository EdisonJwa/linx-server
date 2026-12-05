#!/bin/bash

# Builds a release: linx-server, linx-genkey and linx-cleanup for every
# supported platform, into binaries/<version>/.
#
# A release script must not keep going after a failed step: a silent failure
# leaves a partial set of binaries behind.
set -euo pipefail

version="${1:-}"
if [ -z "$version" ]; then
    echo "usage: $0 <version>" >&2
    exit 1
fi

# Every linx-server binary carries the web interface (ui/dist is embedded at
# compile time), so it is built first, from its source.
(cd ui && npm ci && npm run build)

# Verify the module cache against go.sum before building from it.
go mod verify

commit="$(git rev-parse --short HEAD 2>/dev/null || echo unknown)"
build_date="$(date -u +'%Y-%m-%dT%H:%M:%SZ')"
# The build's identity, written into the binaries (version.go).
ldflags="-s -w -X main.version=${version} -X main.commit=${commit} -X main.buildDate=${build_date}"

out="binaries/${version}"
mkdir -p "$out"

# name, package, executable suffix
for tool in "linx-server-v${version}::." "linx-genkey-v${version}::linx-genkey" "linx-cleanup-v${version}::linx-cleanup"; do
    IFS=':' read -r prefix _ package <<< "${tool}"

    for arch in amd64 386; do
        GOOS=darwin   GOARCH="$arch" CGO_ENABLED=0 go build -trimpath -ldflags "$ldflags" -o "$out/${prefix}osx-$arch"      "./$package"
    done
    for arch in amd64 386; do
        GOOS=freebsd GOARCH="$arch" CGO_ENABLED=0 go build -trimpath -ldflags "$ldflags" -o "$out/${prefix}freebsd-$arch" "./$package"
    done
    for arch in arm amd64 386; do
        GOOS=netbsd   GOARCH="$arch" CGO_ENABLED=0 go build -trimpath -ldflags "$ldflags" -o "$out/${prefix}netbsd-$arch"   "./$package"
    done
    for arch in amd64 386; do
        GOOS=openbsd  GOARCH="$arch" CGO_ENABLED=0 go build -trimpath -ldflags "$ldflags" -o "$out/${prefix}openbsd-$arch"  "./$package"
    done
    for arch in arm arm64 amd64 386; do
        GOOS=linux    GOARCH="$arch" CGO_ENABLED=0 go build -trimpath -ldflags "$ldflags" -o "$out/${prefix}linux-$arch"    "./$package"
    done
    for arch in amd64 386; do
        GOOS=windows  GOARCH="$arch" CGO_ENABLED=0 go build -trimpath -ldflags "$ldflags" -o "$out/${prefix}windows-$arch.exe" "./$package"
    done
done

echo "Built into $out:"
ls -1 "$out"
