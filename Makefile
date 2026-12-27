VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo "dev")

build:
	go build -buildvcs=false -ldflags "-X main.version=$(VERSION:v%=%)" -o awsctx .

# Run make build first: building here would run go as root under sudo.
install:
	install -m 755 awsctx /usr/local/bin/awsctx

test:
	go test ./...

# The tests build the binary themselves, so the test cache misses code changes.
test-integration:
	go test -count=1 -tags integration ./...
