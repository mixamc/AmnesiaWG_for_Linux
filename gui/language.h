// SPDX-License-Identifier: MIT
#pragma once

#include <QCoreApplication>
#include <QFile>
#include <QJsonDocument>
#include <QJsonObject>

inline QString ui(const char *text) {
    const auto source = QString::fromUtf8(text);
    if (!qApp || qApp->property("uiLanguage").toString() != "en")
        return source;
    static const auto english = []() {
        QFile file(":/i18n/en.json");
        if (!file.open(QIODevice::ReadOnly))
            return QJsonObject{};
        return QJsonDocument::fromJson(file.readAll()).object();
    }();
    return english.value(source).toString(source);
}
