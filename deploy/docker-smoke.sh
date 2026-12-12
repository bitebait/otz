#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
set -euo pipefail

cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
umask 077
revision=$(git rev-parse HEAD)
platform=$(docker version --format '{{.Server.Os}}/{{.Server.Arch}}')
if [[ "$platform" != linux/* ]]; then
  printf 'The smoke check requires a Linux Docker daemon.\n' >&2
  exit 2
fi

token=$(openssl rand -hex 12)
project="otz-smoke-$token"
dir=$(mktemp -d)
containers=()
volumes=()
network=
stage=setup
mariadb=mariadb@sha256:78a5047d3ba33975f183f183c2464cc7f1eab13ec8667e57cc9a5821d6da7577
candidate_tag="$project:candidate"

cleanup() {
  local result=$?
  trap - EXIT
  if (( ${#containers[@]} )); then
    docker container rm -f "${containers[@]}" >/dev/null || result=1
  fi
  if (( ${#volumes[@]} )); then
    docker volume rm "${volumes[@]}" >/dev/null || result=1
  fi
  if [[ -n "$network" ]]; then
    docker network rm "$network" >/dev/null || result=1
  fi
  if docker image inspect "$candidate_tag" >/dev/null 2>&1; then
    docker image rm "$candidate_tag" >/dev/null || result=1
  fi
  rm -rf -- "$dir" || result=1
  printf 'sha=%s source=archive stage=%s result=%d\n' "$revision" "$stage" "$result"
  exit "$result"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

step() {
  stage=$1
  printf 'sha=%s source=archive stage=%s\n' "$revision" "$stage"
}

bind_mount() {
  local source=$1
  printf 'type=bind,"src=%s",dst=%s,readonly' "${source//\"/\"\"}" "$2"
}

step archive
mkdir -- "$dir/source"
# Keep committed files readable to the container users.
git -c tar.umask=0022 archive "$revision" | tar -xp -C "$dir/source"
cd -- "$dir/source"

step build
CGO_ENABLED=0 GOOS=linux GOARCH="${platform#linux/}" go build -o "$dir/probe" ./tools/docker-smoke
chmod 0555 "$dir/probe"
docker build --label "org.opencontainers.image.revision=$revision" \
  --iidfile "$dir/image-id" --tag "$candidate_tag" .
image=$(docker image inspect --format '{{.Id}}' "$(cat "$dir/image-id")")
printf 'otz_image=%s mariadb_image=%s\n' "$image" "$mariadb"

step fixtures
account="smoke_${token}"
password=$(openssl rand -hex 24)
db_password=$(openssl rand -hex 24)
root_password=$(openssl rand -hex 24)
printf 'OTZ_SMOKE_ACCOUNT=%s\nOTZ_SMOKE_PASSWORD=%s\n' "$account" "$password" > "$dir/probe.env"
printf 'OTZ_DB_PASSWORD=%s\nTFS_FORCE_LOOPBACK=1\n' "$db_password" > "$dir/otz.env"
printf 'MARIADB_DATABASE=forgottenserver\nMARIADB_USER=otz\nMARIADB_PASSWORD=%s\nMARIADB_ROOT_PASSWORD=%s\n' \
  "$db_password" "$root_password" > "$dir/db.env"
cat > "$dir/seed.sql" <<SQL
INSERT INTO accounts (name, password) VALUES ('$account', '$password');
INSERT INTO players (name, account_id, town_id, posx, posy, posz, conditions, cap)
VALUES ('Smoke Tester', LAST_INSERT_ID(), 1, 50, 50, 7, X'', 400);
SQL
chmod 0444 "$dir/seed.sql"

step database
network=$(docker network create --internal "$project")
db_volume=$(docker volume create "$project-db")
volumes+=("$db_volume")
otz_volume=$(docker volume create "$project-state")
volumes+=("$otz_volume")
db=$(docker create --name "$project-db" --network "$network" --network-alias mariadb \
  --env-file "$dir/db.env" --health-cmd 'healthcheck.sh --connect --innodb_initialized' \
  --health-interval 2s --health-timeout 3s --health-retries 40 --health-start-period 10s \
  --mount "type=volume,src=$db_volume,dst=/var/lib/mysql" \
  --mount "$(bind_mount "$PWD/schemas/mysql.sql" "/docker-entrypoint-initdb.d/01-schema.sql")" \
  --mount "$(bind_mount "$dir/seed.sql" "/docker-entrypoint-initdb.d/02-seed.sql")" "$mariadb")
containers+=("$db")
docker start "$db" >/dev/null
deadline=$((SECONDS + 90))
until [[ "$(docker inspect --format '{{.State.Health.Status}}' "$db")" == healthy ]]; do
  if [[ "$(docker inspect --format '{{.State.Running}}' "$db")" != true ]] || (( SECONDS >= deadline )); then
    printf 'MariaDB did not become healthy.\n' >&2
    exit 1
  fi
  sleep 1
done

step start
otz=$(docker create --name "$project-otz" --network "$network" --env-file "$dir/otz.env" \
  --mount "type=volume,src=$otz_volume,dst=/data" \
  --mount "$(bind_mount "$PWD/data" "/data/data")" \
  --mount "$(bind_mount "$PWD/mods" "/data/mods")" \
  --mount "$(bind_mount "$PWD/config.lua.dist" "/etc/otz/defaults.lua")" \
  --mount "$(bind_mount "$PWD/deploy/docker-local-config.lua" "/etc/otz/config.lua")" \
  "$image" --config=/etc/otz/config.lua)
containers+=("$otz")
docker start "$otz" >/dev/null

start_probe() {
  local action=$1
  probe=$(docker create --name "$project-$action" --network "container:$otz" \
    --env-file "$dir/probe.env" --entrypoint /docker-smoke \
    --mount "$(bind_mount "$dir/probe" "/docker-smoke")" \
    --mount "$(bind_mount "$PWD/data" "/data/data")" "$image" "$action")
  containers+=("$probe")
  docker start "$probe" >/dev/null
}

step walk
start_probe move
deadline=$((SECONDS + 120))
until docker logs "$probe" 2>&1 | grep -Fx 'walk confirmed' >/dev/null; do
  if [[ "$(docker inspect --format '{{.State.Running}}' "$probe")" != true ]] || (( SECONDS >= deadline )); then
    docker logs "$probe"
    exit 1
  fi
  sleep 1
done

step stop
docker stop --time 45 "$otz" >/dev/null
[[ "$(docker inspect --format '{{.State.ExitCode}}' "$otz")" == 0 ]]
[[ "$(docker wait "$probe")" == 0 ]]
docker logs "$probe"

step restart
docker start "$otz" >/dev/null
start_probe verify
probe_exit=$(docker wait "$probe")
docker logs "$probe"
[[ "$probe_exit" == 0 ]]

step complete
