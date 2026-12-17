// SPDX-License-Identifier: MIT
#include "language.h"
#include "startup.h"
#include <QCoreApplication>
#include <QDir>
#include <QFile>
#include <QFileInfo>
#include <QSaveFile>
#include <QStandardPaths>

void Startup::configurePlatform() {
    // Custom tray widgets cannot be exported through StatusNotifier's native
    // menu protocol. A Wayland client also cannot grab a popup using input
    // delivered to Plasma's tray rather than its own surface. Prefer XWayland
    // when it is available; preserve an explicit user platform selection.
    if(!qEnvironmentVariableIsSet("QT_QPA_PLATFORM")&&qEnvironmentVariable("XDG_SESSION_TYPE")=="wayland"&&!qEnvironmentVariableIsEmpty("DISPLAY"))
    {qputenv("QT_QPA_PLATFORM","xcb;wayland");qputenv("AWGDESKTOP_QPA_AUTOMATIC","1");}
}

QString Startup::autostartPath() {
    return QStandardPaths::writableLocation(QStandardPaths::GenericConfigLocation)+"/autostart/org.amneziawg.Desktop.desktop";
}

bool Startup::autostartEnabled() {
    QFile file(autostartPath());
    if(!file.open(QIODevice::ReadOnly))return false;
    for(const auto &line:file.readAll().split('\n')){
        if(line.trimmed()=="Hidden=true"||line.trimmed()=="X-GNOME-Autostart-enabled=false")return false;
    }
    return true;
}

QString Startup::desktopEntry(const QString &executable,const QString &icon) {
    // Exec is not a shell command. Escape its quoted argument, then the desktop
    // entry's string value. Percent field codes must also remain literal.
    if(!QDir::isAbsolutePath(executable)||executable.contains('=')||executable.contains('\n')||executable.contains('\r'))return {};
    QString quoted;
    for(const auto c:executable){
        if(c=='\\'||c=='"'||c=='`'||c=='$')quoted+='\\';
        quoted+=c;
        if(c=='%')quoted+='%';
    }
    quoted.replace("\\","\\\\");
    quoted.replace('\t',"\\t");
    QString iconValue=icon;iconValue.replace("\\","\\\\");iconValue.replace('\n',"\\n");iconValue.replace('\r',"\\r");iconValue.replace('\t',"\\t");
    return "[Desktop Entry]\nType=Application\nName=AmneziaWG Desktop\n"
           "Comment=Open AmneziaWG Desktop after login\nExec=\""+quoted+"\" --autostart\n"
           "Icon="+iconValue+"\nTerminal=false\nX-GNOME-Autostart-enabled=true\n";
}

bool Startup::setAutostart(bool enabled,QString *error) {
    const auto path=autostartPath();
    if(!enabled){
        if(!QFile::exists(path)||QFile::remove(path))return true;
        *error=ui("Не удалось удалить запись автозапуска.");return false;
    }
    // APPIMAGE points to the durable file; applicationFilePath inside an
    // AppImage points to a temporary mount that disappears after logout.
    QString executable=qEnvironmentVariable("APPIMAGE");
    if(executable.isEmpty())executable=QCoreApplication::applicationFilePath();
    const auto iconPath=QStandardPaths::writableLocation(QStandardPaths::GenericDataLocation)+"/awgdesktop/icon.png";
    const auto entry=desktopEntry(executable,iconPath);
    if(entry.isEmpty()||!QFileInfo(executable).isExecutable()){
        *error=ui("Не удалось сохранить путь запуска. Поместите AppImage в постоянную папку; путь не должен содержать знак = или перевод строки.");return false;
    }
    if(!QDir().mkpath(QFileInfo(path).absolutePath())){
        *error=ui("Не удалось создать папку автозапуска.");return false;
    }
    // Keep the launcher icon outside the temporary AppImage mount as well.
    QFile sourceIcon(":/assets/awgdesktop.png");QSaveFile iconFile(iconPath);
    if(!QDir().mkpath(QFileInfo(iconPath).absolutePath())||!sourceIcon.open(QIODevice::ReadOnly)||!iconFile.open(QIODevice::WriteOnly)){
        *error=ui("Не удалось сохранить иконку автозапуска.");return false;
    }
    const auto iconData=sourceIcon.readAll();
    if(iconFile.write(iconData)!=iconData.size()||!iconFile.commit()){
        *error=ui("Не удалось сохранить иконку автозапуска.");return false;
    }
    QSaveFile file(path);
    const auto data=entry.toUtf8();
    if(!file.open(QIODevice::WriteOnly)||file.write(data)!=data.size()||!file.commit()){
        *error=ui("Не удалось сохранить запись автозапуска: ")+file.errorString();return false;
    }
    return true;
}

bool Startup::shouldHideWindow(bool requested,bool trayAvailable) {
    return requested&&trayAvailable;
}
