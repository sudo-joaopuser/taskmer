VERSION ?= dev
FLAGS = -trimpath -ldflags "-s -w -X main.version=$(VERSION)"

.PHONY: build test install licenses demo clean

# Both Linux builds and their checksums, as published in a release.
build:
	mkdir -p dist
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build $(FLAGS) -o dist/taskmer-linux-amd64 ./cmd/taskmer
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build $(FLAGS) -o dist/taskmer-linux-arm64 ./cmd/taskmer
	cd dist && sha256sum taskmer-linux-amd64 taskmer-linux-arm64 > checksums.txt

test:
	go vet ./...
	go test -race ./...

# Installs for the current user, without sudo.
install:
	mkdir -p $(HOME)/.local/bin
	CGO_ENABLED=0 go build $(FLAGS) -o $(HOME)/.local/bin/taskmer ./cmd/taskmer

# Run it after changing dependencies.
licenses:
	./scripts/licenses.sh

clean:
	rm -rf dist

# Records the animations of the README. The Fastfetch one needs the internet.
demo: build
	go run ./scripts/demo dist/taskmer-linux-amd64 assets
