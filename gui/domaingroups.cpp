// SPDX-License-Identifier: MIT
#include "language.h"
#include "domaingroups.h"
#include "dialogbuttons.h"
#include "domainmatch.h"
#include <QCheckBox>
#include <QComboBox>
#include <QFile>
#include <QFileDialog>
#include <QFormLayout>
#include <QHeaderView>
#include <QJsonObject>
#include <QLabel>
#include <QLineEdit>
#include <QPlainTextEdit>
#include <QRegularExpression>
#include <QSet>
#include <QStringDecoder>
#include <QTableWidget>
#include <QUrl>
#include <QVBoxLayout>
#include <algorithm>
#include <array>
#include <arpa/inet.h>

namespace {
constexpr qsizetype maxBytes = 256 * 1024;
constexpr qsizetype maxDomains = 512;
constexpr int maxGroups = 32;

QLabel *description(const QString &text) {
    auto *label = new QLabel(text);
    label->setTextFormat(Qt::PlainText);
    label->setWordWrap(true);
    label->setObjectName("muted");
    return label;
}

DomainList parseNetworks(const QString &text) {
    if (text.size() > maxBytes)
        return {{}, ui("Список превышает 256 КиБ.")};
    DomainList result;
    const auto fields = text.split(QRegularExpression("[,;|\\t\\r\\n]"));
    for (qsizetype i = 0; i < fields.size(); ++i) {
        const auto value = fields[i].trimmed();
        if (value.isEmpty())
            continue;
        const auto parts = value.split('/');
        const auto address = parts[0].toLatin1();
        const int family = address.contains(':') ? AF_INET6 : AF_INET;
        const int size = family == AF_INET6 ? 16 : 4;
        std::array<unsigned char, 16> bytes{};
        bool prefixOK = true;
        const int prefix = parts.size() == 2 ? parts[1].toInt(&prefixOK) : size * 8;
        static const QRegularExpression digits("^[0-9]+$");
        if (parts.size() > 2 || !prefixOK || (parts.size() == 2 && !digits.match(parts[1]).hasMatch())
            || prefix < 0 || prefix > size * 8 || address.contains('\0')
            || inet_pton(family, address.constData(), bytes.data()) != 1
            || (family == AF_INET6 && std::all_of(bytes.begin(), bytes.begin()+10, [](auto byte) { return byte == 0; })
                && bytes[10] == 255 && bytes[11] == 255))
            return {{}, ui("Поле %1 содержит недопустимый IP или подсеть «%2».").arg(i + 1).arg(value.left(100))};
        for (int bit = prefix; bit < size * 8; ++bit)
            bytes[bit / 8] &= static_cast<unsigned char>(~(0x80 >> (bit % 8)));
        char canonical[INET6_ADDRSTRLEN]{};
        inet_ntop(family, bytes.data(), canonical, sizeof(canonical));
        const auto network = QString::fromLatin1(canonical) + "/" + QString::number(prefix);
        if (!result.domains.contains(network))
            result.domains.append(network);
        if (result.domains.size() > maxDomains)
            return {{}, ui("В одном наборе разрешено не более 512 записей в группах.")};
    }
    return result;
}
}

DomainList parseDomainList(const QString &text, const QString &separator) {
    static const QRegularExpression hostname(
        "^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\\.)+[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$");
    static const QRegularExpression numeric("^[0-9.]+$");
    static const QRegularExpression validNameCharacters("^[a-zA-Z0-9.-]+$");
    if (text.size() > maxBytes)
        return {{}, ui("Список превышает 256 КиБ.")};
    if (separator.size() > 16 || (!separator.isEmpty() && validNameCharacters.match(separator).hasMatch()))
        return {{}, ui("Выберите разделитель со знаком, которого нет в имени домена.")};
    const auto pattern = separator.isEmpty() ? QString("[,;|\\t\\r\\n]")
        : QRegularExpression::escape(separator) + "|[,;|\\t\\r\\n]";
    auto fields = text.split(QRegularExpression(pattern));
    if (!fields.isEmpty() && fields[0].startsWith(QChar(0xfeff)))
        fields[0].remove(0, 1);
    DomainList result;
    QSet<QString> seen;
    for (qsizetype i = 0; i < fields.size(); ++i) {
        auto value = fields[i].trimmed();
        if (value.size() >= 2 && value.startsWith('"') && value.endsWith('"'))
            value = value.mid(1, value.size() - 2).trimmed();
        if (value.isEmpty())
            continue;
        const auto shown = value.left(100);
        if (value.startsWith("*."))
            value.remove(0, 2);
        if (value.endsWith('.'))
            value.chop(1);
        const bool clean = std::none_of(value.cbegin(), value.cend(), [](QChar c) {
            return c.isSpace() || !c.isPrint();
        });
        const auto host = clean ? QString::fromLatin1(QUrl::toAce(value)).toLower() : QString{};
        if (host.size() > 253 || !hostname.match(host).hasMatch() || numeric.match(host).hasMatch())
            return {{}, QString(ui("Поле %1 содержит недопустимый домен «%2».")).arg(i + 1).arg(shown)};
        if (!seen.contains(host)) {
            seen.insert(host);
            result.domains.append(host);
            if (result.domains.size() > maxDomains)
                return {{}, ui("В одном наборе разрешено не более 512 доменов в группах.")};
        }
    }
    return result;
}

