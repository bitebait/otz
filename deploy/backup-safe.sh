#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
set -euo pipefail
umask 077

fail() { printf '%s\n' "$*" >&2; exit 1; }

usage() {
    printf 'Usage: %s sqlite SOURCE.sqlite DEST.sqlite\n       %s mariadb CLIENT.cnf DATABASE DEST.sql\n' "$0" "$0" >&2
    exit 2
}

case "${1:-}" in
    sqlite)
        [[ $# == 3 ]] || usage
        command -v sqlite3 >/dev/null || fail "Install sqlite3 to back up SQLite."
        ;;
    mariadb)
        [[ $# == 4 ]] || usage
        command -v mariadb >/dev/null || fail "Install the mariadb client to back up MariaDB."
        if command -v mariadb-dump >/dev/null; then
            dump_command=mariadb-dump
        elif command -v mysqldump >/dev/null; then
            dump_command=mysqldump
        else
            fail "Install mariadb-dump or mysqldump to back up MariaDB."
        fi
        ;;
    *) usage ;;
esac

destination="${!#}"
[[ -n "$destination" ]] || fail "Backup destination must be a file."
destination_dir=.
if [[ $destination == */* ]]; then
    destination_dir=${destination%/*}
    destination_dir=${destination_dir:-/}
fi
[[ -d "$destination_dir" ]] || fail "Backup destination directory does not exist."
[[ ! -d "$destination" ]] || fail "Backup destination must be a file."
tmp=$(mktemp -d -- "$destination_dir/.otz-backup.XXXXXXXX")
lock_pid=
cleanup() {
    if [[ -n "$lock_pid" ]]; then
        kill "$lock_pid" 2>/dev/null || true
        wait "$lock_pid" 2>/dev/null || true
    fi
    rm -f -- "$tmp/snapshot" "$tmp/snapshot-journal" "$tmp/snapshot-wal" "$tmp/snapshot-shm"
    rmdir -- "$tmp"
}
trap cleanup EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 141' PIPE
trap 'exit 143' TERM

if [[ $1 == sqlite ]]; then
    [[ -f "$2" ]] || fail "SQLite source must be an existing file."
    IFS= read -r -d '' source_path < <(realpath -ez -- "$2") || fail "Cannot resolve SQLite source."
    IFS= read -r -d '' dest_path < <(realpath -mz -- "$destination") || fail "Cannot resolve backup destination."
    for suffix in '' -journal -wal -shm; do
        [[ "$dest_path" != "$source_path$suffix" && ! "$destination" -ef "$source_path$suffix" ]] ||
            fail "Backup destination overlaps the SQLite database or its sidecars."
    done
    (
        cd -- "$tmp"
        sqlite3 -init /dev/null -batch -bail -readonly "$source_path" '.timeout 5000' '.backup snapshot'
    )
    [[ $(sqlite3 -init /dev/null -batch -bail -readonly "$tmp/snapshot" 'PRAGMA quick_check;') == ok ]] ||
        fail "SQLite backup failed quick_check."
else
    [[ -f "$2" && -r "$2" ]] || fail "MariaDB client option file must be readable."
    IFS= read -r -d '' client_options < <(realpath -ez -- "$2") || fail "Cannot resolve MariaDB client option file."
    database=$3
    [[ -n "$database" ]] || fail "MariaDB database name is required."

    # Hold the same MariaDB session until the dump completes. The account needs
    # RELOAD, access to every table and view, and access to events, triggers and routines.
    coproc BACKUP_LOCK {
        exec mariadb --defaults-file="$client_options" --batch --skip-column-names --unbuffered \
            --skip-force --skip-reconnect --database="$database"
    }
    lock_pid=$BACKUP_LOCK_PID
    exec {lock_in}>&"${BACKUP_LOCK[1]}" {lock_out}<&"${BACKUP_LOCK[0]}"
    printf '%s\n' \
        'SET SESSION lock_wait_timeout=25;' \
        'BACKUP STAGE START;' \
        'BACKUP STAGE FLUSH;' \
        'BACKUP STAGE BLOCK_DDL;' \
        "SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA = DATABASE()
         AND (TABLE_TYPE NOT IN ('BASE TABLE', 'VIEW') OR (TABLE_TYPE = 'BASE TABLE' AND COALESCE(ENGINE, '') <> 'InnoDB'));" \
        >&"$lock_in"
    IFS= read -r -t 30 engines <&"$lock_out" || fail "Cannot establish the MariaDB backup lock (requires RELOAD)."
    [[ "$engines" == 0 ]] || fail "Online MariaDB backup requires an InnoDB schema."

    "$dump_command" --defaults-file="$client_options" --skip-force --single-transaction --quick --skip-lock-tables \
        --routines --events --triggers --databases -- "$database" >"$tmp/snapshot"

    printf "%s\n" "BACKUP STAGE END;" "SELECT 'released';" 'quit' >&"$lock_in"
    IFS= read -r -t 30 release <&"$lock_out" || fail "Lost the MariaDB backup lock before completing the dump."
    [[ "$release" == released ]] || fail "MariaDB backup lock did not close cleanly."
    wait "$lock_pid" || fail "MariaDB backup session failed."
    lock_pid=
fi

[[ -s "$tmp/snapshot" ]] || fail "Backup output is empty."
sync -- "$tmp/snapshot"
mv -fT -- "$tmp/snapshot" "$destination"
sync -- "$destination_dir"
