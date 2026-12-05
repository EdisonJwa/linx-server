#!/bin/sh
# The image runs as "nobody" (65534). A named volume inherits the image's
# ownership, but a bind mount (./files:/data/files) keeps the host's: usually
# root-owned, so the server could not write there at all, and could not
# tighten meta/ either (its plaintext keys belong to the host's uid). When
# started as root, hand both directories to 65534, narrow meta/, then drop the
# privilege and exec the server. Started as any other user (the default), the
# server runs directly: the operator sets the ownership of its volumes.
set -eu

files="${LINX_FILES_DIR:-/data/files}"
meta="${LINX_META_DIR:-/data/meta}"

if [ "$(id -u)" = "0" ]; then
	mkdir -p "$files" "$meta"
	chown 65534:65534 "$files" "$meta"
	# metadata holds delete and access keys: nobody else may read it
	chmod 0700 "$meta"
	# su-exec sets the uid/gid and execs, with no passwd entry to look up
	# (this image carries none for 65534). -- 0 keeps the root group, so the
	# files keep the group the volume was made with.
	exec su-exec 65534:0 /usr/local/bin/linx-server "$@"
fi

exec /usr/local/bin/linx-server "$@"