DomainGroups::DomainGroups(bool supported, std::function<QComboBox *(const QString &)> chooseInterface, bool networkSupport)
    : supported(supported), networkSupported(networkSupport), chooseInterface(std::move(chooseInterface)) {
    auto *layout = new QVBoxLayout(this);
    layout->addWidget(description(supported
        ? ui("Группа направляет домены и IP через выбранный интерфейс.")
        : ui("Обновите системный компонент до 0.3.3, чтобы использовать группы.")));
    table = new QTableWidget(0, 7, this);
    table->setObjectName("domainGroupsTable");
    table->setHorizontalHeaderLabels({ui("Состояние"), ui("Группа"), ui("Выходной интерфейс"), ui("Домены"), "IP", ui("Совпадение имени"), ui("Действует")});
    table->setColumnHidden(4, !networkSupported);
    table->setMinimumHeight(155);
    table->horizontalHeader()->setSectionResizeMode(QHeaderView::ResizeToContents);
    table->horizontalHeader()->setSectionResizeMode(1, QHeaderView::Stretch);
    table->horizontalHeader()->setSectionResizeMode(2, QHeaderView::Stretch);
    table->verticalHeader()->hide();
    table->setSelectionBehavior(QAbstractItemView::SelectRows);
    table->setSelectionMode(QAbstractItemView::SingleSelection);
    table->setEditTriggers(QAbstractItemView::NoEditTriggers);
    layout->addWidget(table, 1);
    auto *actions = new QHBoxLayout;
    auto *add = new QPushButton(ui("Добавить группу"));
    add->setObjectName("domainGroupAdd");
    auto *editButton = new QPushButton(ui("Изменить"));
    auto *remove = new QPushButton(ui("Удалить"));
    for (auto *button : {add, editButton, remove}) {
        button->setEnabled(supported);
        actions->addWidget(button);
    }
    actions->addStretch();
    layout->addLayout(actions);
    connect(add, &QPushButton::clicked, this, [this]() { edit(-1); });
    connect(editButton, &QPushButton::clicked, this, [this]() {
        if (table->currentRow() >= 0)
            edit(table->currentRow());
    });
    connect(table, &QTableWidget::cellDoubleClicked, this, [this](int row, int) {
        if (this->supported)
            edit(row);
    });
    connect(remove, &QPushButton::clicked, this, [this]() {
        if (const auto row = table->currentRow(); row >= 0) {
            entries.removeAt(row);
            render();
        }
    });
}

void DomainGroups::load(const QJsonArray &groups) {
    entries = groups;
    render();
}

void DomainGroups::setContext(bool adaptive, int kind) {
    adaptiveContext = adaptive;
    category = kind;
    table->setColumnHidden(6, adaptive);
    render();
}

void DomainGroups::render(int selected) {
    table->clearSelection();
    table->setCurrentItem(nullptr);
    table->setRowCount(entries.size());
    for (int row = 0; row < entries.size(); ++row) {
        const auto group = entries[row].toObject();
        const auto route = group["target"].toString();
        table->setRowHidden(row, (!adaptiveContext && group["adaptive_only"].toBool())
            || (category == 0 && group["domains"].toArray().isEmpty())
            || (category == 1 && group["networks"].toArray().isEmpty()));
        const QStringList values{group["enabled"].toBool() ? ui("Включена") : ui("Выключена"),
            group["name"].toString(),
            route == "vpn" ? QString("AmneziaWG") : route == "auto" ? QString(ui("Автоматически (обычный маршрут)")) : route,
            QString::number(group["domains"].toArray().size()),
            QString::number(group["networks"].toArray().size()),
            domainMatchText(group["exact_domain"].toBool()),
            group["adaptive_only"].toBool() ? ui("Адаптивный режим") : ui("Все режимы")};
        for (int column = 0; column < values.size(); ++column)
            table->setItem(row, column, new QTableWidgetItem(values[column]));
    }
    if (selected >= 0 && !table->isRowHidden(selected))
        table->selectRow(selected);
}

