VERSION ?= 2.0.0
LDFLAGS := -s -w -X main.version=$(VERSION)
PREFIX  ?= $(HOME)/.local/bin

.PHONY: build install test vet fmt clean cross

build:
	go build -ldflags "$(LDFLAGS)" -o dist/nv .

install: build
	mkdir -p $(PREFIX)
	install -m 0755 dist/nv $(PREFIX)/nv
	rm -rf dist

test:
	go test -race ./...

vet:
	go vet ./...

fmt:
	gofmt -w .

cross:
	mkdir -p dist
	GOOS=linux   GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o dist/nv_linux_amd64 .
	GOOS=linux   GOARCH=arm64 go build -ldflags "$(LDFLAGS)" -o dist/nv_linux_arm64 .
	GOOS=darwin  GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o dist/nv_darwin_amd64 .
	GOOS=darwin  GOARCH=arm64 go build -ldflags "$(LDFLAGS)" -o dist/nv_darwin_arm64 .
	GOOS=windows GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o dist/nv_windows_amd64.exe .
	GOOS=windows GOARCH=arm64 go build -ldflags "$(LDFLAGS)" -o dist/nv_windows_arm64.exe .

clean:
	rm -rf dist
