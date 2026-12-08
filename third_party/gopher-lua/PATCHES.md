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
| Tables | `table.go` and `tablelib.go` handle sparse numeric keys, reclaim unused array storage, and match Lua 5.1 behavior for `next`, `maxn`, and `concat`. |
| Patterns | `pm/pm.go` implements the Lua 5.1 `%f` frontier and character classes and handles invalid and unset capture references. |
| Frontier error | `pm/pm.go` supplies `%f` as a format argument to satisfy `go vet`’s `printf` check and preserve the error text. |
| Math, OS and I/O | `mathlib.go`, `oslib.go`, `osclock_*.go`, `iolib.go`, and `utils.go` cover infinity, state-local random generators, Lua 5.1 time conversions, process CPU time on supported platforms, file modes and buffering, and `io.popen` cleanup. |
| VM, errors and coroutines | `compile.go`, `function.go`, `debuglib.go`, `indexerror.go`, `state.go`, `vm.go`, and their `_state.go` and `_vm.go` templates preserve source names and line information, recover protected calls, and handle coroutine errors and varargs. `stack_values.go` exposes live VM values for the host's reachability checks. |

Local regression tests live in this module and in `internal/luavm` and
`internal/script`. The latter packages include fixtures generated with PUC
Lua 5.1.5. The root `go test ./...` excludes this nested module.

To update the copy, diff this directory against the current pinned upstream
source, reapply the local changes on the new source, and update the version,
commit and checksum above. Run the local module tests and the root Lua VM and
script tests in normal and `tfsassert` modes.
