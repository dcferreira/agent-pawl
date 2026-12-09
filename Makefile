.PHONY: build test test-race install fmt fmt-check vet staticcheck test-install test-release-checks test-launcher check

# Output goes to dist/, not bin/: bin/ is a committed plugin directory
# (bin/pawl is the plugin's launcher script), so a compiled binary must not
# land there.
build:
	go build -o dist/pawl ./cmd/pawl

test:
	go test ./...

test-race:
	go test -race ./...

install:
	go install ./cmd/pawl

fmt:
	go fmt ./...

fmt-check:
	@files=$$(gofmt -l .); \
	if [ -n "$$files" ]; then \
		echo "not gofmt'd:"; echo "$$files"; exit 1; \
	fi

vet:
	go vet ./...

# Pinned here rather than assumed on PATH, so a fresh clone needs only Go.
# The pin must read the export data of the Go toolchain in use: v0.8.1 could
# not read go1.27.2+'s ("export data version 5 is greater than maximum
# supported version 4"); v0.8.2 can. Bump it when a new Go release breaks it.
staticcheck:
	go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./...

# Unit-tests install.sh's pure logic (OS/arch detection, asset naming,
# version handling, checksum parsing) by sourcing it — no network, no
# bats or other extra tooling, just plain shell assertions.
test-install:
	bash scripts/test-install.sh

# Unit-tests the release-management check scripts (scripts/release/) against
# throwaway git fixture repos — no network, no GitHub API. See
# docs/releasing.md.
test-release-checks:
	bash scripts/release/test-checks.sh

# Tests bin/pawl, the plugin launcher (bundled-binary exec, platform
# mapping, PATH fallback and its recursion guard), with stubbed uname and
# throwaway plugin trees — no network.
test-launcher:
	bash scripts/test-launcher.sh

check: fmt vet test test-install test-release-checks test-launcher
