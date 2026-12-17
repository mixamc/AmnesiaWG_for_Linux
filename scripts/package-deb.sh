#!/usr/bin/env bash
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
root=$PWD
command -v dpkg-deb >/dev/null
mkdir -p dist/deb/DEBIAN
./scripts/stage.sh "$root/dist/deb"
cp packaging/debian/control dist/deb/DEBIAN/control
dpkg-deb --root-owner-group --build dist/deb dist/awgdesktop_1.0.0_amd64.deb
