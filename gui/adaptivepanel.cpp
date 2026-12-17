// SPDX-License-Identifier: MIT
#include "language.h"
#include "adaptivepanel.h"
#include "dialogbuttons.h"
#include "domainmatch.h"
#include "interfacechoice.h"
#include <QCheckBox>
#include <QComboBox>
#include <QDBusMessage>
#include <QDBusPendingCallWatcher>
#include <QDateTime>
#include <QDialog>
#include <QDialogButtonBox>
#include <QFormLayout>
#include <QHeaderView>
#include <QJsonDocument>
#include <QLabel>
#include <QLineEdit>
#include <QListWidget>
#include <QMap>
#include <QMessageBox>
#include <QPushButton>
#include <QShortcut>
#include <QSignalBlocker>
#include <QSpinBox>
#include <QTabWidget>
#include <QTableWidget>
#include <QUrl>
#include <QVBoxLayout>
#include <QScrollArea>
#include <algorithm>

namespace {
QString label(const QString &v) {
    if(v=="vpn")return "AmneziaWG";
    if(v=="auto")return ui("Авто · обычный маршрут");
    return v;
}
QString domainInput(QString name) {
    name = name.trimmed().toLower();
    if (name.startsWith("*."))
        name.remove(0, 2);
    if (name.endsWith('.'))
        name.chop(1);
    return QString::fromLatin1(QUrl::toAce(name));
}
void addInterfaces(QComboBox *choice, const QJsonArray &interfaces) {
    choice->addItem(label("auto"), "auto");
    choice->addItem(label("vpn"), "vpn");
    addVisibleInterfaces(choice, interfaces);
}
void includeSavedInterface(QComboBox *choice, const QString &device) {
    if (!device.isEmpty() && choice->findData(device) < 0)
        choice->addItem(device + ui(" · ранее использовался"), device);
}
QLabel *note(const QString &text) {
    auto *l=new QLabel(text); l->setWordWrap(true);l->setTextFormat(Qt::PlainText);
    l->setObjectName("muted");return l;
}
QTableWidget *grid(const QStringList &names) {
    auto *table=new QTableWidget(0,names.size());
    table->setHorizontalHeaderLabels(names);
    table->setSelectionBehavior(QAbstractItemView::SelectRows);
    table->setSelectionMode(QAbstractItemView::SingleSelection);
    table->setEditTriggers(QAbstractItemView::NoEditTriggers);
    table->verticalHeader()->hide();
    table->horizontalHeader()->setSectionResizeMode(QHeaderView::Stretch);
    table->setAlternatingRowColors(true);
    return table;
}
QDBusMessage call(const QString &method) {
    return QDBusMessage::createMethodCall("org.amneziawg.Desktop1","/org/amneziawg/Desktop1","org.amneziawg.Desktop1",method);
}
}

