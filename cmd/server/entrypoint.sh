#!/bin/sh
set -eu
uid=${PUID:-$(id -u)}
gid=${PGID:-$(id -g)}
for n in "$uid" "$gid"; do
  case "$n" in ''|*[!0-9]*|0*) echo 'PUID and PGID must be positive integers' >&2; exit 64;; esac
  [ "$n" -le 2147483647 ] || exit 64
done
if [ "$(id -u)" = 0 ]; then
  exec setpriv --reuid="$uid" --regid="$gid" --keep-groups --no-new-privs comicshelf "$@"
fi
if [ "$(id -u):$(id -g)" != "$uid:$gid" ]; then
  echo 'Set Compose user to match PUID:PGID or enable the SETUID/SETGID entrypoint' >&2
  exit 64
fi
exec comicshelf "$@"
