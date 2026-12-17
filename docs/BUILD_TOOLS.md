# Сборка AmnesiaWG for Linux 1.0.0

Выполняйте команды из корня исходников. Скрипты сборки загружают закреплённые версии `amneziawg-go` и `amneziawg-tools` в `third_party/`. Назначение зависимостей и лицензии перечислены в [THIRD_PARTY.md](../THIRD_PARTY.md).

## Зависимости сборки

Нужны CMake **3.22+**, компилятор C++17, Qt **6.4+** с Widgets, D-Bus и Test, LibArchive, Git, Make, Python 3 и Go **1.26+**. Для интеграционных тестов нужны `dbus-run-session` и утилиты из [гайда по проверкам](VALIDATION.md).

### Arch Linux

В уже обновлённой системе установите недостающие зависимости. `kwindowsystem` нужен для интеграции размытия с KDE и указан в метаданных нативного пакета.

```bash
sudo pacman -S --needed base-devel cmake git go python pkgconf qt6-base qt6-wayland qt6-svg libarchive kwindowsystem dbus
```

### Debian 12 amd64

Debian 12 используется как базовая среда для переносимого AppImage. Go 1.26 или новее установите отдельно и добавьте в `PATH`. Для C++-сборки и упаковки установите:

```bash
sudo apt install build-essential cmake git python3 pkg-config qt6-base-dev qmake6 qt6-wayland libqt6svg6 libxcb1-dev libarchive-dev file dbus-daemon
```

На системе без KF6 приложение может запрашивать эффект размытия через XCB в X11/XWayland, если при сборке доступен XCB.

## Сборка исходников

```bash
./scripts/build.sh
./scripts/licenses.sh
```

Основные файлы в `build/` — `awgdesktop`, `awgd`, `awg-launch`, `amneziawg-go`, `awg` и уведомления `THIRD_PARTY-LICENSES.txt`. Для офлайн-просмотра интерфейса запустите `./build/awgdesktop --demo`.

## Пакет Arch

После сборки выполните:

```bash
./scripts/package-arch.sh
```

Результат на x86_64 — `dist/awgdesktop-1.0.0-1-x86_64.pkg.tar.zst`. Локальная альтернативная сборка описана в `packaging/arch/PKGBUILD`; команду `makepkg -si` запускают из `packaging/arch`.

`scripts/package-deb.sh` и шаблон `packaging/rpm/awgdesktop.spec` предназначены для упаковки под соответствующий дистрибутив. Собирайте бинарники в среде целевого дистрибутива и проверяйте установку отдельно.

## AppImage

Для переносимости собирайте Qt-интерфейс и утилиту `awg` в Debian 12 amd64. Сборка на свежей Arch может подтянуть более новую glibc и C++ ABI. Используйте отдельное дерево сборки для каждого дистрибутива.

1. Выполните сборку исходников и сбор уведомлений в Debian 12.
2. Скачайте x86_64-версии [linuxdeploy](https://github.com/linuxdeploy/linuxdeploy/releases) и [linuxdeploy-plugin-qt](https://github.com/linuxdeploy/linuxdeploy-plugin-qt/releases). Извлеките их с помощью `--appimage-extract` в отдельные каталоги.
3. Поместите извлечённые деревья в `build/tools/linuxdeploy/squashfs-root/` и `build/tools/qt/squashfs-root/` либо укажите абсолютные пути к их `AppRun` через `LINUXDEPLOY` и `QT_DEPLOY_PLUGIN`.
4. Запустите упаковку.

```bash
./scripts/package-appimage.sh
./scripts/test-appimage.sh ./dist/AmneziaWG_Desktop-1.0.0-x86_64.AppImage
```

Упаковка с `--appdir-only` останавливается после подготовки AppDir. Для локальной автономной упаковки можно задать путь к `APPIMAGETOOL` и файл рантайма `APPIMAGE_RUNTIME_FILE`. Smoke-тест запускает образ в отдельной сессии D-Bus с временными пользовательскими данными.

## Файлы публикации

Соберите исходный архив после загрузки закреплённых upstream-компонентов через `build.sh`.

```bash
./scripts/source-archive.sh
cd dist
sha256sum \
  AmneziaWG_Desktop-1.0.0-x86_64.AppImage \
  awgdesktop-1.0.0-1-x86_64.pkg.tar.zst \
  awgdesktop-1.0.0-source.tar.gz > SHA256SUMS-1.0.0
sha256sum -c SHA256SUMS-1.0.0
```

К бинарным файлам приложите соответствующий архив исходников и файл контрольных сумм. Уведомления о лицензиях включаются в пакеты при сборке. Перед публикацией выполните [проверки](VALIDATION.md) и проверьте содержимое исходного архива.
