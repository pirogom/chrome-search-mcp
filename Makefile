BINARY := chrome-search-mcp
DIST_DIR := dist

.PHONY: all build test clean build-all

all: build

build:
	CGO_ENABLED=0 go build -o $(DIST_DIR)/$(BINARY) ./cmd/chrome-search-mcp

build-all:
	@mkdir -p $(DIST_DIR)
	CGO_ENABLED=0 GOOS=darwin  GOARCH=arm64 go build -o $(DIST_DIR)/$(BINARY)-darwin-arm64 ./cmd/chrome-search-mcp
	CGO_ENABLED=0 GOOS=darwin  GOARCH=amd64 go build -o $(DIST_DIR)/$(BINARY)-darwin-amd64 ./cmd/chrome-search-mcp
	CGO_ENABLED=0 GOOS=linux   GOARCH=amd64 go build -o $(DIST_DIR)/$(BINARY)-linux-amd64 ./cmd/chrome-search-mcp
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o $(DIST_DIR)/$(BINARY)-windows-amd64.exe ./cmd/chrome-search-mcp

test:
	go test -v -race ./...

clean:
	rm -rf $(DIST_DIR)
