#!/bin/sh
set -e

# Fix data directory permissions when running as root.
# Docker named volumes / host bind-mounts may be owned by root,
# preventing the non-root sub2api user from writing files.
if [ "$(id -u)" = "0" ]; then
    # A tmpfs mounted over /tmp hides the directory provisioned in the image.
    # Never follow an existing link or take over another user's socket directory.
    display_dir=/tmp/.X11-unix
    if [ ! -e "$display_dir" ]; then
        mkdir -m 1777 "$display_dir"
    fi
    if [ -L "$display_dir" ] || [ ! -d "$display_dir" ] || [ "$(stat -c '%u:%g' "$display_dir")" != "0:0" ]; then
        echo "Invalid X11 socket directory" >&2
        exit 1
    fi
    if [ "$(stat -c '%a' "$display_dir")" != "1777" ]; then
        chmod 1777 "$display_dir"
    fi
    mkdir -p /app/data
    # Use || true to avoid failure on read-only mounted files (e.g. config.yaml:ro)
    chown -R sub2api:sub2api /app/data 2>/dev/null || true
    # Re-invoke this script as sub2api so the flag-detection below
    # also runs under the correct user.
    exec su-exec sub2api "$0" "$@"
fi

# Compatibility: if the first arg looks like a flag (e.g. --help),
# prepend the default binary so it behaves the same as the old
# ENTRYPOINT ["/app/sub2api"] style.
if [ "${1#-}" != "$1" ]; then
    set -- /app/sub2api "$@"
fi

exec "$@"
