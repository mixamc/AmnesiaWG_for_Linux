#!/usr/bin/env bash
# Installs trusted local build/package files. Use the distro package when possible.
set -euo pipefail
export PATH=/usr/bin:/usr/sbin:/bin:/sbin
[[ $EUID -eq 0 ]] || { echo 'Запустите установку с правами администратора (sudo / pkexec).' >&2; exit 1; }
if [[ ${1:-} == --bundle ]]; then
    source_dir=$(realpath -- "${2:?Missing AppDir}")
else
    project_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
    source_dir=$project_dir/dist/stage
fi
helpers=(awgd amneziawg-go awg awg-launch)
metadata=(
    usr/lib/systemd/system/awgdesktop.service
    usr/lib/modules-load.d/awgdesktop.conf
    usr/share/dbus-1/system.d/org.amneziawg.Desktop1.conf
    usr/share/dbus-1/system-services/org.amneziawg.Desktop1.service
    usr/share/polkit-1/actions/org.amneziawg.desktop.policy
)
for relative in "${helpers[@]/#/usr/lib/awgdesktop/}" "${metadata[@]}"; do
    file="$source_dir/$relative"
    [[ -f $file && -s $file && ! -L $file ]] || { echo "В комплекте отсутствует или повреждён файл $relative. Загрузите полную сборку." >&2; exit 1; }
done
missing=()
for tool in systemctl ip nft pkexec; do
    command -v "$tool" >/dev/null || missing+=("$tool")
done
if ((${#missing[@]})); then
    echo "Не найдены системные команды: ${missing[*]}. Проверьте systemd, iproute2 (Fedora: iproute), nftables и polkit с pkexec." >&2
    exit 1
fi
[[ -d /run/systemd/system ]] || { echo 'Для VPN требуется запущенный systemd.' >&2; exit 1; }
tun_ready() { [[ -c /dev/net/tun ]] && (exec 3<>/dev/net/tun) 2>/dev/null; }
if ! tun_ready; then
    command -v modprobe >/dev/null || { echo 'Для загрузки tun требуется modprobe из пакета kmod.' >&2; exit 1; }
    modprobe tun || { echo 'Не удалось загрузить tun. После обновления ядра перезагрузите компьютер: версия работающего ядра должна совпадать с установленными модулями.' >&2; exit 1; }
fi
tun_ready || { echo 'Недоступен /dev/net/tun. Включите поддержку TUN в системе.' >&2; exit 1; }
if systemctl is-active --quiet awgdesktop.service; then
    systemctl stop awgdesktop.service
fi
install -d -m755 /usr/lib/awgdesktop
for name in "${helpers[@]}"; do install -m755 "$source_dir/usr/lib/awgdesktop/$name" "/usr/lib/awgdesktop/$name"; done
for relative in "${metadata[@]}"; do
    install -Dm644 "$source_dir/$relative" "/$relative"
done
if [[ ${1:-} != --bundle ]]; then
    install -Dm755 "$source_dir/usr/bin/awgdesktop" /usr/bin/awgdesktop
    install -Dm644 "$source_dir/usr/share/applications/awgdesktop.desktop" /usr/share/applications/awgdesktop.desktop
    install -Dm644 "$source_dir/usr/share/icons/hicolor/256x256/apps/awgdesktop.png" /usr/share/icons/hicolor/256x256/apps/awgdesktop.png
    rm -f -- /usr/share/icons/hicolor/scalable/apps/awgdesktop.svg
fi
systemctl daemon-reload
systemctl reload dbus.service 2>/dev/null || true
systemctl enable --now awgdesktop.service
echo 'Системный компонент AmneziaWG Desktop установлен.'
