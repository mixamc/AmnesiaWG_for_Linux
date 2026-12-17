// SPDX-License-Identifier: MIT
#pragma once

#include "language.h"
#include <QAbstractItemView>
#include <QComboBox>
#include <QJsonArray>
#include <QJsonObject>
#include <QProxyStyle>
#include <QScreen>
#include <QSettings>

class InterfaceCombo final : public QComboBox {
    class PopupStyle final : public QProxyStyle {
    public:
        int styleHint(StyleHint hint, const QStyleOption *option,
                      const QWidget *widget, QStyleHintReturn *data) const override {
            if (hint == QStyle::SH_ComboBox_Popup)
                return 0;
            return QProxyStyle::styleHint(hint, option, widget, data);
        }
    };
public:
    InterfaceCombo() {
        auto *popupStyle = new PopupStyle;
        popupStyle->setParent(this);
        setStyle(popupStyle);
        setMaxVisibleItems(8);
        view()->setVerticalScrollBarPolicy(Qt::ScrollBarAsNeeded);
    }

    void showPopup() override {
        if (!count())
            return;
        QComboBox::showPopup();
        auto *popup = view()->window();
        if (popup == window() || !screen())
            return;
        const auto area = screen()->availableGeometry();
        const auto origin = mapToGlobal(QPoint(0, 0));
        const int below = area.bottom() - origin.y() - height() + 1;
        const int above = origin.y() - area.top();
        const int row = qMax(fontMetrics().height() + 6, view()->sizeHintForRow(0));
        const int desired = qMin(count(), maxVisibleItems()) * row + 6;
        const bool downward = below >= desired || below >= above;
        const int popupHeight = qMax(1, qMin(desired, downward ? below : above));
        const int popupWidth = qMin(area.width(), qMax(width(), popup->width()));
        const int x = qBound(area.left(), origin.x(), area.right() - popupWidth + 1);
        const int y = downward ? origin.y() + height() : origin.y() - popupHeight;
        popup->setMaximumHeight(popupHeight);
        popup->setGeometry(x, y, popupWidth, popupHeight);
        view()->scrollTo(view()->currentIndex());
    }
};

inline bool knownInterface(const QString &name) {
    return !name.isEmpty() && name != "auto" && name != "vpn" && name != "blocked" && name != "awgd0" && name != "lo";
}

inline bool interfaceShown(const QString &name, const QVariantMap &preferences) {
    if (preferences.contains(name))
        return preferences.value(name).toBool();
    return !name.startsWith("veth") && !name.startsWith("br-") &&
        !name.startsWith("docker") && !name.startsWith("virbr");
}

inline QString interfaceLabel(const QJsonObject &item) {
    return item["name"].toString() + (item["previous"].toBool() ? ui(" · ранее использовался")
        : item["up"].toBool() ? QString{} : ui(" · отключён"));
}

inline void addVisibleInterfaces(QComboBox *choice, const QJsonArray &interfaces) {
    const auto preferences = QSettings().value("routing/interfaceVisibility").toMap();
    for (const auto &value : interfaces) {
        const auto item = value.toObject();
        const auto name = item["name"].toString();
        if (knownInterface(name) && interfaceShown(name, preferences) && choice->findData(name) < 0)
            choice->addItem(interfaceLabel(item), name);
    }
}
