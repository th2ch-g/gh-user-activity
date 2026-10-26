BINARY := gh-user-activity

.PHONY: all build test vet fmt fmt-check tidy check install uninstall clean help

all: build

build:
	go build -o $(BINARY) .

test:
	go test ./...

vet:
	go vet ./...

fmt:
	gofmt -w .

fmt-check:
	@files=$$(gofmt -l .); \
	if [ -n "$$files" ]; then \
		printf 'gofmt needed:\n%s\n' "$$files"; exit 1; \
	fi

tidy:
	go mod tidy

check: fmt-check vet test build

install: build
	gh extension install . --force

uninstall:
	gh extension remove user-activity

clean:
	rm -f $(BINARY) $(BINARY).exe
	rm -rf dist/

help:
	@printf '%s\n' \
	  'Targets:' \
	  '  build       build the extension binary' \
	  '  test        run Go tests' \
	  '  vet         run go vet' \
	  '  fmt         apply gofmt' \
	  '  fmt-check   check Go formatting' \
	  '  tidy        update module dependencies' \
	  '  check       format, vet, test, and build' \
	  '  install     install from this checkout' \
	  '  uninstall   remove the installed extension' \
	  '  clean       remove built artifacts'
