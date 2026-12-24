# Pulse Pro 镜像（M6 打包发布 / 附录 E.4 服务器场景）
# 构建：docker build -t pulsed:v1.0.0 --build-arg VERSION=v1.0.0 .
# 运行：docker run -p 8420:8420 pulsed:v1.0.0 -token mytoken
FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY web/ ./web/
ARG VERSION=dev
RUN go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/pulsed ./cmd/pulsed

FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata && adduser -D -H pulse
ENV HOME=/data
COPY --from=build /out/pulsed /usr/local/bin/pulsed
RUN mkdir -p /data && chown pulse:pulse /data
USER pulse
WORKDIR /data
VOLUME /data
EXPOSE 8420
ENTRYPOINT ["/usr/local/bin/pulsed"]
CMD ["-addr", "0.0.0.0:8420", "-data", "/data"]
