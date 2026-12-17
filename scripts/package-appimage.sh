#!/usr/bin/env bash
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
root=$PWD
linuxdeploy=${LINUXDEPLOY:-$root/build/tools/linuxdeploy/squashfs-root/AppRun}
qtplugin=${QT_DEPLOY_PLUGIN:-$root/build/tools/qt/squashfs-root/AppRun}
[[ -x $linuxdeploy && -x $qtplugin ]] || { echo 'Set LINUXDEPLOY and QT_DEPLOY_PLUGIN to extracted official linuxdeploy tools.' >&2; exit 1; }
if [[ -d $root/dist/AmneziaWG.AppDir ]]; then mv "$root/dist/AmneziaWG.AppDir" "$root/build/AppDir.previous.$(date +%s)"; fi
./scripts/stage.sh "$root/dist/AmneziaWG.AppDir"
QT_QPA_PLATFORM=offscreen build/awgdesktop --write-icon "$root/dist/AmneziaWG.AppDir/awgdesktop.png"
export REAL_QMAKE=${QMAKE:-/usr/bin/qmake6}
qt_plugins=$("$REAL_QMAKE" -query QT_INSTALL_PLUGINS)
export MINIMAL_QT_PLUGIN_DIR
MINIMAL_QT_PLUGIN_DIR=$(mktemp -d "$root/build/qt-plugins.XXXXXX")
trap 'rm -rf -- "$MINIMAL_QT_PLUGIN_DIR"' EXIT
# Only include formats used by this application; third-party KDE image plugins
# can depend on codecs that are deliberately absent from a minimal installation.
for group in platforms imageformats iconengines xcbglintegrations wayland-shell-integration wayland-decoration-client wayland-graphics-integration-client kf6/kwindowsystem; do
    mkdir -p "$MINIMAL_QT_PLUGIN_DIR/$group"
    for file in "$qt_plugins/$group/"*.so; do
        [[ -f $file ]] || continue
        name=$(basename -- "$file")
        case $group/$name in
            platforms/libqxcb.so|platforms/libqwayland*.so|platforms/libqoffscreen.so|imageformats/libqsvg.so|imageformats/libqico.so|imageformats/libqjpeg.so|iconengines/*|xcbglintegrations/*|wayland-shell-integration/*|wayland-decoration-client/*|wayland-graphics-integration-client/*|kf6/kwindowsystem/*)
                ln -sf -- "$file" "$MINIMAL_QT_PLUGIN_DIR/$group/$name";;
        esac
    done
done
export QMAKE="$root/scripts/qmake-deploy.sh"
export NO_STRIP=1
"$linuxdeploy" --appdir "$root/dist/AmneziaWG.AppDir" --executable build/awgdesktop --desktop-file assets/awgdesktop.desktop --icon-file build/awgdesktop.png
"$qtplugin" --appdir "$root/dist/AmneziaWG.AppDir"
# Include Wayland, offscreen verification, SVG icons and KDE blur backends even
# when linuxdeploy's defaults only select the XCB platform plugin.
for group in platforms iconengines imageformats wayland-shell-integration wayland-decoration-client wayland-graphics-integration-client kf6/kwindowsystem; do
    mkdir -p "$root/dist/AmneziaWG.AppDir/usr/plugins/$group"
    for file in "$MINIMAL_QT_PLUGIN_DIR/$group/"*.so; do
        [[ -f $file ]] || continue
        cp -L -- "$file" "$root/dist/AmneziaWG.AppDir/usr/plugins/$group/"
    done
done
appdir="$root/dist/AmneziaWG.AppDir"
# linuxdeploy only scans the immediate children of a directory. Qt's plugins
# live one or two levels deeper and may use separate libraries (QtWayland).
plugin_args=()
while IFS= read -r -d '' plugin; do
    plugin_args+=(--deploy-deps-only "$plugin")
done < <(find "$appdir/usr/plugins" -type f -name '*.so' -print0)
# X11 session management is optional on minimal desktops. Debian's Qt XCB
# plugin links to it, and linuxdeploy normally excludes these libraries.
while read -r name arrow path rest; do
    case $name in
        libSM.so.6|libICE.so.6|libuuid.so.1)
            [[ $arrow == '=>' && -f $path ]] || exit 1
            install -m755 "$path" "$appdir/usr/lib/$name";;
    esac
done < <(LC_ALL=C ldd "$appdir/usr/plugins/platforms/libqxcb.so")
"$linuxdeploy" --appdir "$appdir" "${plugin_args[@]}"
# The installed helpers run outside the image. Keep the original binaries
# instead of linuxdeploy's rewritten copies with AppDir-specific search paths.
for name in awgd awg-launch awg amneziawg-go; do
    install -m755 "build/$name" "$appdir/usr/lib/awgdesktop/$name"
done
rm -f -- "$appdir/AppRun"
install -m755 packaging/AppRun "$appdir/AppRun"
if [[ -f /etc/debian_version ]]; then
    notices="$appdir/usr/share/licenses/awgdesktop/debian"
    for package in libqt6core6 libqt6svg6 libqt6waylandclient6 libarchive13 libarchive13t64; do
        if [[ -f /usr/share/doc/$package/copyright ]]; then
            install -Dm644 "/usr/share/doc/$package/copyright" "$notices/$package.txt"
        fi
    done
    for license in GPL-3 LGPL-3; do
        install -Dm644 "/usr/share/common-licenses/$license" "$notices/$license"
    done
fi
if [[ ${1:-} == --appdir-only ]]; then exit 0; fi
export VERSION=1.0.0
export OUTPUT="$root/dist/AmneziaWG_Desktop-1.0.0-$(uname -m).AppImage"
export ARCH=$(uname -m)
export APPIMAGE_EXTRACT_AND_RUN=1
if [[ -n ${APPIMAGETOOL:-} ]]; then
    runtime=()
    if [[ -n ${APPIMAGE_RUNTIME_FILE:-} ]]; then runtime=(--runtime-file "$APPIMAGE_RUNTIME_FILE"); fi
    "$APPIMAGETOOL" "${runtime[@]}" "$appdir" "$OUTPUT"
else
    "$linuxdeploy" --appdir "$appdir" --output appimage
fi
./scripts/test-appimage.sh "$OUTPUT"
echo "AppImage: $OUTPUT"
