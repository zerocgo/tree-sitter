set shell := ["bash", "-euo", "pipefail", "-c"]

# Regenerate c0 ABI stubs for all 6 desktop targets
gen:
    go generate .

# Sync official highlights.scm and regenerate lang/*/lang.go and languages_test.go (no C compiler needed)
sync-langs *args:
    CGO_ENABLED=0 go run ./internal/tsgen sync {{ args }}
    gofumpt -w lang languages_test.go

# Verify grammars.json and generated Go files are in sync (offline)
check-gen:
    CGO_ENABLED=0 go run ./internal/tsgen check

# Build native tree-sitter core and bundled language grammars in parallel
build-native *args:
    CGO_ENABLED=0 go run ./internal/tsgen build {{ args }}

# Format Go and Nix sources
fmt:
    gofumpt -w .
    treefmt --no-cache devenv.nix

# Run generated-file checks, Go linters, and cross-compilation checks
lint: check-gen
    CGO_ENABLED=0 go vet ./...
    CGO_ENABLED=0 golangci-lint run ./...
    CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build ./...
    CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build ./...

# Run Go tests against compiled native core and all bundled grammars
test: build-native
    ZEROCGO_TREESITTER_LIB="$(realpath build/libzerocgo_treesitter.so)" \
    ZEROCGO_TREESITTER_GRAMMAR_DIR="$(realpath build/grammars)" \
    CGO_ENABLED=0 go test -v -count=1 ./...

# Run benchmarks
bench: build-native
    ZEROCGO_TREESITTER_LIB="$(realpath build/libzerocgo_treesitter.so)" \
    ZEROCGO_TREESITTER_GRAMMAR_DIR="$(realpath build/grammars)" \
    CGO_ENABLED=0 go test -run='^$' -bench=. -benchmem ./...

# Run full repository verification
check: lint test