class InterfaceOrder final : public QWidget {
    QListWidget *list;
    QComboBox *choice;
public:
    explicit InterfaceOrder(const QJsonArray &interfaces) {
        auto *root=new QVBoxLayout(this);root->setContentsMargins(0,0,0,0);
        auto *bar=new QHBoxLayout;
        choice = new InterfaceCombo;
        choice->setObjectName("adaptiveInterface");
        choice->setSizeAdjustPolicy(QComboBox::AdjustToMinimumContentsLengthWithIcon);
        choice->setMinimumContentsLength(18);
        choice->setPlaceholderText(ui("Выбрать интерфейс…"));
        addInterfaces(choice, interfaces);
        choice->setCurrentIndex(-1);
        choice->setToolTip(ui("Доступные, отключённые и ранее замеченные интерфейсы"));
        auto *add=new QPushButton(ui("Добавить"));bar->addWidget(choice,1);bar->addWidget(add);
        add->setObjectName("adaptiveAddInterface");
        add->setEnabled(false);
        connect(choice, &QComboBox::currentIndexChanged, add, [add](int index) {
            add->setEnabled(index >= 0);
        });
        root->addLayout(bar);
        auto *body=new QHBoxLayout;list=new QListWidget;list->setObjectName("adaptiveOrder");
        list->setDragDropMode(QAbstractItemView::InternalMove);list->setDefaultDropAction(Qt::MoveAction);
        list->setMinimumHeight(104);body->addWidget(list,1);
        auto *tools=new QVBoxLayout;
        for(int step:{-1,1}){
            auto *btn=new QPushButton(step<0?"↑":"↓");
            btn->setToolTip(step<0?ui("Выше"):ui("Ниже"));tools->addWidget(btn);
            connect(btn,&QPushButton::clicked,this,[this,step](){
                int i=list->currentRow();if(i<0||i+step<0||i+step>=list->count())return;
                auto *item=list->takeItem(i);list->insertItem(i+step,item);list->setCurrentRow(i+step);
            });
        }
        auto *remove=new QPushButton("−");remove->setToolTip(ui("Убрать из цепочки"));tools->addWidget(remove);tools->addStretch();
        body->addLayout(tools);root->addLayout(body,1);
        connect(remove,&QPushButton::clicked,this,[this](){delete list->takeItem(list->currentRow());});
        connect(add,&QPushButton::clicked,this,[this](){
            const auto name = choice->currentData().toString();
            if (name.isEmpty() || value().contains(name))
                return;
            if (list->count() >= 8) {
                QMessageBox::warning(this, ui("Интерфейс"), ui("В цепочке может быть до восьми интерфейсов."));
                return;
            }
            append(name);
            choice->setCurrentIndex(-1);
        });
    }
    void append(const QString &v){
        auto *item=new QListWidgetItem(label(v),list);item->setData(Qt::UserRole,v);list->setCurrentItem(item);
    }
    void load(const QJsonArray &arr) {
        list->clear();
        for (const auto &value : arr) {
            const auto device = value.toString();
            includeSavedInterface(choice, device);
            append(device);
        }
        list->setCurrentRow(0);
        choice->setCurrentIndex(-1);
    }
    QJsonArray value()const{
        QJsonArray arr;for(int i=0;i<list->count();++i)arr.append(list->item(i)->data(Qt::UserRole).toString());return arr;
    }
};

