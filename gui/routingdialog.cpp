// SPDX-License-Identifier: MIT
#include "language.h"
#include "routingdialog.h"
#include "adaptivepanel.h"
#include "dialogbuttons.h"
#include "domaingroups.h"
#include "domainmatch.h"
#include "interfacechoice.h"
#include "routingmodes.h"
#include "hostseditor.h"
#include <QApplication>
#include <QCheckBox>
#include <QComboBox>
#include <QDBusMessage>
#include <QDBusPendingCallWatcher>
#include <QDialogButtonBox>
#include <QFileDialog>
#include <QFile>
#include <QFileInfo>
#include <QFormLayout>
#include <QHeaderView>
#include <QJsonArray>
#include <QJsonDocument>
#include <QLabel>
#include <QLineEdit>
#include <QMessageBox>
#include <QProcess>
#include <QPushButton>
#include <QSaveFile>
#include <QScrollArea>
#include <QSignalBlocker>
#include <QStandardPaths>
#include <QTableWidget>
#include <QTabWidget>
#include <QUuid>
#include <QUrl>
#include <QVBoxLayout>
#include <algorithm>
#include <array>

static QJsonObject emptyPolicy(){return RoutingModes::defaults();}
static QLabel *hint(const QString &text){auto *label=new QLabel(text);label->setTextFormat(Qt::PlainText);label->setWordWrap(true);label->setObjectName("muted");return label;}

