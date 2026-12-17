#!/usr/bin/env bash
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
mkdir -p dist
tar --exclude=.git --exclude=build --exclude=dist --exclude='*.o' --exclude=third_party/amneziawg-tools/src/wg \
    -czf dist/awgdesktop-1.0.0-source.tar.gz .
echo 'Source archive: dist/awgdesktop-1.0.0-source.tar.gz'