AdaptivePanel::AdaptivePanel(QTabWidget *t,const QJsonArray &items,const QDBusConnection &conn,bool preview,bool dnsSupported,bool pinSupport,bool exactSupport):
    tabs(t),interfaces(items),bus(conn),demo(preview),fixedDNSSupported(preview || dnsSupported),pinsSupported(preview || pinSupport),
    exactDomainsSupported(preview || exactSupport) {
    firstTab=tabs->addTab(this,ui("Приоритет"));
    auto *outer = new QVBoxLayout(this);
    outer->setContentsMargins(0, 0, 0, 0);
    auto *scroll = new QScrollArea;
    scroll->setObjectName("routingScroll");
    scroll->viewport()->setObjectName("routingScrollViewport");
    scroll->setFrameShape(QFrame::NoFrame);
    scroll->setWidgetResizable(true);
    auto *contents = new QWidget;
    contents->setObjectName("routingScrollBody");
    prioritySections = new QVBoxLayout(contents);
    scroll->setWidget(contents);
    contents->setAutoFillBackground(false);
    outer->addWidget(scroll);
    auto *layout=new QHBoxLayout;layout->setSpacing(22);
    prioritySections->addLayout(layout);
    auto *left=new QVBoxLayout;
    allSites=new QCheckBox(ui("Проверять все сайты по HTTPS · 443"));
    allSites->setObjectName("adaptiveAll");
    left->addWidget(allSites);
    left->addWidget(note(ui("Сначала верхний интерфейс. Перетаскивайте строки для смены порядка.")));
    order=new InterfaceOrder(items);left->addWidget(order,1);
    layout->addLayout(left,9);
    auto *right=new QVBoxLayout;right->setSpacing(4);
    auto *form=new QFormLayout;
    hours=new QComboBox;hours->setObjectName("adaptiveHours");
    hours->addItem(ui("Бессрочно"),0);hours->addItem(ui("1 час"),1);hours->addItem(ui("6 часов"),6);
    hours->addItem(ui("24 часа"),24);hours->addItem(ui("7 дней"),168);hours->addItem(ui("30 дней"),720);
    form->addRow(ui("Хранить выбор"),hours);
    auto *timing=new QHBoxLayout;
    timeout=new QSpinBox;timeout->setRange(250,5000);timeout->setSingleStep(250);timeout->setSuffix(ui(" мс"));
    attempts=new QSpinBox;attempts->setRange(1,3);
    timing->addWidget(timeout);timing->addWidget(new QLabel(ui("Попыток")));timing->addWidget(attempts);
    form->addRow(ui("Таймаут"),timing);right->addLayout(form);
    persist=new QCheckBox(ui("Сохранять выбор после перезапуска"));
    retry=new QCheckBox(ui("Искать другой выход при сбое"));
    retry->setToolTip(ui("Повторная проверка при следующем DNS-запросе, не чаще раза в минуту"));
    onChange=new QCheckBox(ui("Проверять заново при смене сети"));
    allowDirect=new QCheckBox(ui("Разрешать прямой выход при kill switch"));
    allowDirect->setObjectName("adaptiveBypass");
    for(auto *check:{persist,retry,onChange,allowDirect})right->addWidget(check);
    right->addWidget(note(ui("Прямые проверки раскрывают имя сайта сети. Для внутренних адресов задайте отдельную цепочку.")));
    right->addStretch();layout->addLayout(right,11);

    auto *page=new QWidget;auto *vertical=new QVBoxLayout(page);
    vertical->addWidget(note(ui("Ручные правила выше цепочек. Для каждой цепочки можно выбрать совпадение имени и порт проверки.")));
    chains=grid({ui("Домен"),ui("Проверка"),ui("Порядок интерфейсов"),ui("DNS через")});chains->setObjectName("adaptiveChains");
    chains->horizontalHeader()->setSectionResizeMode(1,QHeaderView::ResizeToContents);
    vertical->addWidget(chains,1);
    auto *buttons=new QHBoxLayout;
    auto *add=new QPushButton(ui("Добавить цепочку"));add->setObjectName("adaptiveAdd");
    auto *edit=new QPushButton(ui("Изменить"));auto *remove=new QPushButton(ui("Удалить"));
    for(auto *b:{add,edit,remove})buttons->addWidget(b);
    buttons->addStretch();vertical->addLayout(buttons);
    connect(add,&QPushButton::clicked,this,[this](){editChain(-1);});
    connect(edit,&QPushButton::clicked,this,[this](){if(chains->currentRow()>=0)editChain(chains->currentRow());});
    connect(remove,&QPushButton::clicked,this,[this](){if(chains->currentRow()>=0)chains->removeRow(chains->currentRow());});
    connect(chains,&QTableWidget::cellDoubleClicked,this,[this](int row,int){editChain(row);});
    tabs->addTab(page,ui("Цепочки"));

    auto *results=new QWidget;auto *v=new QVBoxLayout(results);
    notice=note("");v->addWidget(notice);
    auto *filters = new QHBoxLayout;
    cacheSearch = new QLineEdit;
    cacheSearch->setObjectName("adaptiveCacheSearch");
    cacheSearch->setPlaceholderText(ui("Поиск по домену"));
    cacheSearch->setClearButtonEnabled(true);
    cacheInterface = new InterfaceCombo;
    cacheInterface->setObjectName("adaptiveCacheInterface");
    cacheInterface->setAccessibleName(ui("Выходной интерфейс"));
    filters->addWidget(cacheSearch, 1);
    filters->addWidget(cacheInterface);
    v->addLayout(filters);
    auto *find = new QShortcut(QKeySequence(Qt::CTRL | Qt::Key_F), tabs);
    find->setEnabled(false);
    connect(find, &QShortcut::activated, cacheSearch, [this] {
        cacheSearch->setFocus(Qt::ShortcutFocusReason);
        cacheSearch->selectAll();
    });
    cache=grid({ui("Домен"),ui("Выход"),ui("Проверка"),ui("Задержка"),ui("Срок")});cache->setObjectName("adaptiveCache");
    cache->horizontalHeader()->setSectionResizeMode(0,QHeaderView::Stretch);
    for(int col=1;col<5;col++)cache->horizontalHeader()->setSectionResizeMode(col,QHeaderView::ResizeToContents);
    v->addWidget(cache,1);
    auto *actions=new QHBoxLayout;
    auto *reload=new QPushButton(ui("Обновить"));forget=new QPushButton(ui("Забыть выбранный"));
    auto *pin = new QPushButton(ui("Добавить домен…"));
    pin->setObjectName("adaptivePinDomain");
    pin->setEnabled(pinsSupported);
    if (!pinsSupported)
        pin->setToolTip(ui("Обновите системный компонент до 0.3.2"));
    clear = new QPushButton(ui("Сбросить кеш"), this);
    clear->setObjectName("adaptiveResetCache");
    clear->setToolTip(ui("Забыть выбранные автоматически маршруты активного набора"));
    clear->setEnabled(false);
    forget->setEnabled(false);
    editRouteButton = new QPushButton(ui("Изменить"));
    editRouteButton->setObjectName("adaptiveEditRoute");
    editRouteButton->setEnabled(false);
    actions->addWidget(pin);actions->addWidget(editRouteButton);actions->addWidget(reload);actions->addStretch();actions->addWidget(forget);
    v->addLayout(actions);
    tabs->addTab(results,ui("Автомаршруты"));
    connect(reload,&QPushButton::clicked,this,[this](){refresh();});
    connect(clear,&QPushButton::clicked,this,[this](){erase({});});
    connect(pin, &QPushButton::clicked, this, [this]() { editPin(-1); });
    connect(cacheSearch, &QLineEdit::textChanged, this, &AdaptivePanel::filterRoutes);
    connect(cacheInterface, &QComboBox::currentIndexChanged, this, &AdaptivePanel::filterRoutes);
    connect(cache, &QTableWidget::itemSelectionChanged, this, &AdaptivePanel::updateForgetButton);
    connect(cache, &QTableWidget::cellDoubleClicked, this, [this](int, int) { editSelectedRoute(); });
    connect(editRouteButton, &QPushButton::clicked, this, &AdaptivePanel::editSelectedRoute);
    connect(forget, &QPushButton::clicked, this, [this]() {
        const auto *selected = cache->item(cache->currentRow(), 0);
        if (!selected || !selected->isSelected() || cache->isRowHidden(cache->currentRow()))
            return;
        const auto pinned = selected->data(Qt::UserRole);
        if (pinned.isValid()) {
            pins.removeAt(pinned.toInt());
            renderRoutes();
        } else {
            erase(selected->text());
        }
    });
    connect(tabs, &QTabWidget::currentChanged, this, [this, find](int index) {
        const bool showingRoutes = index == firstTab + 2;
        find->setEnabled(showingRoutes);
        if (showingRoutes)
            refresh();
    });
}
void AdaptivePanel::showPages(bool enabled,bool focus){
    if(!enabled && tabs->currentIndex()>=firstTab && tabs->currentIndex()<=firstTab+2)tabs->setCurrentIndex(0);
    for(int i=firstTab;i<=firstTab+2;i++)tabs->setTabVisible(i,enabled);
    if(enabled&&focus)tabs->setCurrentIndex(firstTab);
    clear->setVisible(enabled);
    if (enabled)
        refresh();
}
QJsonObject AdaptivePanel::config()const{
    QJsonArray rows;
    for(int i=0;i<chains->rowCount();++i)rows.append(chains->item(i,0)->data(Qt::UserRole).toJsonObject());
    return {{"order",order->value()},{"chains",rows},{"hours",hours->currentData().toInt()},
        {"timeout_ms",timeout->value()},{"attempts",attempts->value()},{"all_sites",allSites->isChecked()},
        {"persist",persist->isChecked()},{"retry",retry->isChecked()},{"on_change",onChange->isChecked()},
        {"allow_direct",allowDirect->isChecked()},{"pins",pins}};
}
void AdaptivePanel::load(const QJsonObject &a,const QString &selected){
    scope=selected;++requestNumber;
    pins = a["pins"].toArray();
    cachedEntries = {};
    cacheAvailable = false;
    clear->setEnabled(false);
    renderRoutes();
    order->load(a.contains("order")?a["order"].toArray():QJsonArray{"auto","vpn"});
    int h=a["hours"].toInt(24);
    if(hours->findData(h)<0)hours->addItem(QString::number(h)+ui(" ч"),h);
    hours->setCurrentIndex(hours->findData(h));
    timeout->setValue(a["timeout_ms"].toInt(1500));attempts->setValue(a["attempts"].toInt(1));
    allSites->setChecked(a["all_sites"].toBool(true));persist->setChecked(a["persist"].toBool(true));
    retry->setChecked(a["retry"].toBool(true));onChange->setChecked(a["on_change"].toBool(false));
    allowDirect->setChecked(a["allow_direct"].toBool(false));
    chains->setRowCount(0);for(auto c:a["chains"].toArray())setChain(chains->rowCount(),c.toObject());
    if(tabs->isTabVisible(firstTab))refresh();
}
void AdaptivePanel::setChain(int row,const QJsonObject &c){
    if(row==chains->rowCount())chains->insertRow(row);
    auto *domain=new QTableWidgetItem(c["domain"].toString());domain->setData(Qt::UserRole,c);chains->setItem(row,0,domain);
    domain->setToolTip(domainMatchText(c["exact_domain"].toBool()));
    chains->setItem(row,1,new QTableWidgetItem(c["protocol"].toString().toUpper()+" · "+QString::number(c["port"].toInt())));
    QStringList names;for(auto v:c["order"].toArray())names<<label(v.toString());
    auto *path=new QTableWidgetItem(names.join(" → "));path->setToolTip(path->text());chains->setItem(row,2,path);
    const auto dnsVia = c["dns_via"].toString();
    chains->setItem(row, 3, new QTableWidgetItem(dnsVia.isEmpty() ? ui("По цепочке") : label(dnsVia)));
}
void AdaptivePanel::editChain(int row){
    QJsonObject c;if(row>=0)c=chains->item(row,0)->data(Qt::UserRole).toJsonObject();
    auto *editor=new QDialog(this);editor->setAttribute(Qt::WA_DeleteOnClose);editor->setWindowTitle(ui("Цепочка домена"));editor->resize(580,450);
    auto *v=new QVBoxLayout(editor);auto *form=new QFormLayout;
    auto *domain=new QLineEdit(c["domain"].toString());domain->setPlaceholderText("example.org");domain->setObjectName("chainDomain");form->addRow(ui("Домен"),domain);
    auto *match = makeDomainMatchChoice(c["exact_domain"].toBool(), exactDomainsSupported);
    form->addRow(ui("Совпадение имени"), match);
    auto *method=new QComboBox;method->setObjectName("adaptiveChainProtocol");method->addItem(ui("HTTPS · проверять сертификат"),"https");method->addItem(ui("TCP · подключиться к порту"),"tcp");
    method->setCurrentIndex(c["protocol"]=="tcp"?1:0);form->addRow(ui("Проверка"),method);
    auto *port=new QSpinBox;port->setRange(1,65535);port->setValue(c["port"].toInt(443));form->addRow(ui("Порт"),port);
    auto *dns = new InterfaceCombo;
    dns->setObjectName("chainDNS");
    dns->addItem(ui("DNS каждого выхода в цепочке"), QString{});
    addInterfaces(dns, interfaces);
    const auto savedDNS = c["dns_via"].toString();
    includeSavedInterface(dns, savedDNS);
    dns->setCurrentIndex(savedDNS.isEmpty() ? 0 : dns->findData(savedDNS));
    dns->setEnabled(fixedDNSSupported);
    if (!fixedDNSSupported)
        dns->setToolTip(ui("Для выбора DNS обновите системный компонент до 0.3.1"));
    form->addRow(ui("DNS через"), dns);
    v->addLayout(form);
    v->addWidget(note(ui("Для внутреннего домена выберите корпоративный интерфейс в поле «DNS через». Если он недоступен, запрос завершится ошибкой.")));
    auto *path=new InterfaceOrder(interfaces);path->load(row<0?order->value():c["order"].toArray());v->addWidget(path,1);
    auto *buttons = makeSaveButtons(editor, [this,domain,match,method,port,dns,path,editor,row](bool close) mutable {
        const auto host = domainInput(domain->text());
        if(!host.contains('.')||path->value().isEmpty()){QMessageBox::warning(editor,ui("Цепочка"),ui("Укажите домен и хотя бы один интерфейс."));return;}
        for(int i=0;i<chains->rowCount();i++)if(i!=row && chains->item(i,0)->text()==host){QMessageBox::warning(editor,ui("Цепочка"),ui("Домен уже добавлен."));return;}
        QJsonObject chain{{"domain",host},{"protocol",method->currentData().toString()},{"port",port->value()},{"order",path->value()}};
        if (match->currentData().toBool())
            chain["exact_domain"] = true;
        const auto dnsVia = dns->currentData().toString();
        if (!dnsVia.isEmpty())
            chain["dns_via"] = dnsVia;
        if (row < 0)
            row = chains->rowCount();
        setChain(row,chain);
        if (close)
            editor->accept();
    });
    v->addWidget(buttons);
    editor->open();
}
void AdaptivePanel::editSelectedRoute() {
    const auto *selected = cache->item(cache->currentRow(), 0);
    if (!selected || !selected->isSelected() || cache->isRowHidden(cache->currentRow()) || !pinsSupported || resetting)
        return;
    const auto pinned = selected->data(Qt::UserRole);
    if (pinned.isValid()) {
        editPin(pinned.toInt());
        return;
    }
    const auto route = selected->data(Qt::UserRole + 1).toJsonObject();
    auto target = route["target"].toString();
    if (target.isEmpty())
        target = route["device"].toString();
    if (target == "awgd0")
        target = "vpn";
    editPin(-1, {{"domain", route["name"].toString()}, {"target", target}, {"exact_domain", true}});
}