RoutingDialog::RoutingDialog(const QDBusConnection &connection,const QJsonObject &data,const QString &selectedProfile,bool preview,QWidget *parent):QDialog(parent),bus(connection),store(data["store"].toObject()),payload(data),demo(preview){
    setAttribute(Qt::WA_DeleteOnClose);setObjectName("routingDialog");setWindowTitle(ui("Маршрутизация"));resize(1040,740);setMinimumSize(900,620);
    if(store.isEmpty())store={{"scope","global"},{"global",emptyPolicy()},{"profiles",QJsonObject{}}};
    auto *root=new QVBoxLayout(this);root->setSpacing(13);auto *title=new QLabel(ui("Маршрутизация"));title->setObjectName("headline");root->addWidget(title);
    auto *policyControls = new QWidget;
    auto *policyLayout = new QVBoxLayout(policyControls);
    policyLayout->setContentsMargins(0, 0, 0, 0);
    policyLayout->setSpacing(13);
    root->addWidget(policyControls);
    enabled=new QCheckBox(ui("Включить маршрутизацию"));enabled->setObjectName("routingEnabled");policyLayout->addWidget(enabled);
    auto *form=new QFormLayout;scopeChoice=new QComboBox;scopeChoice->setObjectName("routingScope");scopeChoice->addItem(ui("Общие для всего клиента"),"global");scopeChoice->addItem(ui("Отдельные для каждого VPN-профиля"),"profile");form->addRow(ui("Область действия правил"),scopeChoice);
    profileChoice=new QComboBox;profileChoice->setObjectName("routingProfile");for(const auto &item:data["profiles"].toArray()){auto p=item.toObject();profileChoice->addItem(p["name"].toString(),p["id"].toString());}form->addRow(ui("VPN-профиль"),profileChoice);
    mode=new QComboBox;mode->setObjectName("routingMode");mode->addItem(ui("Обычный — маршруты VPN и отдельные исключения"),"exceptions");mode->addItem(ui("Белый список — через VPN только выбранное"),"whitelist");mode->addItem(ui("Адаптивный — по доступности сервиса"),"adaptive");form->addRow(ui("Режим"),mode);
    direct=interfaceChoice("auto",false);direct->setObjectName("routingDefaultInterface");form->addRow(ui("Остальной трафик в белом списке"),direct);policyLayout->addLayout(form);
    policyLayout->addWidget(hint(ui("При каждом переходе на отдельные правила общий набор заменяет правила всех VPN-профилей. Затем каждый профиль можно менять независимо.")));
    auto *tabs=new QTabWidget;const QStringList names={ui("Домены"),ui("IP и подсети"),ui("Приложения")};
    QVBoxLayout *ruleLayouts[2]{};
    std::array<QVBoxLayout *, 3> ordinarySections{};
    std::array<QWidget *, 3> editors{};
    for(int index=0;index<3;++index){auto *page=new QWidget;auto *section=new QVBoxLayout(page);section->setContentsMargins(0,8,0,0);
        ordinarySections[index] = section;
        auto *editor = new QWidget;
        editors[index] = editor;
        auto *layout = new QVBoxLayout(editor);
        layout->setContentsMargins(0, 0, 0, 0);
        section->addWidget(editor, 1);
        if (index < 2)
            ruleLayouts[index] = section;
        auto *table=new QTableWidget(0,index==2?4:3);table->setObjectName("routingTable"+QString::number(index));table->setHorizontalHeaderLabels(index==2?QStringList{ui("Вкл."),ui("Программа"),ui("Выходной интерфейс"),ui("Действия")}:QStringList{ui("Вкл."),names[index],ui("Выходной интерфейс")});table->verticalHeader()->hide();table->setSelectionBehavior(QAbstractItemView::SelectRows);table->setSelectionMode(QAbstractItemView::SingleSelection);table->setEditTriggers(QAbstractItemView::NoEditTriggers);table->horizontalHeader()->setSectionResizeMode(0,QHeaderView::Fixed);table->setColumnWidth(0,52);table->horizontalHeader()->setSectionResizeMode(1,QHeaderView::Stretch);table->horizontalHeader()->setSectionResizeMode(2,QHeaderView::Fixed);table->setColumnWidth(2,240);if(index==2){table->horizontalHeader()->setSectionResizeMode(3,QHeaderView::Fixed);table->setColumnWidth(3,260);}tables[index]=table;layout->addWidget(table,1);
        auto *buttons=new QHBoxLayout;auto *add=new QPushButton(ui("Добавить"));add->setObjectName("routingAdd"+QString::number(index));auto *edit=new QPushButton(ui("Изменить"));auto *remove=new QPushButton(ui("Удалить"));buttons->addWidget(add);buttons->addWidget(edit);buttons->addWidget(remove);buttons->addStretch();layout->addLayout(buttons);
        connect(add,&QPushButton::clicked,this,[this,index](){editRule(index);});connect(edit,&QPushButton::clicked,this,[this,index,table](){if(table->currentRow()>=0)editRule(index,table->currentRow());});connect(remove,&QPushButton::clicked,this,[table](){if(table->currentRow()>=0)table->removeRow(table->currentRow());});connect(table,&QTableWidget::cellDoubleClicked,this,[this,index](int row,int){editRule(index,row);});
        if (index < 2) {
            table->setMinimumHeight(265);
            auto *scroll = new QScrollArea;
            scroll->setObjectName("routingScroll");
            scroll->viewport()->setObjectName("routingScrollViewport");
            page->setObjectName("routingScrollBody");
            scroll->setFrameShape(QFrame::NoFrame);
            scroll->setWidgetResizable(true);
            scroll->setWidget(page);
            page->setAutoFillBackground(false);
            tabs->addTab(scroll, names[index]);
        } else {
            tabs->addTab(page, names[index]);
        }
    }
    adaptive=new AdaptivePanel(tabs,data["interfaces"].toArray(),bus,demo,
        data["adaptive_dns_supported"].toBool(),data["adaptive_pins_supported"].toBool(),
        data["domain_groups_supported"].toBool());
    groups = new DomainGroups(demo || data["domain_groups_supported"].toBool(),
        [this](const QString &target) { return interfaceChoice(target); },
        demo || data["network_groups_supported"].toBool());
    groups->setParent(this);
    groups->hide();
    auto *priorityLayout = adaptive->priorityLayout();
    auto *overrideTitle = hint(ui("Ручные переопределения"));
    overrideTitle->setStyleSheet("font-weight:600;");
    priorityLayout->addWidget(overrideTitle);
    std::array<QVBoxLayout *, 3> adaptiveSections{};
    for (int index = 0; index < names.size(); ++index) {
        auto *section = new QWidget;
        auto *layout = new QVBoxLayout(section);
        layout->setContentsMargins(0, 6, 0, 0);
        layout->addWidget(hint(names[index]));
        priorityLayout->addWidget(section);
        adaptiveSections[index] = layout;
    }
    auto addGroupsSection = [](QVBoxLayout *layout) {
        auto *container = new QWidget;
        auto *section = new QVBoxLayout(container);
        section->setContentsMargins(0, 6, 0, 0);
        section->addWidget(hint(ui("Группы")));
        layout->addWidget(container);
        return container;
    };
    auto *domainGroups = addGroupsSection(ruleLayouts[0]);
    auto *ipGroups = addGroupsSection(ruleLayouts[1]);
    auto *priorityGroups = addGroupsSection(priorityLayout);
    auto mountGroups = [this, tabs, domainGroups, ipGroups, priorityGroups](int index) {
        QWidget *section = index == 0 ? domainGroups : index == 1 ? ipGroups
            : tabs->currentWidget() == adaptive ? priorityGroups : nullptr;
        if (!section)
            return;
        if (groups->parentWidget() != section)
            section->layout()->addWidget(groups);
        groups->setContext(mode->currentData() == "adaptive", index < 2 ? index : -1);
        groups->show();
    };
    connect(tabs, &QTabWidget::currentChanged, this, mountGroups);
    auto *hosts = new HostsEditor(bus, data["hosts_editor_supported"].toBool(), demo);
    tabs->addTab(hosts, "hosts");
    root->addWidget(tabs,1);auto *priority=hint(ui("Приоритет: управляемое приложение → IP/подсеть → домен. Существующие локальные и корпоративные маршруты сохраняются, если правило не переопределяет их явно."));root->addWidget(priority);
    auto *dnsHint=hint(ui("Для прямых доменных правил используется DNS выбранного интерфейса. Собственный DNS браузера и общие IP могут мешать маршрутизации. После изменения правил перезапустите приложение."));root->addWidget(dnsHint);
    message=hint(demo?ui("Демонстрация — системные маршруты не изменяются."):ui("Kill switch учитывает прямые исключения. Правило управляемого приложения имеет приоритет над доменными правилами."));message->setObjectName("routingMessage");root->addWidget(message);
    auto *footer = new QHBoxLayout;
    cacheActions = new QWidget(this);
    auto *cacheLayout = new QHBoxLayout(cacheActions);
    cacheLayout->setContentsMargins(0, 0, 0, 0);
    cacheLayout->addWidget(adaptive->cacheResetButton());
    footer->addWidget(cacheActions);
    footer->addStretch();
    saveButtons = makeSaveButtons(this, [this](bool close) {
        save([this, close]() {
            if (close)
                accept();
        });
    });
    footer->addWidget(saveButtons);
    root->addLayout(footer);
    connect(tabs, &QTabWidget::currentChanged, this, [this, tabs, hosts, priority, dnsHint, policyControls](int) {
        const bool showingHosts = tabs->currentWidget() == hosts;
        policyControls->setVisible(!showingHosts);
        cacheActions->setVisible(!showingHosts && editingMode == "adaptive");
        message->setVisible(!showingHosts);
        saveButtons->setVisible(!showingHosts);
        priority->setVisible(!showingHosts && editingMode != "adaptive");
        dnsHint->setVisible(!showingHosts && editingMode != "adaptive");
        if (showingHosts)
            hosts->activate();
    });
    scope=store["scope"].toString("global");scopeChoice->setCurrentIndex(scope=="profile"?1:0);int chosen=profileChoice->findData(selectedProfile);if(chosen<0)chosen=profileChoice->findData(data["active_id"].toString());if(chosen>=0)profileChoice->setCurrentIndex(chosen);profile=profileChoice->currentData().toString();
    connect(scopeChoice,&QComboBox::currentIndexChanged,this,[this](){if(loading)return;stash();auto next=scopeChoice->currentData().toString();if(scope=="global"&&next=="profile"){auto copies=store["profiles"].toObject();for(int i=0;i<profileChoice->count();++i)copies[profileChoice->itemData(i).toString()]=store["global"].toObject();store["profiles"]=copies;}scope=next;store["scope"]=scope;loadPolicy();});
    connect(profileChoice,&QComboBox::currentIndexChanged,this,[this](){if(loading)return;stash();profile=profileChoice->currentData().toString();loadPolicy();});
    separateModes = demo || data["mode_profiles_supported"].toBool();
    mode->setEnabled(separateModes);
    updateModeView=[this,form,priority,dnsHint,tabs,hosts,mountGroups,ordinarySections,adaptiveSections,editors](bool focus){
        const bool active=editingMode=="adaptive";
        const bool whitelist=editingMode=="whitelist";
        form->setRowVisible(direct,whitelist);
        direct->setEnabled(!busy&&whitelist);
        priority->setVisible(!active);dnsHint->setVisible(!active);
        cacheActions->setVisible(active);
        for (int i = 0; i < 3; ++i) {
            auto *destination = active ? adaptiveSections[i] : ordinarySections[i];
            if (editors[i]->parentWidget() != destination->parentWidget()) {
                if (active)
                    destination->addWidget(editors[i]);
                else
                    destination->insertWidget(0, editors[i], 1);
            }
            editors[i]->show();
            tables[i]->setMinimumHeight(active ? 195 : i == 2 ? 0 : 265);
            if (!active)
                tabs->setTabVisible(i, true);
        }
        adaptive->showPages(active,focus || (active && tabs->currentIndex() < 3));
        if (active) {
            for (int i = 0; i < 3; ++i)
                tabs->setTabVisible(i, false);
        }
        mountGroups(tabs->currentIndex());
        if (tabs->currentWidget() == hosts) {
            priority->hide();
            dnsHint->hide();
            cacheActions->hide();
        }
        if (!separateModes) message->setText(ui("Обновите системный компонент до 0.3.5 для отдельных настроек режимов."));
        else if(active)message->setText(ui("Ручные правила выше автоматических. Кеш хранит имена и выходы. DNS браузера может обходить правила."));
        else if(!demo)message->setText(ui("Kill switch учитывает прямые исключения."));
    };
    connect(mode, &QComboBox::currentIndexChanged, this, [this]() {
        const auto next = mode->currentData().toString();
        if (loading || !separateModes || next == editingMode)
            return;
        stash();
        setPolicy(RoutingModes::select(policy(), next));
        loadPolicy(true);
    });
    loadPolicy();stash();savedDocument=store;
}
QString RoutingDialog::kind(int tab)const{return tab==0?"domain":tab==1?"ip":"application";}
QString RoutingDialog::context()const{return scope=="global"?"global":profile;}
QJsonObject RoutingDialog::policy()const{if(scope=="profile"){auto p=store["profiles"].toObject()[profile].toObject();if(!p.isEmpty())return p;}auto global=store["global"].toObject();return global.isEmpty()?emptyPolicy():global;}
QComboBox *RoutingDialog::interfaceChoice(const QString &selected, bool includeVPN) {
    auto *choice = new InterfaceCombo;
    if (includeVPN)
        choice->addItem(ui("Туннель AmneziaWG"), "vpn");
    choice->addItem(ui("Автоматически (обычный маршрут)"), "auto");
    addVisibleInterfaces(choice, payload["interfaces"].toArray());
    if (choice->findData(selected) < 0) {
        const auto catalog = payload["interfaces"].toArray();
        const auto found = std::find_if(catalog.begin(), catalog.end(), [&selected](const QJsonValue &item) {
            return item.toObject()["name"].toString() == selected;
        });
        choice->addItem(found == catalog.end() ? selected + ui(" (недоступен)") : interfaceLabel((*found).toObject()), selected);
    }
    choice->setCurrentIndex(choice->findData(selected));
    return choice;
}
QJsonObject RoutingDialog::rowRule(QTableWidget *table,int row)const{auto rule=table->item(row,1)->data(Qt::UserRole).toJsonObject();rule["enabled"]=table->item(row,0)->checkState()==Qt::Checked;rule["target"]=qobject_cast<QComboBox*>(table->cellWidget(row,2))->currentData().toString();return rule;}
void RoutingDialog::setPolicy(const QJsonObject &value) {
    if (scope == "global") {
        store["global"] = value;
    } else if (!profile.isEmpty()) {
        auto profiles = store["profiles"].toObject();
        profiles[profile] = value;
        store["profiles"] = profiles;
    }
}

