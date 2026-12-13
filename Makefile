BINARY := bin/claude-cage
PKG := ./cmd/claude-cage

.PHONY: all build linux install test vet fmt clean

all: build

build:
	go build -trimpath -o $(BINARY) $(PKG)

linux:
	GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o $(BINARY)-linux-amd64 $(PKG)

test:
	go test ./...

vet:
	go vet ./...

fmt:
	gofmt -l -w .

install: linux
	install -d /usr/local/bin /etc/claude-cage /var/lib/claude-cage /var/log/claude-cage
	install -m 0755 $(BINARY)-linux-amd64 /usr/local/bin/claude-cage
	install -m 0755 examples/start-with-resume.sh /usr/local/bin/start-with-resume.sh
	[ -f /etc/claude-cage/config.json ] || install -m 0644 examples/config.json /etc/claude-cage/config.json
	install -m 0644 debian/claude-cage.service /etc/systemd/system/claude-cage.service
	systemctl daemon-reload

clean:
	rm -rf bin
