#!/usr/bin/env bash
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
go test -c -o build/routing-tests ./internal/routing
# These interfaces, marks, tables and nft rules exist only in this namespace.
unshare --user --map-root-user --net env AWGDESKTOP_ROUTING_NETNS=yes \
  "$PWD/build/routing-tests" -test.run '^TestRealPolicyNamespace$' -test.v
unshare --user --map-root-user --net env AWGDESKTOP_ROUTING_NETNS=yes \
  "$PWD/build/routing-tests" -test.run '^TestRealPacketRouting$' -test.v
