#pragma once
#include <QByteArray>
#include <QList>
#include <QString>
#include <utility>

using ConfigFiles = QList<std::pair<QString,QByteArray>>;
ConfigFiles readConfigs(const QString &path);
void writeConfigs(const QString &path, const ConfigFiles &files);
