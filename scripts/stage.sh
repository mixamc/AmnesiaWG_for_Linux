#!/usr/bin/env bash
# Assemble a package tree without root and without changing the host network.
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
stage=${1:?Usage: stage.sh ABSOLUTE_DESTDIR}
[[ $stage == /* && $stage != / ]] || { echo 'DESTDIR must be an absolute non-root path' >&2; exit 2; }
install -Dm755 build/awgdesktop "$stage/usr/bin/awgdesktop"
for name in awgd amneziawg-go awg awg-launch; do install -Dm755 "build/$name" "$stage/usr/lib/awgdesktop/$name"; done
install -Dm644 packaging/awgdesktop.service "$stage/usr/lib/systemd/system/awgdesktop.service"
install -Dm644 packaging/awgdesktop-modules.conf "$stage/usr/lib/modules-load.d/awgdesktop.conf"
install -Dm644 packaging/org.amneziawg.Desktop1.conf "$stage/usr/share/dbus-1/system.d/org.amneziawg.Desktop1.conf"
install -Dm644 packaging/org.amneziawg.Desktop1.service "$stage/usr/share/dbus-1/system-services/org.amneziawg.Desktop1.service"
install -Dm644 packaging/org.amneziawg.desktop.policy "$stage/usr/share/polkit-1/actions/org.amneziawg.desktop.policy"
install -Dm644 assets/awgdesktop.desktop "$stage/usr/share/applications/awgdesktop.desktop"
rm -f -- "$stage/usr/share/icons/hicolor/scalable/apps/awgdesktop.svg"
install -Dm644 build/awgdesktop.png "$stage/usr/share/icons/hicolor/256x256/apps/awgdesktop.png"
install -Dm755 scripts/install-system.sh "$stage/usr/share/awgdesktop/install-system.sh"
docdir="$stage/usr/share/doc/awgdesktop"
for doc in README.md LICENSE THIRD_PARTY.md docs/*.md docs/screenshots/*.png; do
    install -Dm644 "$doc" "$docdir/$doc"
done
install -Dm644 LICENSE "$stage/usr/share/licenses/awgdesktop/LICENSE"
install -Dm644 third_party/amneziawg-go/LICENSE "$stage/usr/share/licenses/awgdesktop/amneziawg-go.txt"
install -Dm644 third_party/amneziawg-tools/COPYING "$stage/usr/share/licenses/awgdesktop/amneziawg-tools.txt"
install -Dm644 build/THIRD_PARTY-LICENSES.txt "$stage/usr/share/licenses/awgdesktop/THIRD_PARTY-LICENSES.txt"
