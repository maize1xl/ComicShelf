#!/bin/sh
set -eu

check_id() {
  case "$2" in
    ''|*[!0-9]*|0?*) ;;
    *) if [ "${#2}" -le 10 ] && [ "$2" -le 2147483647 ]; then return; fi ;;
  esac
  echo "ComicShelf: $1 must be 0 or a positive integer up to 2147483647 (no spaces or leading zeros)" >&2
  exit 64
}

current_uid=$(id -u)
current_gid=$(id -g)
uid=${PUID:-$current_uid}
gid=${PGID:-$current_gid}
# Root may be the launcher. Never inherit its identity by accident.
if [ "$current_uid" = 0 ]; then
  uid=${PUID:-10001}
  gid=${PGID:-10001}
fi
check_id PUID "$uid"
check_id PGID "$gid"

if [ "$current_uid:$current_gid" != "$uid:$gid" ]; then
  if [ "$current_uid" != 0 ]; then
    echo "ComicShelf: running as $current_uid:$current_gid, requested PUID:PGID=$uid:$gid. Set Compose user to match or remove PUID and PGID to keep the current identity." >&2
    exit 64
  fi
  echo "ComicShelf: switching to $uid:$gid (requires SETUID and SETGID)" >&2
  # Run the checks below as the final user, including any Compose group_add groups.
  export PUID="$uid" PGID="$gid"
  exec setpriv --reuid="$uid" --regid="$gid" --keep-groups --no-new-privs "$0" "$@"
fi

if [ "$uid" = 0 ]; then
  echo 'ComicShelf WARNING: explicitly running as root. Prefer a non-root PUID and read-only media mounts.' >&2
fi
echo "ComicShelf: running as $uid:$gid" >&2
if [ ! -d /app/data ] || [ ! -w /app/data ] || [ ! -x /app/data ]; then
  echo "ComicShelf WARNING: $uid:$gid cannot write or traverse /app/data. Check the data volume and NAS ACL." >&2
fi
if [ -d /media ] && { [ ! -r /media ] || [ ! -x /media ]; }; then
  echo "ComicShelf WARNING: $uid:$gid cannot read or traverse /media. Check the media mount, group_add and NAS ACL." >&2
fi
exec comicshelf "$@"
