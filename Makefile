BINARY := bin/qnotesd

.PHONY: build test install install-start uninstall

build:
	go build -o $(BINARY) ./cmd/qnotesd

test:
	go test ./...

install: build
	$(BINARY) install --all --binary "$(CURDIR)/$(BINARY)"

install-start: build
	$(BINARY) install --all --enable --start --binary "$(CURDIR)/$(BINARY)"

uninstall:
	$(BINARY) uninstall --all
