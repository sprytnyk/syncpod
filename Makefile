.PHONY: build test check format release clean

VERSION ?= dev
BUILD = CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=$(VERSION)"

build:
	$(BUILD) -o dist/syncpod .

test:
	CGO_ENABLED=0 go test ./...

check: test
	CGO_ENABLED=0 go vet ./...

format:
	gofmt -w ./*.go internal/itunesdb/*.go

release: check
	scripts/build-release.sh dist

clean:
	rm -rf -- dist
