#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
set -uo pipefail

if (( $# != 1 )); then
    printf 'Usage: %s <commit>\n' "$0" >&2
    exit 2
fi

repo=$(git -C "$(dirname -- "$0")" rev-parse --show-toplevel) || exit 2
commit=$(git -C "$repo" rev-parse --verify --end-of-options "$1^{commit}") || exit 2
affinity=$(LC_ALL=C taskset -pc "$$") || exit 2
IFS=, read -r first next _ <<< "${affinity##*: }"
cpu=${first%%-*}
if [[ $first == *-* ]]; then
    test_cpus="$cpu,$((cpu + 1))"
elif [[ -n $next ]]; then
    test_cpus="$cpu,${next%%-*}"
else
    printf 'Community checks require at least two allowed CPUs.\n' >&2
    exit 2
fi
scratch=$(mktemp -d "${TMPDIR:-/tmp}/otz-community.XXXXXXXX") || exit 2
cleanup() {
    if [[ -d "$scratch/module-cache" ]]; then
        chmod -R u+w "$scratch/module-cache"
    fi
    rm -rf -- "$scratch"
}
trap 'rc=$?; cleanup || rc=2; exit "$rc"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

clean_path=$PATH
if [[ ${GO_HEAVY_LOCK_HELD:-} == 1 ]]; then
    # Use the toolchain directly because the clean environment drops the lock marker.
    toolchain=$(GOTOOLCHAIN=local go env GOROOT) || exit 2
    clean_path="$toolchain/bin:$PATH"
fi
mkdir "$scratch/home" "$scratch/build-cache" "$scratch/module-cache" || exit 2
clean=(env -i PATH="$clean_path" HOME="$scratch/home" GOCACHE="$scratch/build-cache"
    GOMODCACHE="$scratch/module-cache")
modules=(. third_party/gopher-lua)
failures=0
step=0

run() {
    local rc=0
    printf '[%s] %s $' "$step" "${PWD#"$scratch"/}"
    printf ' %q' "$@"
    printf '\n'
    "${clean[@]}" "$@" || rc=$?
    printf '[%s] exit=%d\n' "$step" "$rc"
    if (( rc != 0 )); then
        failures=$((failures + 1))
    fi
    return "$rc"
}

checkout() {
    local dir=$1 autocrlf=$2
    run git clone --quiet --local --no-checkout -c "core.autocrlf=$autocrlf" -- "$repo" "$dir" &&
        run git -C "$dir" -c advice.detachedHead=false checkout --quiet --detach "$commit" &&
        run git -C "$dir" diff --exit-code HEAD --
}

try() {
    run "$@" || :
}

printf 'Commit %s\n' "$commit"
printf 'Clean environment: PATH, empty HOME, empty GOCACHE and empty GOMODCACHE\n'
step=1
checkout "$scratch/lf" false || exit 2
cd "$scratch/lf" || exit 2
try go version
try go env GOEXPERIMENT GOFLAGS
try git status --porcelain

step=2
for module in "${modules[@]}"; do
    cd "$scratch/lf/$module" || exit 2
    try go mod verify
    try go mod tidy -diff
    limit=0
    try bash -c '
        files=$(gofmt -s -l .) || exit $?
        count=0
        while IFS= read -r file; do
            [[ -z $file || $file == third_party/* ]] && continue
            printf "%s\n" "$file"
            count=$((count + 1))
        done <<< "$files"
        printf "gofmt: %d/%d\n" "$count" "$1"
        (( count <= $1 ))
    ' bash "$limit"
done

step=3
cd "$scratch/lf" || exit 2
try env CGO_ENABLED=0 go vet ./...
if run env CGO_ENABLED=0 GOBIN="$scratch" go install honnef.co/go/tools/cmd/staticcheck@v0.8.2; then
    try env CGO_ENABLED=0 "$scratch/staticcheck" ./...
fi
for target in linux/amd64 linux/arm64 windows/amd64 darwin/amd64 darwin/arm64; do
    for module in "${modules[@]}"; do
        cd "$scratch/lf/$module" || exit 2
        try env GOOS="${target%/*}" GOARCH="${target#*/}" CGO_ENABLED=0 go vet ./...
        try env GOOS="${target%/*}" GOARCH="${target#*/}" CGO_ENABLED=0 go build ./...
    done
done

step=4
for module in "${modules[@]}"; do
    cd "$scratch/lf/$module" || exit 2
    try taskset -c "$test_cpus" env GOMAXPROCS=2 go test -count=1 ./...
    try taskset -c "$test_cpus" env GOMAXPROCS=2 go test -race -count=1 ./...
done

step=5
cd "$scratch" || exit 2
if checkout "$scratch/crlf" true; then
    cd "$scratch/crlf" || exit 2
    try git ls-files --eol -- README.md build.sh build.bat config.lua.dist
    for module in "${modules[@]}"; do
        cd "$scratch/crlf/$module" || exit 2
        try taskset -c "$test_cpus" env GOMAXPROCS=2 go test -count=1 ./...
    done
fi

step=6
cd "$scratch/lf" || exit 2
try ./build.sh
try make build
try env CGO_ENABLED=0 go build -o otz ./cmd/otz
if run cp config.lua.dist config.lua &&
    run ./otz --init-sqlite &&
    run ./otz --check --config config.lua; then
    if run env TFS_FORCE_LOOPBACK=1 bash -c 'timeout --foreground --preserve-status --kill-after=10s 30s ./otz --config config.lua > boot.log 2>&1'; then
        try grep -E 'server Online!' boot.log
    else
        tail -n 30 boot.log
    fi
fi

# Fetch the reference after testing the checkouts without it.
if run git init --quiet reference/3777 &&
    run git -C reference/3777 fetch --quiet --depth=1 https://github.com/Fir3element/3777.git 29eb7a67e6994950687967f5afb69c39b04dd622 &&
    run git -C reference/3777 checkout --quiet --detach FETCH_HEAD; then
    try env CGO_ENABLED=0 make compat SHELL=/bin/bash '.SHELLFLAGS=-e -o pipefail -c'
fi

printf 'Failed checks: %d\n' "$failures"
(( failures == 0 ))
