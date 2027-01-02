# Short names for the Go build script, which also works without make.
.PHONY: build dist-build test

build:
	go run ./scripts/build

# Release archives with version and build number in out/dist/
dist-build:
	go run ./scripts/build dist

test:
	go test ./...
