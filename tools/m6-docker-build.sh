#!/usr/bin/env bash
# Docker 镜像构建验证（M6 打包 / §6.15②）：
# 1) 探测可用 registry 镜像（Docker Hub 直连在部分网络不通）→ 写 /etc/docker/daemon.json
# 2) docker build（golang:1.26-alpine 多阶段 → alpine 非 root）
# 3) 起容器 :8440 → healthz / capabilities / 非 root 用户 / 镜像大小
# 用法：wsl -d Ubuntu -- bash <工程路径>/tools/m6-docker-build.sh
set -u
D=/mnt/c/Users/wfsyb/Documents/deepseek-harness/default-workspace/pulse-pro
MIRRORS=(https://docker.m.daocloud.io https://docker.1ms.run https://docker.xuanyuan.me https://dockerproxy.net)
GOOD=""
for m in "${MIRRORS[@]}"; do
  code=$(curl -s -o /dev/null -m 8 -w '%{http_code}' "$m/v2/" 2>/dev/null || echo 000)
  echo "probe $m -> $code"
  # 200/401 都算活（/v2/ 未认证时 401 是正常语义）
  if [ "$code" = "200" ] || [ "$code" = "401" ]; then GOOD="$GOOD,\"$m\""; fi
done
if [ -n "$GOOD" ]; then
  printf '{"registry-mirrors":[%s]}\n' "${GOOD#,}" > /etc/docker/daemon.json
  systemctl restart docker
  sleep 3
  docker info 2>/dev/null | grep -A3 'Registry Mirrors' || true
fi
cd "$D" || exit 1
docker build -t pulsed:v1.0.0 --build-arg VERSION=v1.0.0 . 2>&1 | tail -6 || exit 1
docker rm -f pulse-docker-test >/dev/null 2>&1 || true
docker run -d --name pulse-docker-test -p 8440:8420 pulsed:v1.0.0 -token dockertest >/dev/null
sleep 4
echo "HEALTH:  $(curl -s -m 5 http://127.0.0.1:8440/healthz)"
echo "CAPS:    $(curl -s -m 5 'http://127.0.0.1:8440/api/v1/capabilities?token=dockertest' | head -c 200)"
echo "USER:    $(docker exec pulse-docker-test id)"
echo "IMGSIZE: $(docker image inspect pulsed:v1.0.0 --format '{{.Size}}')"
docker logs pulse-docker-test 2>&1 | head -8
echo DOCKER_BUILD_DONE