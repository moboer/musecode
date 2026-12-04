#!/usr/bin/env bash
# pg-start.sh — start the user-space PostgreSQL 16 for system-base (DEV ONLY).
#
# PostgreSQL binaries and the data directory both live in the workspace
# (~/workspace/tools/postgresql + ~/workspace/system-base-pgdata), so they
# survive this VM being replaced; just re-run this script.
#
# Why unshare: this VM runs everything as root and PostgreSQL refuses to
# run as root; the workspace mount also forbids chown, so no dedicated
# non-root owner can be created. A user namespace maps the process to
# uid 65534 (nobody) inside the namespace, which satisfies PostgreSQL's
# root/ownership checks while the files stay in the workspace.
#
# Auth is trust on localhost — development only. Production must use a
# distro/managed PostgreSQL with real credentials (see README).
set -euo pipefail

PGROOT="$HOME/workspace/tools/postgresql"
PGDATA="$HOME/workspace/system-base-pgdata"
PGPORT="${SYSTEM_BASE_PG_PORT:-5432}"
PGLOG="$PGDATA/server.log"

inner() {
  chmod 700 "$PGDATA" 2>/dev/null || true
  if [ ! -s "$PGDATA/PG_VERSION" ]; then
    "$PGROOT/bin/initdb" -D "$PGDATA" -U postgres --auth=trust -E UTF8
    echo "initdb done: $PGDATA"
  fi
  if "$PGROOT/bin/pg_ctl" -D "$PGDATA" status >/dev/null 2>&1; then
    echo "postgres already running (port $PGPORT)"
    exit 0
  fi
  "$PGROOT/bin/pg_ctl" -D "$PGDATA" -l "$PGLOG" -o "-p $PGPORT" -w start
}

export PGROOT PGDATA PGPORT PGLOG
export -f inner
if [ "$(id -u)" = "65534" ]; then
  inner
else
  exec unshare --user --map-user=65534 --map-group=65534 bash -c inner
fi