void RoutingDialog::stash() {
    if (loading || (scope == "profile" && profile.isEmpty()))
        return;
    auto p = policy();
    p["enabled"] = enabled->isChecked();
    p["mode"] = editingMode;
    p["direct_interface"] = direct->currentData().toString();
    if (adaptiveSeen)
        p["adaptive"] = adaptive->config();
    if (!groups->groups().isEmpty() || p.contains("domain_groups"))
        p["domain_groups"] = groups->groups();
    QJsonArray rules;
    for (auto *table : tables)
        for (int row = 0; row < table->rowCount(); ++row)
            rules.append(rowRule(table, row));
    p["rules"] = rules;
    setPolicy(p);
}

void RoutingDialog::loadPolicy(bool focus) {
    loading = true;
    auto p = policy();
    if (separateModes) {
        p = RoutingModes::migrate(p);
        setPolicy(p);
    }
    editingMode = p["mode"].toString("exceptions");
    adaptiveSeen = p["adaptive"].isObject() || editingMode == "adaptive";
    enabled->setChecked(p["enabled"].toBool());
    adaptive->load(p["adaptive"].toObject(), context());
    groups->load(p["domain_groups"].toArray());
    mode->setCurrentIndex(qMax(0, mode->findData(editingMode)));
    auto target = direct->findData(p["direct_interface"].toString("auto"));
    if (target < 0) {
        direct->addItem(p["direct_interface"].toString()+ui(" (недоступен)"),p["direct_interface"].toString());
        target = direct->count() - 1;
    }
    direct->setCurrentIndex(target);
    profileChoice->setEnabled(!busy && scope == "profile");
    for (auto *table : tables)
        table->setRowCount(0);
    for (const auto &r : p["rules"].toArray()) {
        const auto rule = r.toObject();
        const int tab = rule["kind"] == "domain" ? 0 : rule["kind"] == "ip" ? 1 : 2;
        addRow(tables[tab], rule);
    }
    loading = false;
    updateModeView(focus);
}
void RoutingDialog::addRow(QTableWidget *table,const QJsonObject &rule,int row){if(row<0)row=table->rowCount();table->insertRow(row);auto *check=new QTableWidgetItem;check->setFlags(Qt::ItemIsEnabled|Qt::ItemIsSelectable|Qt::ItemIsUserCheckable);check->setCheckState(rule["enabled"].toBool()?Qt::Checked:Qt::Unchecked);table->setItem(row,0,check);auto *value=new QTableWidgetItem(rule["value"].toString());value->setToolTip(rule["value"].toString());value->setData(Qt::UserRole,rule);table->setItem(row,1,value);table->setCellWidget(row,2,interfaceChoice(rule["target"].toString("vpn")));table->setRowHeight(row,46);if(rule["kind"]=="application"){auto *cell=new QWidget;auto *layout=new QHBoxLayout(cell);layout->setContentsMargins(3,3,3,3);layout->setSpacing(5);auto *run=new QPushButton(ui("Запустить"));auto *shortcut=new QPushButton(ui("Создать ярлык"));layout->addWidget(run);layout->addWidget(shortcut);table->setCellWidget(row,3,cell);const auto id=rule["id"].toString();connect(run,&QPushButton::clicked,this,[this,id](){applicationAction(id,false);});connect(shortcut,&QPushButton::clicked,this,[this,id](){applicationAction(id,true);});}}
void RoutingDialog::editRule(int tab,int row){
    auto *table=tables[tab];QJsonObject original=row<0?QJsonObject{{"id",QUuid::createUuid().toString(QUuid::Id128)},{"kind",kind(tab)},{"enabled",true},{"target","vpn"}}:rowRule(table,row);
    auto *editor=new QDialog(this);editor->setAttribute(Qt::WA_DeleteOnClose);editor->setWindowTitle(row<0?ui("Добавить правило"):ui("Изменить правило"));editor->setMinimumWidth(570);auto *layout=new QVBoxLayout(editor);auto *form=new QFormLayout;
    auto *value=new QLineEdit(original["value"].toString());value->setPlaceholderText(tab==0?"example.com":tab==1?ui("192.0.2.10 или 192.0.2.0/24"):"/usr/bin/firefox");auto *valueRow=new QHBoxLayout;valueRow->addWidget(value,1);if(tab==2){auto *browse=new QPushButton(ui("Выбрать…"));valueRow->addWidget(browse);connect(browse,&QPushButton::clicked,editor,[editor,value](){auto path=QFileDialog::getOpenFileName(editor,ui("Выберите исполняемый файл программы"),"/usr/bin");if(!path.isEmpty())value->setText(path);});}form->addRow(tab==0?ui("Домен"):tab==1?ui("IP / подсеть"):ui("Программа"),valueRow);
    auto *target=interfaceChoice(original["target"].toString());form->addRow(ui("Выходной интерфейс"),target);QLineEdit *arguments=nullptr;if(tab==2){QStringList args;for(const auto &a:original["arguments"].toArray())args<<a.toString();arguments=new QLineEdit;QStringList quoted;for(auto arg:args){arg.replace('"',"\"\"\"");quoted<<'"'+arg+'"';}arguments->setText(quoted.join(' '));form->addRow(ui("Аргументы"),arguments);layout->addWidget(hint(ui("Выберите программу, а не ярлык .desktop. Для браузера закройте уже запущенные окна и фоновые процессы. Flatpak/Snap через отдельные службы пока не поддерживаются.")));}layout->addLayout(form);
    QComboBox *match = nullptr;
    if (tab == 0) {
        match = makeDomainMatchChoice(original["exact_domain"].toBool(), demo || payload["domain_groups_supported"].toBool());
        form->addRow(ui("Совпадение имени"), match);
    }
    auto *buttons = makeSaveButtons(editor, [this, table, tab, row, original, value, target, arguments, match, editor](bool close) mutable {
        auto input = value->text().trimmed();
        if (input.isEmpty())
            return;
        if (tab == 0)
            input = QString::fromLatin1(QUrl::toAce(input));
        if (tab == 2) {
            const QFileInfo file(input);
            if (!file.isFile() || !file.isExecutable() || !file.isAbsolute()) {
                QMessageBox::warning(editor, ui("Программа недоступна"), ui("Выберите доступный исполняемый файл по абсолютному пути."));
                return;
            }
        }
        original["value"] = input;
        original["target"] = target->currentData().toString();
        if (match) {
            if (match->currentData().toBool())
                original["exact_domain"] = true;
            else
                original.remove("exact_domain");
        }
        if (arguments) {
            QJsonArray args;
            for (const auto &argument : QProcess::splitCommand(arguments->text()))
                args.append(argument);
            original["arguments"] = args;
        }
        if (row >= 0)
            table->removeRow(row);
        else
            row = table->rowCount();
        addRow(table, original, row);
        if (close)
            editor->accept();
    });
    layout->addWidget(buttons);
    editor->open();
}
void RoutingDialog::setBusy(bool value){busy=value;saveButtons->button(QDialogButtonBox::Save)->setEnabled(!value);saveButtons->button(QDialogButtonBox::Apply)->setEnabled(!value);cacheActions->setEnabled(!value);scopeChoice->setEnabled(!value);profileChoice->setEnabled(!value&&scope=="profile");enabled->setEnabled(!value);mode->setEnabled(!value && separateModes);direct->setEnabled(!value&&mode->currentData()=="whitelist");findChild<QTabWidget*>()->setEnabled(!value);}
void RoutingDialog::save(std::function<void()> success) {
    if (busy)
        return;
    stash();
    if (demo) {
        message->setText(ui("Демонстрация. Правила не применены."));
        return;
    }
    if (mode->currentData() == "adaptive" && !payload["adaptive_supported"].toBool()) {
        message->setText(ui("Обновите системный компонент до 0.3.0 в настройках."));
        return;
    }
    if (store == savedDocument) {
        message->setText(ui("Нет изменений для сохранения."));
        if (success)
            success();
        return;
    }
    setBusy(true);
    message->setText(ui("Сохраняем и применяем правила. Подтвердите системный запрос, если он появится."));
    auto request = QDBusMessage::createMethodCall("org.amneziawg.Desktop1", "/org/amneziawg/Desktop1", "org.amneziawg.Desktop1", "SaveRouting");
    request.setArguments({QString::fromUtf8(QJsonDocument(store).toJson(QJsonDocument::Compact))});
    auto *watcher = new QDBusPendingCallWatcher(bus.asyncCall(request, 150000), this);
    connect(watcher, &QDBusPendingCallWatcher::finished, this, [this, success](QDBusPendingCallWatcher *w) {
        const auto reply = w->reply();
        w->deleteLater();
        setBusy(false);
        if (reply.type() == QDBusMessage::ErrorMessage) {
            message->setToolTip(reply.errorMessage());
            message->setText(reply.errorMessage().left(700));
            return;
        }
        savedDocument = store;
        message->setToolTip({});
        message->setText(ui("Правила сохранены."));
        if (mode->currentData() == "adaptive")
            adaptive->refresh();
        emit routingSaved();
        if (success)
            success();
    });
}
void RoutingDialog::applicationAction(const QString &id,bool shortcut){
    if(busy)return;
    stash();QJsonObject rule;for(const auto &r:policy()["rules"].toArray())if(r.toObject()["id"].toString()==id)rule=r.toObject();if(rule.isEmpty())return;
    if(!shortcut&&(!enabled->isChecked()||!rule["enabled"].toBool())){message->setText(ui("Сначала включите маршрутизацию и это правило."));return;}
    QString path;if(shortcut){auto base=QFileInfo(rule["value"].toString()).baseName()+" — AmneziaWG.desktop";path=QFileDialog::getSaveFileName(this,ui("Куда сохранить управляемый ярлык"),QStandardPaths::writableLocation(QStandardPaths::DesktopLocation)+"/"+base,ui("Ярлыки приложений (*.desktop)"));if(path.isEmpty())return;if(!path.endsWith(".desktop"))path+=".desktop";}
    const auto selected=context();save([this,id,selected,path,rule,shortcut](){const QString helper="/usr/lib/awgdesktop/awg-launch";if(!QFileInfo(helper).isExecutable()){message->setText(ui("Обновите системный компонент: не найден помощник управляемого запуска."));return;}if(!shortcut){if(!QProcess::startDetached(helper,{"--profile",selected,"--rule",id}))message->setText(ui("Не удалось запустить помощник приложения."));else message->setText(ui("Программа запускается. При ошибке появится системное уведомление."));return;}
        QString name=QFileInfo(rule["value"].toString()).baseName()+" — AmneziaWG";name.replace('\\',"\\\\");QByteArray entry=("[Desktop Entry]\nType=Application\nName="+name+"\nExec="+helper+" --profile "+selected+" --rule "+id+"\nIcon=applications-internet\nTerminal=false\nCategories=Network;\n").toUtf8();QSaveFile file(path);if(!file.open(QIODevice::WriteOnly)||file.write(entry)!=entry.size()||!file.commit()){message->setText(ui("Не удалось сохранить ярлык: ")+file.errorString());return;}if(!QFile::setPermissions(path,QFile::ReadOwner|QFile::WriteOwner|QFile::ExeOwner|QFile::ReadGroup|QFile::ReadOther)){message->setText(ui("Ярлык сохранён, но не удалось установить право запуска. Проверьте свойства файла."));return;}message->setText(ui("Ярлык сохранён. Его можно переместить на рабочий стол или в другую папку."));
    });
}
