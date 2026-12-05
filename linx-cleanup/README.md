
linx-cleanup
-------------------------
When files expire, access is disabled immediately, but the files and metadata
will persist on disk until someone attempts to access them. 

If you'd like to automatically clean up files that have expired, you can use the included `linx-cleanup` utility. To run it automatically, use a cronjob or similar type
of scheduled task. The server can also do it itself with
`-cleanup-every-minutes`.

Cleanup acquires the same per-file lock as the local server and rechecks the
metadata before deleting. The example systemd units share `/var/lib/linx`.
The timer runs after boot and at each hour.

The pass removes a file whose time is up together with its metadata, and a
file stored without any metadata once that file is an hour old (so an upload
in progress is never taken for an orphan). A file whose metadata cannot be
read is left alone and reported, never deleted. The exit code is 0 when the
pass ran, 1 when it failed and 2 for a usage error.

The tool only works with local storage (`-filespath` and `-metapath`).


|Option|Description
|------|-----------
| ```-filespath files/``` | Path to stored uploads (default is files/)
| ```-nologs``` | (optionally) disable deletion logs in stdout
| ```-metapath meta/``` | Path to stored information about uploads (default is meta/)