void AdaptivePanel::editPin(int index, QJsonObject suggestion) {
    const auto saved = index >= 0 ? pins[index].toObject() : suggestion;
    auto *editor = new QDialog(this);
    editor->setAttribute(Qt::WA_DeleteOnClose);
    editor->setWindowTitle(index < 0 && suggestion.isEmpty() ? ui("Добавить домен") : ui("Переопределить автомаршрут"));
    auto *layout = new QVBoxLayout(editor);
    auto *form = new QFormLayout;
    auto *domain = new QLineEdit(saved["domain"].toString());
    domain->setObjectName("adaptivePinnedDomain");
    domain->setPlaceholderText("example.org");
    form->addRow(ui("Домен"), domain);
    auto *match = makeDomainMatchChoice(saved["exact_domain"].toBool(), exactDomainsSupported);
    form->addRow(ui("Совпадение имени"), match);
    auto *target = new InterfaceCombo;
    target->setObjectName("adaptivePinnedInterface");
    addInterfaces(target, interfaces);
    const auto savedTarget = saved["target"].toString();
    includeSavedInterface(target, savedTarget);
    target->setPlaceholderText(ui("Выбрать интерфейс…"));
    target->setCurrentIndex(target->findData(savedTarget));
    form->addRow(ui("Выход"), target);
    layout->addLayout(form);
    layout->addWidget(note(ui("Закрепление использует выбранный выход и его DNS в адаптивном режиме. После правок примените настройки маршрутизации.")));
    layout->addWidget(makeSaveButtons(editor, [this, editor, domain, match, target, index](bool close) mutable {
        const auto name = domainInput(domain->text());
        if (!name.contains('.') || target->currentIndex() < 0) {
            QMessageBox::warning(editor, editor->windowTitle(), ui("Укажите домен и выберите интерфейс."));
            return;
        }
        for (int i = 0; i < pins.size(); ++i) {
            if (i != index && pins[i].toObject()["domain"].toString() == name) {
                QMessageBox::warning(editor, editor->windowTitle(), ui("Этот домен уже закреплён."));
                return;
            }
        }
        QJsonObject entry{{"domain", name}, {"target", target->currentData().toString()}};
        if (match->currentData().toBool())
            entry["exact_domain"] = true;
        if (index < 0) {
            index = pins.size();
            pins.append(entry);
        } else {
            pins[index] = entry;
        }
        renderRoutes();
        if (!cache->isRowHidden(index))
            cache->selectRow(index);
        if (close)
            editor->accept();
    }));
    editor->resize(520, 200);
    editor->open();
}

