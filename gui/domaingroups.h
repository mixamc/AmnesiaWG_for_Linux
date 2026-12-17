// SPDX-License-Identifier: MIT
#pragma once

#include <QJsonArray>
#include <QStringList>
#include <QWidget>
#include <functional>

class QComboBox;
class QTableWidget;

struct DomainList {
    QStringList domains;
    QString error;
};

DomainList parseDomainList(const QString &text, const QString &separator = {});

class DomainGroups final : public QWidget {
public:
    DomainGroups(bool supported, std::function<QComboBox *(const QString &)> chooseInterface, bool networkSupport = false);
    QJsonArray groups() const { return entries; }
    void load(const QJsonArray &groups);
    void setContext(bool adaptive, int kind);
private:
    QJsonArray entries;
    QTableWidget *table;
    bool supported;
    bool networkSupported;
    bool adaptiveContext = true;
    int category = -1;
    std::function<QComboBox *(const QString &)> chooseInterface;
    void render(int selected = -1);
    void edit(int row);
};
