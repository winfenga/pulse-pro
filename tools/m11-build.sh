#!/usr/bin/env bash
# M11/M12 构建：gofmt + vet + build（linux 原生 + windows 交叉）
set -u
D=/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro
cd "$D" || exit 1
export GOCACHE=/root/.cache/go-build
export GOPATH=/root/go
echo "== gofmt =="
gofmt -w cmd internal
gofmt -l . | grep -v wix311 || true
echo "== vet =="
go vet ./... 2>&1
echo "== build linux =="
go build -o /tmp/pulsed ./cmd/pulsed && go build -o /tmp/pulsecast ./cmd/pulsecast && echo "BUILD_LINUX_OK"
echo "== build windows (cross) =="
GOOS=windows GOARCH=amd64 go build -o "$D/pulsed-m11.exe" ./cmd/pulsed && \
GOOS=windows GOARCH=amd64 go build -o "$D/pulsecast-m11.exe" ./cmd/pulsecast && echo "BUILD_WIN_OK"
echo "== go mod tidy check =="
go mod tidy && grep -c "indirect" go.mod && cat go.mod
echo "== done =="
