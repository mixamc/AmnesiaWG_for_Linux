// SPDX-License-Identifier: MIT
#pragma once

#include "language.h"
#include <QComboBox>

inline QString domainMatchText(bool exact) {
    return exact ? ui("Только домен") : ui("Домен и поддомены");
}

inline QComboBox *makeDomainMatchChoice(bool exact, bool supported = true) {
    auto *choice = new QComboBox;
    choice->setObjectName("domainMatch");
    choice->addItem(domainMatchText(false), false);
    choice->addItem(domainMatchText(true), true);
    choice->setCurrentIndex(exact ? 1 : 0);
    choice->setEnabled(supported);
    if (!supported)
        choice->setToolTip(ui("Обновите системный компонент до 0.3.3, чтобы настроить совпадение доменов."));
    return choice;
}
