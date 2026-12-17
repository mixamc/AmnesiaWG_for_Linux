// SPDX-License-Identifier: MIT
#pragma once

#include "language.h"
#include <QCryptographicHash>
#include <QDBusConnection>
#include <QDBusMessage>
#include <QDBusPendingCallWatcher>
#include <QFile>
#include <QLabel>
#include <QMessageBox>
#include <QPlainTextEdit>
#include <QPushButton>
#include <QStringDecoder>
#include <QTextDocument>
#include <QVBoxLayout>

class HostsEditor final : public QWidget {
public:
    HostsEditor(const QDBusConnection &connection, bool canSave, bool demo)
        : bus(connection), writable(canSave && !demo), preview(demo) {
        setObjectName("systemHostsPage");
        auto *layout = new QVBoxLayout(this);
        auto *path = new QLabel("/etc/hosts");
        path->setTextInteractionFlags(Qt::TextSelectableByMouse);
        layout->addWidget(path);
        auto *note = new QLabel(ui("Общий файл системы для всех режимов. Изменения применяются после подтверждения администратора."));
        note->setWordWrap(true);
        note->setObjectName("muted");
        layout->addWidget(note);
        editor = new QPlainTextEdit;
        editor->setObjectName("systemHostsText");
        editor->setLineWrapMode(QPlainTextEdit::NoWrap);
        editor->setReadOnly(!writable);
        layout->addWidget(editor, 1);
        status = new QLabel;
        status->setTextFormat(Qt::PlainText);
        status->setWordWrap(true);
        status->setObjectName("systemHostsStatus");
        layout->addWidget(status);
        auto *actions = new QHBoxLayout;
        reload = new QPushButton(ui("Перечитать файл"));
        apply = new QPushButton(ui("Применить /etc/hosts"));
        apply->setObjectName("systemHostsApply");
        apply->setEnabled(false);
        actions->addWidget(reload);
        actions->addStretch();
        actions->addWidget(apply);
        layout->addLayout(actions);
        connect(reload, &QPushButton::clicked, this, [this]() { readFile(true); });
        connect(apply, &QPushButton::clicked, this, &HostsEditor::save);
        connect(editor->document(), &QTextDocument::modificationChanged, this, [this](bool changed) {
            apply->setEnabled(writable && !revision.isEmpty() && changed && !busy);
        });
    }

    void activate() {
        if (!loaded)
            readFile(false);
    }

private:
    QDBusConnection bus;
    bool writable, preview, loaded = false, busy = false;
    QPlainTextEdit *editor;
    QLabel *status;
    QPushButton *reload, *apply;
    QString revision;

    void readFile(bool confirm) {
        if (confirm && editor->document()->isModified()
            && QMessageBox::question(this, "/etc/hosts", ui("Отменить несохранённые изменения и перечитать файл?"),
                QMessageBox::Yes | QMessageBox::No, QMessageBox::No) != QMessageBox::Yes)
            return;
        if (preview) {
            editor->setPlainText("127.0.0.1 localhost\n::1 localhost\n");
            status->setText(ui("Демонстрация. Системный файл не изменяется."));
            loaded = true;
            return;
        }
        QFile file("/etc/hosts");
        const auto limit = 512 * 1024;
        if (!file.open(QIODevice::ReadOnly)) {
            status->setText(ui("Не удалось прочитать /etc/hosts."));
            return;
        }
        const auto bytes = file.read(limit + 1);
        QStringDecoder decoder(QStringDecoder::Utf8);
        const auto text = decoder(bytes);
        if (file.error() != QFileDevice::NoError || bytes.size() > limit || decoder.hasError()) {
            status->setText(ui("Для редактора нужен файл UTF-8 размером до 512 КиБ."));
            return;
        }
        revision = QString::fromLatin1(QCryptographicHash::hash(bytes, QCryptographicHash::Sha256).toHex());
        editor->setPlainText(text);
        editor->document()->setModified(false);
        status->setText(writable ? QString{} : ui("Для записи в /etc/hosts обновите системный компонент до 0.3.5."));
        loaded = true;
    }

    void save() {
        if (!writable || busy || revision.isEmpty() || !editor->document()->isModified())
            return;
        busy = true;
        reload->setEnabled(false);
        apply->setEnabled(false);
        editor->setReadOnly(true);
        status->setText(ui("Подтвердите изменение /etc/hosts в системном диалоге."));
        auto request = QDBusMessage::createMethodCall("org.amneziawg.Desktop1", "/org/amneziawg/Desktop1",
            "org.amneziawg.Desktop1", "SaveSystemHosts");
        request.setArguments({revision, editor->toPlainText()});
        auto *watcher = new QDBusPendingCallWatcher(bus.asyncCall(request, 150000), this);
        connect(watcher, &QDBusPendingCallWatcher::finished, this, [this](QDBusPendingCallWatcher *w) {
            const auto reply = w->reply();
            w->deleteLater();
            busy = false;
            reload->setEnabled(true);
            editor->setReadOnly(false);
            if (reply.type() == QDBusMessage::ErrorMessage) {
                status->setText(reply.errorMessage());
                apply->setEnabled(true);
                return;
            }
            revision = reply.arguments().value(0).toString();
            editor->document()->setModified(false);
            status->setText(ui("Файл /etc/hosts сохранён."));
        });
    }
};
