// SPDX-License-Identifier: MIT
#pragma once
#include <QDBusConnection>
#include <QJsonArray>
#include <QJsonObject>
#include <QWidget>
class QTabWidget; class QTableWidget; class QPushButton; class QLabel;
class QCheckBox; class QComboBox; class QSpinBox; class QLineEdit; class InterfaceOrder; class QVBoxLayout;

class AdaptivePanel final : public QWidget {
public:
    AdaptivePanel(QTabWidget *, const QJsonArray &, const QDBusConnection &, bool, bool, bool, bool);
    QJsonObject config() const;
    void load(const QJsonObject &, const QString &);
    void showPages(bool enabled, bool focus);
    QPushButton *cacheResetButton() const { return clear; }
    QVBoxLayout *priorityLayout() const { return prioritySections; }
    void refresh();
private:
    QTabWidget *tabs;
    QJsonArray interfaces;
    QDBusConnection bus;
    bool demo;
    bool fixedDNSSupported;
    bool pinsSupported;
    bool exactDomainsSupported;
    bool resetting = false;
    QString scope;
    int firstTab, requestNumber=0;
    InterfaceOrder *order;
    QComboBox *hours;
    QSpinBox *timeout,*attempts;
    QCheckBox *allSites,*persist,*retry,*onChange,*allowDirect;
    QTableWidget *chains,*cache;
    QLineEdit *cacheSearch;
    QComboBox *cacheInterface;
    QLabel *notice;
    QPushButton *clear,*forget,*editRouteButton;
    QVBoxLayout *prioritySections;
    QJsonArray pins, cachedEntries;
    int cacheHours = 0;
    bool cacheAvailable = false;
    void editChain(int);
    void setChain(int,const QJsonObject &);
    void editPin(int index, QJsonObject suggestion = {});
    void editSelectedRoute();
    void renderRoutes();
    void filterRoutes();
    void updateForgetButton();
    void erase(const QString &);
};
