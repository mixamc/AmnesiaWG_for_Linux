#!/usr/bin/env bash
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
go test -c -o build/engine-tests ./internal/engine
# All ip/nft mutations are confined to this newly created network namespace.
unshare --user --map-root-user --net env AWGDESKTOP_ISOLATED_NETNS=yes "$PWD/build/engine-tests" -test.run '^TestRealFirewall$' -test.v

unshare --user --map-root-user --net env AWGDESKTOP_ISOLATED_NETNS=yes "$PWD/build/engine-tests" -test.run '^TestRealRuleRecovery$' -test.v
