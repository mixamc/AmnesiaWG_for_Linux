#!/usr/bin/env bash
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
root=$PWD
mkdir -p dist/arch
./scripts/stage.sh "$root/dist/arch"
cp packaging/arch/.PKGINFO dist/arch/.PKGINFO
sed -i "s/^size = .*/size = $(du -sb dist/arch/usr | cut -f1)/; s/^arch = .*/arch = $(uname -m)/" dist/arch/.PKGINFO
printf 'builddate = %s\npackager = AmneziaWG Desktop local build\n' "$(date +%s)" >> dist/arch/.PKGINFO
tar --owner=0 --group=0 --zstd -C dist/arch -cf "dist/awgdesktop-1.0.0-1-$(uname -m).pkg.tar.zst" .PKGINFO usr
echo "Package: dist/awgdesktop-1.0.0-1-$(uname -m).pkg.tar.zst"
