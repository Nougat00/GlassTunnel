#!/bin/sh
# The controller against real WireGuard and AmneziaWG servers, in a container
# with networks of its own. Needs Docker on arm64.
set -eu
cd "$(dirname "$0")/.."
work=$(mktemp -d); trap 'rm -rf "$work"' EXIT
arch=$(docker version -f '{{.Server.Arch}}'); [ "$arch" = arm64 ] || { echo "needs an arm64 Docker"; exit 1; }
export CGO_ENABLED=0 GOOS=linux GOARCH=arm64
(cd backend && go build -o "$work/glasstunnel" . && go test -tags integration -c -o "$work/test" .)
printf 'FROM alpine:3\nRUN apk add --no-cache iptables\n' | docker build -q -t glasstunnel-test - >/dev/null
docker run --rm --privileged --network none --device /dev/net/tun -v "$work:/runtime:ro" glasstunnel-test \
  /runtime/test -test.v -test.timeout 120s
