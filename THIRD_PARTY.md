# Bundled upstream components in AmnesiaWG for Linux 1.0.0

This is an independent Linux client, not an official Amnezia release.

See the [build guide](docs/BUILD_TOOLS.md) for the corresponding source archive
and release files.

| Component | Pinned revision | License | Source |
|---|---|---|---|
| amneziawg-go | `1015ffbe5c7c17b1911521bdd9c8f63b8bfc5c11` | MIT | https://github.com/amnezia-vpn/amneziawg-go |
| amneziawg-tools | `ee0f0a9aa34ff0a0da4b3433b9512781cfe02843` | GPL-2.0 | https://github.com/amnezia-vpn/amneziawg-tools |
| godbus/dbus/v5 | v5.1.0, checksum in go.sum | BSD-2-Clause | https://github.com/godbus/dbus |
| miekg/dns | v1.1.74, checksum in go.sum | BSD-3-Clause | https://github.com/miekg/dns |
| golang.org/x/net | v0.63.0, checksum in go.sum | BSD-3-Clause | https://go.googlesource.com/net |
| golang.org/x/sys | v0.50.0, checksum in go.sum | BSD-3-Clause | https://go.googlesource.com/sys |
| Qt | system version; dynamically linked | Qt open-source distribution terms | https://code.qt.io/cgit/qt/qtbase.git/ |
| libarchive | system version; dynamically linked | BSD and individual file licenses | https://github.com/libarchive/libarchive |

The Go engine's transitive dependencies are pinned by its go.mod/go.sum. Run
`scripts/licenses.sh` after downloading dependencies to collect installed
module notices in `build/THIRD_PARTY-LICENSES.txt`.

`scripts/source-archive.sh` creates a corresponding source archive with the full
pinned AmneziaWG tools and engine sources. Distribute this archive together with
binary releases. This project does not modify either upstream component.

AppImage builds must use a supported baseline distribution, collect Qt and
libarchive notices, and preserve dynamic linking/replacement of these libraries.
An Arch-built binary is not a compatibility guarantee for older distributions.