void AdaptivePanel::updateForgetButton() {
    const auto *selected = cache->item(cache->currentRow(), 0);
    const bool visibleSelection = selected && selected->isSelected() && !cache->isRowHidden(cache->currentRow());
    const bool pinned = visibleSelection && selected->data(Qt::UserRole).isValid();
    forget->setText(pinned ? ui("Удалить закрепление") : ui("Забыть выбранный"));
    forget->setEnabled(visibleSelection && !resetting && (pinned ? pinsSupported : cacheAvailable));
    editRouteButton->setEnabled(visibleSelection && !resetting && pinsSupported);
}

void AdaptivePanel::renderRoutes() {
    cache->setRowCount(0);
    QMap<QString, QString> outputs;
    auto addRow = [this, &outputs](const QStringList &cells, QString output) {
        const int row = cache->rowCount();
        cache->insertRow(row);
        for (int column = 0; column < cells.size(); ++column)
            cache->setItem(row, column, new QTableWidgetItem(cells[column]));
        if (output == "awgd0")
            output = "vpn";
        cache->item(row, 1)->setData(Qt::UserRole, output);
        if (!output.isEmpty())
            outputs.insert(output, label(output));
        return cache->item(row, 0);
    };
    for (int index = 0; index < pins.size(); ++index) {
        const auto pin = pins[index].toObject();
        const auto output = pin["target"].toString();
        auto *item = addRow({pin["domain"].toString(), label(output), ui("Вручную"), "—", ui("Бессрочно")}, output);
        item->setData(Qt::UserRole, index);
        item->setToolTip(domainMatchText(pin["exact_domain"].toBool()));
    }
    for (const auto &value : cachedEntries) {
        const auto d = value.toObject();
        const auto name = d["name"].toString();
        const bool pinned = std::any_of(pins.cbegin(), pins.cend(), [&name](const QJsonValue &value) {
            const auto pin = value.toObject();
            const auto domain = pin["domain"].toString();
            return name == domain || (!pin["exact_domain"].toBool() && name.endsWith("." + domain));
        });
        if (pinned)
            continue;
        const auto until = cacheHours
            ? QDateTime::fromSecsSinceEpoch(d["chosen"].toInteger()).addSecs(cacheHours * 3600).toString("dd.MM.yy HH:mm")
            : QString(ui("Бессрочно"));
        const auto device = d["device"].toString(d["target"].toString());
        addRow({name, device, d["protocol"].toString().toUpper()+" "+QString::number(d["port"].toInt()),
                QString::number(d["latency_ms"].toInt())+ui(" мс"), until}, device)->setData(Qt::UserRole + 1, d);
    }
    {
        QSignalBlocker block(cacheInterface);
        const auto selected = cacheInterface->currentData().toString();
        if (!selected.isEmpty())
            outputs.insert(selected, label(selected));
        cacheInterface->clear();
        cacheInterface->addItem(ui("Все интерфейсы"), QString{});
        for (auto item = outputs.cbegin(); item != outputs.cend(); ++item)
            cacheInterface->addItem(item.value(), item.key());
        cacheInterface->setCurrentIndex(qMax(0, cacheInterface->findData(selected)));
    }
    filterRoutes();
}

