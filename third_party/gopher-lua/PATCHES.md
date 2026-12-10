# Local GopherLua patches

The root `go.mod` uses this copy of `github.com/yuin/gopher-lua` via `replace`.
The base is [v1.1.2](https://github.com/yuin/gopher-lua/tree/v1.1.2), commit
`b87eac29661715e48e1a2868d76b853e0e757c4c`. The upstream Go module checksum is
`h1:yF/FjE3hD65tBbt0VXLE13HWS9h34fdzJmrWRXwobGA=`. The MIT license is in
[`LICENSE`](LICENSE).

The copy keeps the library and its source generators and omits the upstream
CLI, upstream test suites, CI metadata, and `go.sum`. The local module uses
only Go standard-library dependencies.

| Area | Local changes |
| --- | --- |
| Number and string conversion | `numfmt.go`, `value.go`, `auxlib.go`, `utils.go`, `format51.go`, and `stringlib.go` implement Lua 5.1 number rendering (`%.14g`), number coercion, string formatting, and argument and replacement handling. |
| Tables | `table.go`, `tablelib.go`, and `value.go` handle sparse numeric keys, reclaim unused array storage, and match Lua 5.1 behavior for `next`, `maxn`, and `concat`. Assigning `nil` to an absent integer key leaves the array length unchanged. `table.remove(t)` uses the Lua sequence length. Hash insertion order is recorded independently of the index allocated on the first hash cursor resume. A hash reservation at or below `defaultHashCap` allows a compact block that promotes to a map on the sixth live string field, and larger reservations start with a map. Typed Go setters write scalars without boxing on hot updates. Reads cache immutable boxed values, and ordinary setters preserve the incoming value and reference identity. The state templates test field presence before writes to avoid boxing the previous value. |
| Compiled functions | `compile.go` and `function.go` release unused backing storage for bytecode, constants, child functions, and debug data after instruction patching. |
| Patterns | `pm/pm.go` implements the Lua 5.1 `%f` frontier and character classes and handles invalid and unset capture references. |
| Frontier error | `pm/pm.go` supplies `%f` as a format argument to satisfy `go vet`’s `printf` check and preserve the error text. |
| Math, OS and I/O | `mathlib.go`, `oslib.go`, `osclock_*.go`, `iolib.go`, and `utils.go` cover infinity, state-local random generators, Lua 5.1 time conversions, process CPU time on supported platforms, file modes and buffering, and `io.popen` cleanup. |
| VM, errors and coroutines | `compile.go`, `function.go`, `debuglib.go`, `indexerror.go`, `state.go`, `vm.go`, and their `_state.go` and `_vm.go` templates preserve source names and line information, recover protected calls, and handle coroutine errors and varargs. `NEWTABLE` decodes the compiler's floating-byte capacity hints with a bounded initial reservation. `SETLIST` can retain nil list fields within this reservation. `stack_values.go` exposes live VM values for the host's reachability checks. |

`LState.CreateStringMapTable` reserves both the string map and the
insertion-order slice for records that exceed the compact block's capacity.
It still builds the cursor index on demand.

Local regression tests live in this module and in `internal/luavm` and
`internal/script`. The latter packages include fixtures generated with PUC
Lua 5.1.5. The root `go test ./...` excludes this nested module.

## Differential table fuzzing

The harness in `testdata/tablecompare` loads the baseline fork, the candidate
fork, and upstream in one process. It lives under `testdata` so the fork's
regular tests use only the standard library. The two fork copies need unique
module and import paths so Go can link them together.
Use a baseline that already treats nil writes to absent positive integer
keys as no-ops. The harness compares traversal after individual operations
and after batches so it can exercise mutation before a hash cursor resumes.

From a clone of the candidate repository, use
`git log --oneline origin/main -- third_party/gopher-lua/table.go` to find
a public revision with the nil-write fix and before the compact string-field
block was introduced. Inspect the selected revision's `table.go` with
`git show <revision>:third_party/gopher-lua/table.go` and export its commit
SHA as `BASELINE`. Run this in Bash with Python 3 and Go installed. Go
downloads the pinned upstream module when it is missing from the cache.

```bash
(
  set -euo pipefail
  : "${BASELINE:?Set BASELINE to a compatible fork revision}"
  fork=third_party/gopher-lua
  work=$(mktemp -d)
  trap 'rm -rf -- "$work"' EXIT
  mkdir "$work/baseline"
  git archive "${BASELINE}:$fork" | tar -x -C "$work/baseline"
  cp -R "$fork" "$work/candidate"
  cp "$fork/testdata/tablecompare/table_fuzz_test.go" "$work/"

  cd "$work"
  for side in baseline candidate; do
    module="example.invalid/gopher-lua-$side"
    (cd "$side" && go mod edit "-module=$module")
    python3 - "$side" "$module" <<'PY'
from pathlib import Path
import sys

for path in Path(sys.argv[1]).rglob('*.go'):
    source = path.read_bytes()
    updated = source.replace(b'"github.com/yuin/gopher-lua/',
                             b'"' + sys.argv[2].encode() + b'/')
    if updated != source:
        path.write_bytes(updated)
PY
  done

  go mod init example.invalid/tablecompare
  go mod edit -require=github.com/yuin/gopher-lua@v1.1.2 \
    -require=example.invalid/gopher-lua-baseline@v0.0.0 \
    -require=example.invalid/gopher-lua-candidate@v0.0.0 \
    -replace=example.invalid/gopher-lua-baseline=./baseline \
    -replace=example.invalid/gopher-lua-candidate=./candidate
  go mod tidy
  CGO_ENABLED=0 go test -run='^$' -fuzz='^FuzzTableTraversal$' \
    -fuzztime=10m -fuzzminimizetime=100x -parallel=1 -timeout=11m
)
```

## Updating the fork

To update the copy, diff this directory against the current pinned upstream
source, reapply the local changes on the new source, and update the version,
commit and checksum above. Run the local module tests and the root Lua VM and
script tests in normal and `tfsassert` modes.
