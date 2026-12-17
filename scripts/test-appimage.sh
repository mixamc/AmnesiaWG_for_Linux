#!/usr/bin/env bash
# Offline first run. No host VPN service, installation, or polkit is used.
set -euo pipefail
image=$(realpath -- "${1:?Usage: test-appimage.sh FILE.AppImage}")
scratch=$(mktemp -d)
trap 'rm -rf -- "$scratch"' EXIT
cd "$scratch"
export HOME="$scratch" XDG_CONFIG_HOME="$scratch/config" XDG_DATA_HOME="$scratch/data"
export XDG_RUNTIME_DIR="$scratch/runtime" QT_QPA_PLATFORM=offscreen
mkdir -m700 "$XDG_RUNTIME_DIR"
unset APPIMAGE APPDIR APPIMAGE_EXTRACT_AND_RUN LD_LIBRARY_PATH
export DBUS_SYSTEM_BUS_ADDRESS=unix:path="$scratch/no-host-bus"
"$image" --appimage-extract >/dev/null
app="$scratch/squashfs-root"
for f in usr/share/awgdesktop/install-system.sh usr/lib/systemd/system/awgdesktop.service \
    usr/share/dbus-1/system.d/org.amneziawg.Desktop1.conf usr/lib/modules-load.d/awgdesktop.conf \
    usr/share/dbus-1/system-services/org.amneziawg.Desktop1.service usr/share/polkit-1/actions/org.amneziawg.desktop.policy; do
    [[ -s "$app/$f" ]] || { echo "Missing payload: $f" >&2; exit 1; }
done
[[ -x $app/usr/share/awgdesktop/install-system.sh ]]
for tool in awgd awg-launch amneziawg-go awg; do
    "$app/usr/lib/awgdesktop/$tool" --version
done
"$app/usr/lib/awgdesktop/awg" genkey | "$app/usr/lib/awgdesktop/awg" pubkey >/dev/null
shopt -s globstar
for f in "$app/usr/bin/awgdesktop" "$app"/usr/plugins/**/*.so; do
    deps=$(LC_ALL=C ldd "$f")
    if grep -F 'not found' <<<"$deps" || grep 'libQt6.* => ' <<<"$deps" | grep -vF "$app/"; then
        echo "Unresolved or external Qt dependency: $f" >&2
        exit 1
    fi
done
[[ -e $app/usr/plugins/platforms/libqxcb.so ]]
compgen -G "$app/usr/plugins/platforms/libqwayland*.so" >/dev/null
export APPIMAGE_EXTRACT_AND_RUN=1
dbus-run-session -- "$image" --session-bus --show-window --smoke-test
dbus-run-session -- "$image" --demo --smoke-test
echo "AppImage first launch and bundled tools OK"
