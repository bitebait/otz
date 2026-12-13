GO ?= go
VERSION ?= dev
BENCH_COUNT ?= 5
BIN ?= otz$(if $(filter windows,$(or $(GOOS),$(shell $(GO) env GOOS))),.exe)
STATICCHECK ?= $(shell command -v staticcheck || echo "$(HOME)/go/bin/staticcheck")

BUILD_LDFLAGS = -s -w -X github.com/bitebait/otz/internal/enums.SoftwareVersion=$(VERSION)

.PHONY: build build-stripped icon check vet lint test test-assert test-boot compat bench clean

build-stripped: BUILD_FLAGS = -trimpath

build build-stripped:
	@mkdir -p "$(dir $(BIN))"
	CGO_ENABLED=0 $(GO) build $(BUILD_FLAGS) -ldflags="$(BUILD_LDFLAGS)" -o "$(BIN)" ./cmd/otz

icon:
	@set -e; export CGO_ENABLED=0; \
	host_os=$$($(GO) env GOHOSTOS); \
	host_arch=$$($(GO) env GOHOSTARCH); \
	export GOOS=$$host_os GOARCH=$$host_arch; \
	$(GO) run ./tools/genicon -arch amd64; \
	$(GO) run ./tools/genicon -arch arm64

check: lint test test-boot

vet:
	$(GO) vet ./...

lint: vet
	$(GO) run ./tools/archlint
	@if [ -x "$(STATICCHECK)" ]; then $(STATICCHECK) ./...; else echo "staticcheck not installed; skipped"; fi

test-assert: TEST_TAGS = -tags tfsassert

test test-assert:
	@packages=$$($(GO) list $(TEST_TAGS) ./...) && \
	packages=$$(printf '%s\n' "$$packages" | grep -vE '/internal/boot(/|$$)') && \
	$(GO) test -p 2 $(TEST_TAGS) -count=1 $$packages

test-boot:
	$(GO) test -p 1 -count=1 -timeout 600s ./internal/boot/...

compat:
	$(GO) test -p 2 -count=1 ./scripts/...
	$(GO) run ./scripts/compat -out - | diff -u scripts/compat/MATRIX.md -

bench:
	$(GO) test -run="^$$" -bench=. -benchmem -count=$(BENCH_COUNT) ./internal/world ./internal/dispatch ./internal/otb ./internal/items ./internal/tools ./internal/db ./internal/persist ./internal/script ./internal/luavm ./internal/server ./internal/netmsg ./internal/protostatus ./internal/protogame
	$(GO) -C third_party/gopher-lua test -run="^$$" -bench=. -benchmem -count=$(BENCH_COUNT) ./...

clean:
	rm -f otz otz.exe
	rm -rf bin/
