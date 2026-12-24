# Pulse Pro Makefile（M6 打包发布）
VERSION ?= dev
LDFLAGS := -s -w -X main.version=$(VERSION)

build:
	go build -trimpath -ldflags "$(LDFLAGS)" -o pulsed ./cmd/pulsed

test:
	go test ./...

fmt:
	gofmt -l .

vet:
	go vet ./...

check: fmt vet test build

docker:
	docker build -t pulsed:$(VERSION) --build-arg VERSION=$(VERSION) .

run: build
	./pulsed -provider mock -token demo1234

clean:
	rm -f pulsed