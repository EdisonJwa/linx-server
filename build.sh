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

# Every release target, as GOOS/GOARCH. darwin/386 no longer exists; Darwin
# releases are amd64 and arm64.
targets=(
    darwin/amd64
    darwin/arm64
    freebsd/amd64
    freebsd/386
    netbsd/arm
    netbsd/amd64
    netbsd/386
    openbsd/amd64
    openbsd/386
    linux/arm
    linux/arm64
    linux/amd64
    linux/386
    windows/amd64
    windows/386
)

# Check every target before building anything: an unsupported one would
# otherwise fail partway through and leave a partial release behind.
supported="$(go tool dist list)"
for target in "${targets[@]}"; do
    if ! grep -qxF -- "$target" <<< "$supported"; then
        echo "build.sh: unsupported target $target (not reported by go tool dist list)" >&2
        exit 1
    fi
done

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

# name, package
for tool in "linx-server-v${version}::." "linx-genkey-v${version}::linx-genkey" "linx-cleanup-v${version}::linx-cleanup"; do
    IFS=':' read -r prefix _ package <<< "${tool}"

    for target in "${targets[@]}"; do
        GOOS="${target%%/*}"
        GOARCH="${target#*/}"
        os="$GOOS"
        suffix=""
        if [ "$GOOS" = darwin ]; then
            os=osx
        fi
        if [ "$GOOS" = windows ]; then
            suffix=".exe"
        fi
        GOOS="$GOOS" GOARCH="$GOARCH" CGO_ENABLED=0 go build -trimpath -ldflags "$ldflags" \
            -o "$out/${prefix}${os}-${GOARCH}${suffix}" "./$package"
    done
done

echo "Built into $out:"
ls -1 "$out"
