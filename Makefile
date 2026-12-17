VERSION ?= 2.1.2
LDFLAGS := -s -w -X main.version=$(VERSION)
PREFIX  ?= $(HOME)/.local/bin

.PHONY: build install test vet fmt clean cross

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/nv .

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
	CGO_ENABLED=0 GOOS=linux   GOARCH=amd64          go build -trimpath -ldflags "$(LDFLAGS)" -o dist/nv_linux_amd64 .
	CGO_ENABLED=0 GOOS=linux   GOARCH=arm64          go build -trimpath -ldflags "$(LDFLAGS)" -o dist/nv_linux_arm64 .
	CGO_ENABLED=0 GOOS=linux   GOARCH=arm   GOARM=7  go build -trimpath -ldflags "$(LDFLAGS)" -o dist/nv_linux_arm .
	CGO_ENABLED=0 GOOS=linux   GOARCH=386            go build -trimpath -ldflags "$(LDFLAGS)" -o dist/nv_linux_386 .
	CGO_ENABLED=0 GOOS=linux   GOARCH=riscv64        go build -trimpath -ldflags "$(LDFLAGS)" -o dist/nv_linux_riscv64 .
	CGO_ENABLED=0 GOOS=android GOARCH=arm64          go build -trimpath -ldflags "$(LDFLAGS)" -o dist/nv_android_arm64 .
	CGO_ENABLED=0 GOOS=darwin  GOARCH=amd64          go build -trimpath -ldflags "$(LDFLAGS)" -o dist/nv_darwin_amd64 .
	CGO_ENABLED=0 GOOS=darwin  GOARCH=arm64          go build -trimpath -ldflags "$(LDFLAGS)" -o dist/nv_darwin_arm64 .
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64          go build -trimpath -ldflags "$(LDFLAGS)" -o dist/nv_windows_amd64.exe .
	CGO_ENABLED=0 GOOS=windows GOARCH=arm64          go build -trimpath -ldflags "$(LDFLAGS)" -o dist/nv_windows_arm64.exe .
	CGO_ENABLED=0 GOOS=windows GOARCH=386            go build -trimpath -ldflags "$(LDFLAGS)" -o dist/nv_windows_386.exe .
	CGO_ENABLED=0 GOOS=freebsd GOARCH=amd64          go build -trimpath -ldflags "$(LDFLAGS)" -o dist/nv_freebsd_amd64 .
	CGO_ENABLED=0 GOOS=freebsd GOARCH=arm64          go build -trimpath -ldflags "$(LDFLAGS)" -o dist/nv_freebsd_arm64 .
	CGO_ENABLED=0 GOOS=openbsd GOARCH=amd64          go build -trimpath -ldflags "$(LDFLAGS)" -o dist/nv_openbsd_amd64 .
	CGO_ENABLED=0 GOOS=openbsd GOARCH=arm64          go build -trimpath -ldflags "$(LDFLAGS)" -o dist/nv_openbsd_arm64 .
	CGO_ENABLED=0 GOOS=netbsd  GOARCH=amd64          go build -trimpath -ldflags "$(LDFLAGS)" -o dist/nv_netbsd_amd64 .

clean:
	rm -rf dist
