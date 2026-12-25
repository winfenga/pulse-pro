#!/usr/bin/env bash
# m10-build.sh：M10 全量静态/编译验证（坑 1：GOCACHE/GOPATH 绝对路径；坑 20：脚本文件落盘执行）。
# gofmt / go vet / go build（linux cgo webkit）/ go test / Windows 交叉编译（CGO_ENABLED=0，纯 syscall）。
set -eu
export GOCACHE=/root/.cache/go-build
export GOPATH=/root/go
P=/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro
cd "$P"
echo "== gofmt -l ."; gofmt -l .
echo "== go vet ./..."; go vet ./...
echo "== go build (linux, cgo webkit2gtk-4.1)"; go build -o /tmp/pulsed-m10 ./cmd/pulsed
echo "== go test ./..."; go test ./...
echo "== go build (windows cross, pure syscall)"; GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -o "$P/pulsed-m10.exe" ./cmd/pulsed
echo M10_BUILD_OK