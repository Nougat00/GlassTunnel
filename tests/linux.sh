#!/bin/sh
# The controller against real WireGuard and AmneziaWG servers, in a container
# with networks of its own. Needs Docker.
set -eu
cd "$(dirname "$0")/.."
work=$(mktemp -d); trap 'rm -rf "$work"' EXIT
python3 build.py --for-linux-test "$work" "$(docker version -f '{{.Server.Arch}}')"
printf 'FROM alpine:3\nRUN apk add --no-cache iptables\n' | docker build -q -t glasstunnel-test - >/dev/null
docker run --rm --privileged --network none --device /dev/net/tun -v "$work:/runtime:ro" glasstunnel-test \
  /runtime/test -test.v -test.timeout 120s