void AdaptivePanel::filterRoutes() {
    const auto query = cacheSearch->text().trimmed();
    const auto output = cacheInterface->currentData().toString();
    for (int row = 0; row < cache->rowCount(); ++row) {
        const bool matches = cache->item(row, 0)->text().contains(query, Qt::CaseInsensitive)
            && (output.isEmpty() || cache->item(row, 1)->data(Qt::UserRole).toString() == output);
        if (!matches && row == cache->currentRow()) {
            cache->clearSelection();
            cache->setCurrentItem(nullptr);
        }
        cache->setRowHidden(row, !matches);
    }
    updateForgetButton();
}

void AdaptivePanel::refresh(){
    if (resetting || !tabs->isTabVisible(firstTab))
        return;
    const int id=++requestNumber;
    cachedEntries = {};
    cacheAvailable = false;
    clear->setEnabled(false);
    renderRoutes();
    if(demo){notice->setText(ui("В демонстрации запросы не выполняются."));return;}
    notice->setText(ui("Запрашиваем выбор службы…"));
    auto *watcher=new QDBusPendingCallWatcher(bus.asyncCall(call("GetAdaptiveCache")),this);
    connect(watcher,&QDBusPendingCallWatcher::finished,this,[this,id](QDBusPendingCallWatcher *w){
        auto reply=w->reply();w->deleteLater();if(id!=requestNumber)return;
        if(reply.type()==QDBusMessage::ErrorMessage){notice->setText(reply.errorMessage());return;}
        auto result=QJsonDocument::fromJson(reply.arguments().value(0).toByteArray()).object();
        if(result["scope"].toString()!=scope || scope.isEmpty()){notice->setText(ui("Кеш доступен для активного набора после сохранения настроек."));return;}
        cacheHours = result["hours"].toInt();
        cachedEntries = result["entries"].toArray();
        cacheAvailable = true;
        renderRoutes();
        clear->setEnabled(true);
        notice->setText(cachedEntries.isEmpty() ? ui("Пока нет автоматических маршрутов.") : ui("Последние успешные проверки. Сброс действует сразу, новый выбор — при следующем DNS-запросе."));
    });
}
void AdaptivePanel::erase(const QString &name){
    if (resetting || demo || scope.isEmpty())
        return;
    if (name.isEmpty() && QMessageBox::question(this, ui("Сбросить кеш?"),
        ui("Забыть все автоматические маршруты активного набора?"),
        QMessageBox::Yes | QMessageBox::No, QMessageBox::No) != QMessageBox::Yes)
        return;
    resetting = true;
    ++requestNumber;
    clear->setEnabled(false);
    forget->setEnabled(false);
    editRouteButton->setEnabled(false);
    tabs->setCurrentIndex(firstTab + 2);
    notice->setText(ui("Сбрасываем кеш…"));
    const auto selected = scope;
    auto request = call("ClearAdaptiveCache");
    request.setArguments({selected, name});
    auto *watcher = new QDBusPendingCallWatcher(bus.asyncCall(request, 150000), this);
    connect(watcher, &QDBusPendingCallWatcher::finished, this, [this, selected](QDBusPendingCallWatcher *w) {
        const auto reply = w->reply();
        w->deleteLater();
        resetting = false;
        if (scope == selected && reply.type() == QDBusMessage::ErrorMessage) {
            notice->setText(reply.errorMessage());
            clear->setEnabled(true);
            updateForgetButton();
            return;
        }
        refresh();
    });
}
