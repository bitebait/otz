#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
set -euo pipefail

cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
action=${1:-up}
case "$action" in
  up|stop|ps|logs|down) ;;
  *) printf 'Usage: %s [up|stop|ps|logs|down]\n' "$0" >&2; exit 2 ;;
esac
if ! compose_version=$(docker compose version --short) ||
  [[ ! "$compose_version" =~ ^v?([0-9]+)\.([0-9]+)\.([0-9]+)([-+][[:alnum:].+-]+)?$ ]]; then
  printf 'Docker Compose 2.24.1 or later is required. Install the Compose plugin or update Docker Desktop.\n' >&2
  exit 2
fi
major=${BASH_REMATCH[1]}
minor=${BASH_REMATCH[2]}
patch=${BASH_REMATCH[3]}
suffix=${BASH_REMATCH[4]}
if (( 10#$major < 2 || (10#$major == 2 && (10#$minor < 24 || (10#$minor == 24 && 10#$patch < 1))) )) ||
  [[ "$major.$minor.$patch" == 2.24.1 && "$suffix" == -* && "$suffix" != -desktop.* ]]; then
  printf 'Docker Compose 2.24.1 or later is required (found %s).\n' "$compose_version" >&2
  exit 2
fi
if [[ "$action" == up ]]; then
  if ! buildx_version=$(docker buildx version 2>/dev/null) || [[ -z "$buildx_version" ]]; then
    printf 'Docker Buildx is required to build the local OTZ image. Install the docker-buildx-plugin package or update Docker Desktop.\n' >&2
    exit 2
  fi
fi

env_file=.env.otz-local
if [[ ! -f "$env_file" && "$action" == up ]]; then
  umask 077
  project_id=$(openssl rand -hex 8)
  db_secret=$(openssl rand -hex 24)
  root_secret=$(openssl rand -hex 24)
  pending=$(mktemp "${env_file}.XXXXXXXX")
  trap 'rm -f -- "$pending"' EXIT
  printf 'OTZ_LOCAL_PROJECT=otz-local-%s\nOTZ_LOCAL_DB_PASSWORD=%s\nOTZ_LOCAL_DB_ROOT_PASSWORD=%s\n' \
    "$project_id" "$db_secret" "$root_secret" > "$pending"
  if ! ln -- "$pending" "$env_file" && [[ ! -f "$env_file" ]]; then
    printf 'Could not create %s. Use a writable directory that supports hard links. On Windows, clone inside the WSL 2 Linux filesystem, for example under ~/ instead of /mnt/c.\n' "$env_file" >&2
    exit 1
  fi
fi
if [[ ! -f "$env_file" ]]; then
  printf 'Start the local stack first with bash deploy/docker-local.sh.\n' >&2
  exit 2
fi

IFS= read -r project < "$env_file"
if [[ ! "$project" =~ ^OTZ_LOCAL_PROJECT=otz-local-[0-9a-f]{16}$ ]]; then
  printf 'Invalid local project in %s.\n' "$env_file" >&2
  exit 2
fi
unset OTZ_LOCAL_DB_PASSWORD OTZ_LOCAL_DB_ROOT_PASSWORD
compose=(docker compose --project-directory . --env-file "$env_file" -p "${project#*=}" -f docker-compose.local.yml)

case "$action" in
  up)
    "${compose[@]}" up -d --build
    printf 'OTZ local endpoint: 127.0.0.1:7171 (client 8.60). Check startup with bash deploy/docker-local.sh logs.\n'
    ;;
  logs) "${compose[@]}" logs --tail=100 ;;
  *) "${compose[@]}" "$action" ;;
esac
