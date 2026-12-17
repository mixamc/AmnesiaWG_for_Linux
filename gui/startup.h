#pragma once
#include <QString>

namespace Startup {
void configurePlatform();
QString autostartPath();
bool autostartEnabled();
QString desktopEntry(const QString &executable,const QString &icon="awgdesktop");
bool setAutostart(bool enabled,QString *error);
bool shouldHideWindow(bool requested,bool trayAvailable);
}