void DomainGroups::edit(int row) {
    const auto original = row < 0 ? QJsonObject{} : entries[row].toObject();
    auto *dialog = new QDialog(this);
    dialog->setAttribute(Qt::WA_DeleteOnClose);
    dialog->setWindowTitle(ui("Группа маршрутов"));
    dialog->resize(650, networkSupported ? 645 : 540);
    auto *layout = new QVBoxLayout(dialog);
    auto *form = new QFormLayout;
    auto *name = new QLineEdit(original["name"].toString());
    name->setObjectName("domainGroupName");
    name->setMaxLength(80);
    name->setPlaceholderText("Work");
    form->addRow(ui("Название группы"), name);
    auto *target = chooseInterface(original["target"].toString("vpn"));
    target->setObjectName("domainGroupInterface");
    form->addRow(ui("Выходной интерфейс"), target);
    auto *match = makeDomainMatchChoice(original["exact_domain"].toBool());
    form->addRow(ui("Совпадение имени"), match);
    auto *enabled = new QCheckBox(ui("Группа включена"));
    enabled->setChecked(original["enabled"].toBool(true));
    form->addRow(enabled);
    const bool savedAdaptiveOnly = original["adaptive_only"].toBool(row < 0 && adaptiveContext);
    QCheckBox *adaptiveOnly = nullptr;
    if (!adaptiveContext) {
        adaptiveOnly = new QCheckBox(ui("Только в адаптивном режиме"));
        adaptiveOnly->setObjectName("domainGroupAdaptiveOnly");
        adaptiveOnly->setChecked(savedAdaptiveOnly);
        form->addRow(adaptiveOnly);
    }
    layout->addLayout(form);
    auto *domains = new QPlainTextEdit;
    domains->setObjectName("domainGroupDomains");
    domains->setPlaceholderText("portal.example.org, mail.example.org");
    QStringList stored;
    for (const auto &domain : original["domains"].toArray())
        stored.append(domain.toString());
    domains->setPlainText(stored.join('\n'));
    layout->addWidget(description(ui("Домены")));
    layout->addWidget(domains, 1);
    auto *networks = new QPlainTextEdit;
    networks->setObjectName("routingGroupNetworks");
    networks->setPlaceholderText("192.0.2.10, 198.51.100.0/24, 2001:db8::/32");
    QStringList storedNetworks;
    for (const auto &network : original["networks"].toArray())
        storedNetworks.append(network.toString());
    networks->setPlainText(storedNetworks.join('\n'));
    if (networkSupported) {
        layout->addWidget(description(ui("IP и подсети")));
        layout->addWidget(networks, 1);
    } else {
        networks->setParent(dialog);
        networks->hide();
    }
    layout->addWidget(description(ui("Поддерживаются запятая, точка с запятой, вертикальная черта, табуляция и новая строка. Указывайте только домены, без URL и IP.")));
    auto *importBar = new QHBoxLayout;
    auto *separator = new QLineEdit;
    separator->setObjectName("domainGroupSeparator");
    separator->setMaxLength(16);
    separator->setPlaceholderText(ui("Свой разделитель (необязательно)"));
    auto *importButton = new QPushButton(ui("Импорт CSV / TXT…"));
    importButton->setObjectName("domainGroupImport");
    importBar->addWidget(separator, 1);
    importBar->addWidget(importButton);
    layout->addLayout(importBar);
    auto *feedback = description({});
    feedback->setObjectName("domainGroupFeedback");
    layout->addWidget(feedback);
    connect(importButton, &QPushButton::clicked, dialog, [dialog, domains, separator, feedback]() {
        const auto path = QFileDialog::getOpenFileName(dialog, ui("Импорт доменов"), {}, ui("Списки доменов (*.csv *.txt)"));
        if (path.isEmpty())
            return;
        QFile file(path);
        if (!file.open(QIODevice::ReadOnly)) {
            feedback->setText(ui("Не удалось открыть список доменов."));
            return;
        }
        const auto bytes = file.read(maxBytes + 1);
        if (bytes.size() > maxBytes || file.error() != QFileDevice::NoError) {
            feedback->setText(ui("Не удалось прочитать список. Максимальный размер — 256 КиБ."));
            return;
        }
        QStringDecoder decoder(QStringDecoder::Utf8);
        const QString imported = decoder(bytes);
        if (decoder.hasError()) {
            feedback->setText(ui("Сохраните файл в кодировке UTF-8."));
            return;
        }
        auto incoming = parseDomainList(imported, separator->text().trimmed());
        if (!incoming.error.isEmpty() || incoming.domains.isEmpty()) {
            feedback->setText(incoming.error.isEmpty() ? QString(ui("В файле нет доменов.")) : incoming.error);
            return;
        }
        auto previous = parseDomainList(domains->toPlainText(), separator->text().trimmed());
        if (!previous.error.isEmpty()) {
            feedback->setText(previous.error);
            return;
        }
        const auto before = previous.domains.size();
        previous.domains.append(incoming.domains);
        previous.domains.removeDuplicates();
        if (previous.domains.size() > maxDomains) {
            feedback->setText(ui("В одном наборе разрешено не более 512 доменов в группах."));
            return;
        }
        domains->setPlainText(previous.domains.join('\n'));
        feedback->setText(QString(ui("Добавлено доменов: %1. Всего: %2."))
            .arg(previous.domains.size() - before).arg(previous.domains.size()));
    });
    layout->addWidget(makeSaveButtons(dialog, [this, dialog, row, name, target, match, enabled, adaptiveOnly, savedAdaptiveOnly, domains, networks, separator, feedback](bool close) mutable {
        const auto title = name->text().trimmed();
        const auto parsed = parseDomainList(domains->toPlainText(), separator->text().trimmed());
        const auto parsedNetworks = parseNetworks(networks->toPlainText());
        if (title.isEmpty()) {
            feedback->setText(ui("Укажите название группы."));
            return;
        }
        if (!parsed.error.isEmpty() || !parsedNetworks.error.isEmpty()) {
            feedback->setText(parsed.error.isEmpty() ? parsedNetworks.error : parsed.error);
            return;
        }
        if (parsed.domains.isEmpty() && parsedNetworks.domains.isEmpty()) {
            feedback->setText(ui("Добавьте хотя бы один домен или IP."));
            return;
        }
        if (row < 0 && entries.size() >= maxGroups) {
            feedback->setText(ui("Разрешено не более 32 групп доменов."));
            return;
        }
        qsizetype total = parsed.domains.size() + parsedNetworks.domains.size();
        const QSet<QString> requested(parsed.domains.cbegin(), parsed.domains.cend());
        for (int i = 0; i < entries.size(); ++i) {
            if (i == row)
                continue;
            const auto group = entries[i].toObject();
            if (title.compare(group["name"].toString(), Qt::CaseInsensitive) == 0) {
                feedback->setText(ui("Группа с таким названием уже есть."));
                return;
            }
            const auto existing = group["domains"].toArray();
            const auto existingNetworks = group["networks"].toArray();
            total += existing.size() + existingNetworks.size();
            if (enabled->isChecked() && group["enabled"].toBool()) {
                for (const auto &domain : existing) {
                    if (requested.contains(domain.toString())) {
                        feedback->setText(QString(ui("Домен «%1» уже включён в группу «%2»."))
                            .arg(domain.toString(), group["name"].toString()));
                        return;
                    }
                }
                for (const auto &network : existingNetworks) {
                    if (parsedNetworks.domains.contains(network.toString())) {
                        feedback->setText(ui("Подсеть «%1» уже включена в группу «%2».")
                            .arg(network.toString(), group["name"].toString()));
                        return;
                    }
                }
            }
        }
        if (total > maxDomains) {
            feedback->setText(ui("В одном наборе разрешено не более 512 записей в группах."));
            return;
        }
        QJsonObject group{{"name", title}, {"target", target->currentData().toString()},
            {"enabled", enabled->isChecked()}, {"domains", QJsonArray::fromStringList(parsed.domains)},
            {"adaptive_only", adaptiveOnly ? adaptiveOnly->isChecked() : savedAdaptiveOnly}};
        if (match->currentData().toBool())
            group["exact_domain"] = true;
        if (!parsedNetworks.domains.isEmpty())
            group["networks"] = QJsonArray::fromStringList(parsedNetworks.domains);
        if (row < 0) {
            row = entries.size();
            entries.append(group);
        } else {
            entries[row] = group;
        }
        render(row);
        if (close) {
            dialog->accept();
        } else {
            domains->setPlainText(parsed.domains.join('\n'));
            networks->setPlainText(parsedNetworks.domains.join('\n'));
            feedback->setText(ui("Группа обновлена. Примените изменения в окне маршрутизации."));
        }
    }));
    if (category == 1 && networkSupported)
        networks->setFocus();
    dialog->open();
}
