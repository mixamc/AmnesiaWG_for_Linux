// SPDX-License-Identifier: MIT
#pragma once
#include "language.h"

#include <QDialog>
#include <QDialogButtonBox>
#include <QPushButton>
#include <functional>
#include <utility>

// Both actions share the same validation and save handler.
inline QDialogButtonBox *makeSaveButtons(QDialog *dialog, std::function<void(bool close)> save)
{
    auto *buttons = new QDialogButtonBox(
        QDialogButtonBox::Save | QDialogButtonBox::Apply | QDialogButtonBox::Cancel, dialog);
    auto *saveButton = buttons->button(QDialogButtonBox::Save);
    auto *applyButton = buttons->button(QDialogButtonBox::Apply);
    saveButton->setText(ui("Сохранить"));
    applyButton->setText(ui("Подтвердить"));
    applyButton->setToolTip(ui("Применить изменения и оставить окно открытым"));
    buttons->button(QDialogButtonBox::Cancel)->setText(ui("Отмена"));
    QObject::connect(buttons, &QDialogButtonBox::rejected, dialog, &QDialog::reject);
    QObject::connect(buttons, &QDialogButtonBox::clicked, dialog,
        [saveButton, applyButton, save = std::move(save)](QAbstractButton *clicked) {
            if (clicked == saveButton || clicked == applyButton)
                save(clicked == saveButton);
        });
    return buttons;
}
