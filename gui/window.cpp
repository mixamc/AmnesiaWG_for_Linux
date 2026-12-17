// SPDX-License-Identifier: MIT
#include "language.h"
#include "window.h"
#include "dialogbuttons.h"
#include "theme.h"
#include "titlebar.h"
#include "startup.h"
#include "traymenu.h"
#include "routingdialog.h"
#include "interfacechoice.h"
#include <QCursor>
#include <QComboBox>
#include <QSlider>
#include <QSettings>
#include <QSizeGrip>
#include <QToolButton>
#include <QShowEvent>
#include <QWindow>
#ifdef HAVE_KWINDOWSYSTEM
#include <KWindowEffects>
#elif defined(HAVE_XCB_BLUR) && QT_CONFIG(xcb)
#include <xcb/xcb.h>
#include <cstdlib>
#endif
#include <QAction>
#include <QApplication>
#include <QCheckBox>
#include <QCloseEvent>
#include <QDateTime>
#include <QDBusMessage>
#include <QDBusPendingCallWatcher>
#include <QDialog>
#include <QDialogButtonBox>
#include <QFileDialog>
#include <QFileInfo>
#include <QFile>
#include <QDir>
#include <QTemporaryDir>
#include <QFormLayout>
#include <QHeaderView>
#include <QJsonArray>
#include <QJsonDocument>
#include <QLabel>
#include <QLineEdit>
#include <QListWidget>
#include <QMenu>
#include <QMessageBox>
#include <QPlainTextEdit>
#include <QPointer>
#include <QPushButton>
#include <QProcess>
#include <QFrame>
#include <QScrollBar>
#include <QScrollArea>
#include <QSaveFile>
#include <QSignalBlocker>
#include <QSplitter>
#include <QTableWidget>
#include <QTabWidget>
#include <QTimer>
#include <QVBoxLayout>
#include <memory>

static QString bytes(double value) {
    const QStringList units={ui("Б"),ui("КиБ"),ui("МиБ"),ui("ГиБ"),ui("ТиБ")};int i=0;while(value>=1024&&i<units.size()-1){value/=1024;++i;}
    return QString::number(value,'f',i?1:0)+" "+units[i];
}
static QLabel *label(const QString &text,const QString &object={}) {auto *v=new QLabel(text);v->setTextFormat(Qt::PlainText);v->setObjectName(object);v->setWordWrap(true);return v;}

Window::Window(bool demoMode,bool sessionBus,const QString &themeOverride):bus(sessionBus?QDBusConnection::sessionBus():QDBusConnection::systemBus()),demo(demoMode) {
    setWindowTitle("AmnesiaWG");resize(1060,790);setMinimumSize(900,690);
    setWindowFlag(Qt::FramelessWindowHint);
    setAttribute(Qt::WA_TranslucentBackground);
    QSettings preferences;
    darkTheme=(themeOverride.isEmpty()?preferences.value("appearance/theme","dark").toString():themeOverride)!="light";
    transparency=qBound(0,preferences.value("appearance/transparency",22).toInt(),45);
    auto *root=new QWidget;root->setObjectName("glassRoot");root->setAttribute(Qt::WA_StyledBackground);setCentralWidget(root);
    auto *shell=new QVBoxLayout(root);shell->setContentsMargins(15,8,15,12);shell->setSpacing(10);
    auto *titleBar=new TitleBar(root);auto *titleLayout=new QHBoxLayout(titleBar);titleLayout->setContentsMargins(3,0,0,4);titleLayout->setSpacing(9);
    auto *titleIcon=new QLabel;titleIcon->setPixmap(QIcon(":/assets/awgdesktop.png").pixmap(18,18));titleIcon->setAttribute(Qt::WA_TransparentForMouseEvents);titleLayout->addWidget(titleIcon);
    auto *title=label(windowTitle(),"windowTitle");title->setAttribute(Qt::WA_TransparentForMouseEvents);titleLayout->addWidget(title,1);
    auto windowButton=[this,titleLayout](const QString &text,const QString &hint,auto callback){auto *button=new QToolButton;button->setText(text);button->setToolTip(hint);button->setAccessibleName(hint);titleLayout->addWidget(button);connect(button,&QToolButton::clicked,this,callback);return button;};
    auto *settingsButton=windowButton("⚙",ui("Настройки приложения"),[this](){applicationSettings();});settingsButton->setObjectName("applicationSettings");settingsButton->setIcon(QIcon(":/assets/settings.svg"));settingsButton->setText({});
    windowButton("−",ui("Свернуть"),[this](){showMinimized();});windowButton("□",ui("Развернуть"),[this](){if(isMaximized())showNormal();else showMaximized();});windowButton("×",ui("Закрыть"),[this](){close();})->setObjectName("close");shell->addWidget(titleBar);
    auto *layout=new QHBoxLayout;layout->setContentsMargins(0,0,0,0);layout->setSpacing(22);shell->addLayout(layout,1);
    auto *sidebar=new QFrame;sidebar->setObjectName("sidebar");sidebar->setFixedWidth(250);auto *side=new QVBoxLayout(sidebar);side->setContentsMargins(17,23,17,18);side->setSpacing(12);
    auto *brand=label("AmneziaWG","brand");side->addWidget(brand);side->addWidget(label("DESKTOP  /  LINUX","muted"));side->addSpacing(22);side->addWidget(label(ui("ПРОФИЛИ"),"muted"));
    profiles=new QListWidget;side->addWidget(profiles,1);
    importButton=new QPushButton(ui("Импорт .conf / ZIP"));newButton=new QPushButton(ui("Создать профиль"));side->addWidget(importButton);side->addWidget(newButton);
    side->addSpacing(10);side->addWidget(label("AmnesiaWG for Linux · v"+QCoreApplication::applicationVersion(),"muted"));layout->addWidget(sidebar);
    auto *main=new QVBoxLayout;main->setSpacing(15);layout->addLayout(main,1);
    main->addWidget(label(ui("ВАШЕ ПОДКЛЮЧЕНИЕ"),"muted"));headline=label(ui("Выберите профиль"),"headline");main->addWidget(headline);
    banner=label("","banner");banner->hide();banner->setTextInteractionFlags(Qt::TextSelectableByMouse);main->addWidget(banner);
    installButton=new QPushButton(ui("Установить системный компонент"));installButton->setObjectName("firstRunInstall");installButton->hide();main->addWidget(installButton);connect(installButton,&QPushButton::clicked,this,&Window::installSystem);
    auto *card=new QFrame;card->setObjectName("card");auto *cardLayout=new QVBoxLayout(card);cardLayout->setContentsMargins(20,18,20,18);cardLayout->setSpacing(10);
    auto *statusRow=new QHBoxLayout;statusLabel=label(ui("●  Проверяем службу…"),"status");statusRow->addWidget(statusLabel,1);connectButton=new QPushButton(ui("Подключить"));connectButton->setObjectName("primary");statusRow->addWidget(connectButton);cardLayout->addLayout(statusRow);
    detail=label(ui("Импортируйте конфигурацию, чтобы начать."),"muted");cardLayout->addWidget(detail);
    auto *metrics=new QHBoxLayout;auto *left=new QVBoxLayout;left->addWidget(label(ui("ПОЛУЧЕНО / ОТПРАВЛЕНО"),"muted"));traffic=label("— / —","metric");left->addWidget(traffic);metrics->addLayout(left,1);
    auto *right=new QVBoxLayout;right->addWidget(label(ui("ПОСЛЕДНИЙ HANDSHAKE"),"muted"));handshake=label("—","metric");right->addWidget(handshake);metrics->addLayout(right,1);
    routingButton=new QPushButton(ui("Маршрутизация"));routingButton->setObjectName("routingButton");routingButton->setMinimumSize(150,44);routingButton->setToolTip(ui("Правила по доменам, IP и приложениям"));metrics->addWidget(routingButton,0,Qt::AlignVCenter);connect(routingButton,&QPushButton::clicked,this,&Window::openRouting);
    cardLayout->addSpacing(10);cardLayout->addLayout(metrics);main->addWidget(card);
    killSwitch=new QCheckBox(ui("Kill switch — блокировать доступ в обход VPN"));autoconnect=new QCheckBox(ui("Подключать выбранный профиль при запуске службы"));
    killSwitch->setToolTip(ui("Блокировка IPv4 и IPv6 сохраняется после отключения VPN. Явно разрешённые выходы из правил маршрутизации остаются доступными."));main->addWidget(killSwitch);main->addWidget(label(ui("Kill switch сохраняет блокировку, кроме разрешённых правил маршрутизации."),"muted"));main->addWidget(autoconnect);
    auto *actions=new QHBoxLayout;editButton=new QPushButton(ui("Редактировать"));deleteButton=new QPushButton(ui("Удалить"));exportButton=new QPushButton(ui("Экспорт профилей"));actions->addWidget(editButton);actions->addWidget(deleteButton);actions->addStretch();actions->addWidget(exportButton);main->addLayout(actions);
    auto *tabs=new QTabWidget;peers=new QTableWidget(0,4);peers->setHorizontalHeaderLabels({"Endpoint","Allowed IPs",ui("Получено"),ui("Отправлено")});peers->horizontalHeader()->setSectionResizeMode(QHeaderView::Stretch);peers->verticalHeader()->hide();peers->setEditTriggers(QAbstractItemView::NoEditTriggers);peers->setSelectionBehavior(QAbstractItemView::SelectRows);peers->setMinimumHeight(100);tabs->addTab(peers,ui("Узлы"));
    logs=new QPlainTextEdit;logs->setReadOnly(true);logs->setPlaceholderText(ui("Здесь появятся события службы. Приватные ключи не записываются."));tabs->addTab(logs,ui("Журнал"));main->addWidget(tabs,1);
    footer=label(ui("Служба работает отдельно от окна приложения."),"muted");auto *footerRow=new QHBoxLayout;footerRow->addWidget(footer,1);footerRow->addWidget(new QSizeGrip(this));main->addLayout(footerRow);
    connect(profiles,&QListWidget::currentRowChanged,this,[this](){updateActions();});
    connect(importButton,&QPushButton::clicked,this,&Window::importFiles);
    connect(newButton,&QPushButton::clicked,this,[this](){call("GenerateKey",{},[this](const QVariantList &args){auto data=QJsonDocument::fromJson(args.value(0).toString().toUtf8()).object();editor({},ui("Новый туннель"),"[Interface]\nPrivateKey = "+data["private_key"].toString()+ui("\nAddress = 10.0.0.2/32\nDNS = 1.1.1.1\n\n[Peer]\nPublicKey = <публичный ключ сервера>\nEndpoint = <адрес сервера>:51820\nAllowedIPs = 0.0.0.0/0, ::/0\nPersistentKeepalive = 25\n"),data["public_key"].toString());});});
    connect(editButton,&QPushButton::clicked,this,[this](){QString id=selectedID();call("ReadProfile",{id},[this,id](const QVariantList &args){auto p=QJsonDocument::fromJson(args.value(0).toString().toUtf8()).object();editor(id,p["name"].toString(),p["config"].toString());});});
    connect(deleteButton,&QPushButton::clicked,this,[this](){if(QMessageBox::question(this,ui("Удаление профиля"),ui("Удалить выбранный профиль?"))==QMessageBox::Yes)call("DeleteProfile",{selectedID()});});
    connect(exportButton,&QPushButton::clicked,this,&Window::exportProfiles);
    connect(connectButton,&QPushButton::clicked,this,[this](){if(!current["active_id"].toString().isEmpty())call("Disconnect");else call("Connect",{selectedID()});});
    connect(killSwitch,&QCheckBox::clicked,this,[this](bool enabled){
        {QSignalBlocker block(killSwitch);killSwitch->setChecked(current["kill_switch"].toBool());}
        if(enabled && current["active_id"].toString().isEmpty() && QMessageBox::question(this,ui("Включить kill switch?"),ui("VPN отключён. Kill switch заблокирует обычный доступ к сети, пока вы не подключитесь к VPN или не выключите его.\n\nДля первого подключения по имени сервера сначала подключитесь к VPN, чтобы сохранить адрес сервера."))!=QMessageBox::Yes)return;
        call("SetKillSwitch",{enabled});
    });
    connect(autoconnect,&QCheckBox::clicked,this,[this](bool enabled){{QSignalBlocker block(autoconnect);autoconnect->setChecked(!current["autoconnect"].toString().isEmpty() && current["autoconnect"].toString()==selectedID());}call("SetAutoconnect",{enabled?selectedID():QString()});});
    applyTheme();
    setupTray();timer=new QTimer(this);connect(timer,&QTimer::timeout,this,&Window::refresh);timer->start(2000);
    if(demo){
        QJsonObject state{{"status","connected"},{"active_id","demo-1"},{"active_name",ui("Основной VPN")},{"kill_switch",true},{"protected",true},{"autoconnect","demo-1"},
            {"profiles",QJsonArray{QJsonObject{{"id","demo-1"},{"name",ui("Основной VPN")}},QJsonObject{{"id","demo-2"},{"name",ui("Резервный сервер")}}}},
            {"peers",QJsonArray{QJsonObject{{"endpoint","203.0.113.42:51820"},{"allowed_ips","0.0.0.0/0, ::/0"},{"handshake",QDateTime::currentSecsSinceEpoch()-18},{"rx",287300000},{"tx",52800000}}}},
            {"logs",QJsonArray{ui("Демонстрация интерфейса. Сеть не изменяется."),ui("Туннель запущен. Kill switch включён: IPv4 + IPv6.")}}};
        serviceOK=true;applyState(state);
    }else {updateActions();refresh();}
}

static void setWindowBlur(QWindow *window, bool enabled) {
    if(!window || QGuiApplication::platformName()=="offscreen")return;
#ifdef HAVE_KWINDOWSYSTEM
    KWindowEffects::enableBlurBehind(window,enabled);
#elif defined(HAVE_XCB_BLUR) && QT_CONFIG(xcb)
    auto *x11=qApp->nativeInterface<QNativeInterface::QX11Application>();
    if(!x11)return;
    auto *connection=x11->connection();
    constexpr char property[]="_KDE_NET_WM_BLUR_BEHIND_REGION";
    auto *reply=xcb_intern_atom_reply(connection,xcb_intern_atom(connection,0,sizeof(property)-1,property),nullptr);
    if(!reply)return;
    if(enabled)xcb_change_property(connection,XCB_PROP_MODE_REPLACE,window->winId(),reply->atom,XCB_ATOM_CARDINAL,32,0,nullptr);
    else xcb_delete_property(connection,window->winId(),reply->atom);
    std::free(reply);
    xcb_flush(connection);
#else
    Q_UNUSED(enabled)
#endif
}
QString Window::selectedID()const {auto *item=profiles->currentItem();return item?item->data(Qt::UserRole).toString():QString();}
void Window::applyTheme() {
    setStyleSheet(glassStyle(darkTheme,transparency));
    if(trayMenu)trayMenu->setAppearance(darkTheme,transparency);
    setProperty("appearanceTheme",darkTheme?"dark":"light");
    QPalette palette;
    const QColor foreground(darkTheme?"#eeeeee":"#202020");
    const QColor background(darkTheme?"#252525":"#f5f5f5");
    palette.setColor(QPalette::Window,background);palette.setColor(QPalette::Base,background);
    palette.setColor(QPalette::WindowText,foreground);palette.setColor(QPalette::Text,foreground);
    palette.setColor(QPalette::Button,background);palette.setColor(QPalette::ButtonText,foreground);
    palette.setColor(QPalette::Highlight,darkTheme?QColor("#555555"):QColor("#d0d0d0"));palette.setColor(QPalette::HighlightedText,foreground);
    qApp->setPalette(palette);
    setWindowBlur(windowHandle(),transparency>0);
}
void Window::showEvent(QShowEvent *event) {
    QMainWindow::showEvent(event);
    QTimer::singleShot(0,this,[this](){setWindowBlur(windowHandle(),transparency>0);});
}
void Window::showError(const QString &message){QMessageBox::warning(this,"AmneziaWG Desktop",message);}
void Window::call(const QString &method,const QVariantList &args,std::function<void(const QVariantList &)> success) {
    if(demo){showError(ui("Это демонстрация интерфейса. Запустите приложение без --demo для работы с VPN."));return;}
    if(busy)return;
    busy=true;updateActions();footer->setText(ui("Выполняем операцию… При необходимости подтвердите системный запрос пароля."));
    auto message=QDBusMessage::createMethodCall("org.amneziawg.Desktop1","/org/amneziawg/Desktop1","org.amneziawg.Desktop1",method);message.setArguments(args);
    auto *watcher=new QDBusPendingCallWatcher(bus.asyncCall(message,150000),this);
    connect(watcher,&QDBusPendingCallWatcher::finished,this,[this,success](QDBusPendingCallWatcher *w){
        auto reply=w->reply();w->deleteLater();busy=false;updateActions();
        if(reply.type()==QDBusMessage::ErrorMessage){showError(reply.errorMessage());refresh();return;}
        if(success)success(reply.arguments());
        refresh();
    });
}
QString Window::componentStatus() const {
    return serviceOK ? ui("Версия службы: ")+current["version"].toString(ui("неизвестна")) : ui("Служба недоступна");
}
void Window::serviceUnavailable(const QString &reason, bool missing) {
    serviceOK=false;
    const bool bundled=!qEnvironmentVariableIsEmpty("APPDIR");
    const bool setup=missing && bundled;
    statusLabel->setText(setup ? ui("●  Требуется установка") : ui("●  Служба недоступна"));
    banner->setText(setup ? ui("Движок AmneziaWG и утилиты уже в AppImage. Установите системный компонент один раз и подтвердите запрос администратора.") : reason);
    banner->setToolTip(reason);
    banner->show();
    installButton->setVisible(bundled && bus.isConnected());
    detail->setText(setup ? ui("После установки импортируйте профиль .conf или ZIP.") : ui("Не удалось проверить состояние VPN и kill switch."));
    traffic->setText("—");handshake->setText("—");peers->setRowCount(0);
    footer->setText(setup ? ui("Установка не подключает новый профиль автоматически.") : ui("Проверьте системную службу awgdesktop и D-Bus."));
    tray->setToolTip(ui("AmneziaWG: служба недоступна"));
    updateActions();
}
void Window::refresh() {
    if(demo||polling||busy)return;
    if(!bus.isConnected()){
        serviceUnavailable(ui("Нет связи с D-Bus. Проверьте системную шину и перезапустите приложение."),false);
        return;
    }
    polling=true;
    auto message=QDBusMessage::createMethodCall("org.amneziawg.Desktop1","/org/amneziawg/Desktop1","org.amneziawg.Desktop1","GetState");
    auto *watcher=new QDBusPendingCallWatcher(bus.asyncCall(message,10000),this);
    connect(watcher,&QDBusPendingCallWatcher::finished,this,[this](QDBusPendingCallWatcher *w){
        auto reply=w->reply();w->deleteLater();polling=false;
        if(busy)return;
        if(reply.type()==QDBusMessage::ErrorMessage){
            serviceUnavailable(ui("Не удалось связаться со службой AmneziaWG Desktop.\n")+reply.errorMessage(),
                               reply.errorName()=="org.freedesktop.DBus.Error.ServiceUnknown");
            return;
        }
        QJsonParseError error;auto json=QJsonDocument::fromJson(reply.arguments().value(0).toString().toUtf8(),&error);
        if(error.error!=QJsonParseError::NoError || !json.isObject() || !json.object()["profiles"].isArray()){
            serviceUnavailable(ui("Некорректный ответ системной службы. Проверьте версию компонента."),false);
            return;
        }
        serviceOK=true;banner->setToolTip({});installButton->hide();applyState(json.object());
    });
}
void Window::applyState(const QJsonObject &state) {
    current=state;QString selected=selectedID();if(selected.isEmpty())selected=state["active_id"].toString();
    {QSignalBlocker blocker(profiles);profiles->clear();for(const auto &value:state["profiles"].toArray()){auto p=value.toObject();auto *item=new QListWidgetItem(p["name"].toString(),profiles);item->setData(Qt::UserRole,p["id"].toString());if(p["id"].toString()==selected)profiles->setCurrentItem(item);}if(!profiles->currentItem()&&profiles->count())profiles->setCurrentRow(0);}
    bool active=!state["active_id"].toString().isEmpty();bool protectedNow=state["protected"].toBool();
    statusLabel->setText(active?ui("●  Туннель включён"):protectedNow?ui("●  Доступ к сети заблокирован"):ui("●  VPN отключён"));
    detail->setText(active?ui("Активный профиль: ")+state["active_name"].toString():protectedNow?ui("Kill switch включён. Подключитесь к VPN или выключите блокировку."):profiles->count()?ui("Подключитесь к профилю, чтобы направить трафик через VPN."):ui("Импортируйте .conf или ZIP либо создайте профиль."));
    double rx=0,tx=0; qint64 last=0;auto peerList=state["peers"].toArray();peers->setRowCount(peerList.size());
    for(int i=0;i<peerList.size();++i){auto p=peerList[i].toObject();rx+=p["rx"].toDouble();tx+=p["tx"].toDouble();last=qMax(last,p["handshake"].toInteger());QStringList values={p["endpoint"].toString(),p["allowed_ips"].toString(),bytes(p["rx"].toDouble()),bytes(p["tx"].toDouble())};for(int c=0;c<values.size();++c)peers->setItem(i,c,new QTableWidgetItem(values[c]));}
    traffic->setText(active?bytes(rx)+" / "+bytes(tx):"— / —");
    qint64 age=last?QDateTime::currentSecsSinceEpoch()-last:0;handshake->setText(last?QString::number(qMax(qint64(0),age))+ui(" сек. назад"):active?ui("Ожидание…"):"—");
    QString error=state["error"].toString();
    if(state["kill_switch"].toBool()&&!protectedNow)error=ui("Kill switch запрошен, но правила firewall не подтверждены.\n")+error;
    if(active && (!last || age>180) && error.isEmpty())error=ui("Нет свежего handshake. Проверьте доступность сервера и параметры конфигурации.");
    if(demo)error=ui("Демонстрация интерфейса — сеть не изменяется.");
    banner->setText(error);banner->setVisible(!error.isEmpty());
    QStringList events;for(const auto &v:state["logs"].toArray())events<<v.toString();QString text=events.join('\n');if(logs->toPlainText()!=text){logs->setPlainText(text);logs->verticalScrollBar()->setValue(logs->verticalScrollBar()->maximum());}
    {QSignalBlocker block(killSwitch);killSwitch->setChecked(state["kill_switch"].toBool());}
    footer->setText(demo?ui("Предпросмотр · AmneziaWG Desktop ")+QCoreApplication::applicationVersion():ui("Служба активна · закрытие окна не отключает VPN"));
    tray->setToolTip(active?"AmneziaWG: "+state["active_name"].toString():protectedNow?ui("AmneziaWG: сеть заблокирована"):ui("AmneziaWG: отключён"));updateActions();
}
void Window::updateActions() {
    installButton->setEnabled(!busy&&!installingSystem);
    emit systemComponentBusyChanged(busy||installingSystem);
    bool usable=serviceOK&&!busy&&!current["busy_other"].toBool();QString id=selectedID();bool active=serviceOK&&!current["active_id"].toString().isEmpty();
    headline->setText(profiles->currentItem()?profiles->currentItem()->text():ui("Выберите профиль"));
    connectButton->setText(busy?ui("Выполняется…"):active?ui("Отключить VPN"):ui("Подключить"));connectButton->setEnabled(usable&&(active||!id.isEmpty()));
    importButton->setEnabled(serviceOK&&!busy);newButton->setEnabled(serviceOK&&!busy);editButton->setEnabled(usable&&!id.isEmpty()&&id!=current["active_id"].toString());deleteButton->setEnabled(editButton->isEnabled());exportButton->setEnabled(serviceOK&&!busy&&profiles->count()>0);killSwitch->setEnabled(usable);autoconnect->setEnabled(usable&&!id.isEmpty());
    {QSignalBlocker block(autoconnect);autoconnect->setChecked(!id.isEmpty()&&id==current["autoconnect"].toString());}
    if(trayMenu)trayMenu->setState(serviceOK?current:QJsonObject{},serviceOK,busy);
    if(trayUnlock)trayUnlock->setEnabled(usable&&current["kill_switch"].toBool());
    if(trayRouting)trayRouting->setEnabled(serviceOK&&!busy);
    routingButton->setEnabled(serviceOK&&!busy);
}
void Window::editor(const QString &id,const QString &name,const QString &config,const QString &publicKey) {
    auto *dialog=new QDialog(this);dialog->setAttribute(Qt::WA_DeleteOnClose);dialog->setWindowTitle(id.isEmpty()?ui("Новый профиль"):ui("Редактирование профиля"));dialog->resize(720,650);
    auto *layout=new QVBoxLayout(dialog);auto *nameInput=new QLineEdit(name);nameInput->setMaxLength(80);layout->addWidget(label(ui("Название профиля")));layout->addWidget(nameInput);
    if(!publicKey.isEmpty()){auto *pub=label(ui("Публичный ключ клиента: ")+publicKey);pub->setTextInteractionFlags(Qt::TextSelectableByMouse);layout->addWidget(pub);}
    layout->addWidget(label(ui("Конфигурация AmneziaWG · настройки протокола сохраняются без изменений"),"muted"));auto *text=new QPlainTextEdit(config);layout->addWidget(text,1);
    layout->addWidget(label(ui("Конфиг содержит приватный ключ. Скрипты PreUp/PostUp/PreDown/PostDown не выполняются."),"muted"));
    auto *status = label({}, "muted");
    status->hide();
    layout->addWidget(status);
    connect(nameInput, &QLineEdit::textChanged, status, &QWidget::hide);
    connect(text, &QPlainTextEdit::textChanged, status, &QWidget::hide);
    const auto profileID = std::make_shared<QString>(id);
    auto *buttons = makeSaveButtons(dialog, [this, dialog, profileID, nameInput, text, status](bool close) {
        if (nameInput->text().trimmed().isEmpty()) {
            showError(ui("Укажите название профиля"));
            return;
        }
        const QPointer<QDialog> guard(dialog);
        call("SaveProfile", {*profileID, nameInput->text(), text->toPlainText()},
            [guard, profileID, status, close](const QVariantList &reply) {
                if (!guard)
                    return;
                *profileID = reply.value(0).toString();
                if (close) {
                    guard->accept();
                } else {
                    guard->setWindowTitle(ui("Редактирование профиля"));
                    status->setText(ui("Профиль сохранён."));
                    status->show();
                }
            });
    });
    connect(this, &Window::systemComponentBusyChanged, buttons, [buttons](bool waiting) {
        buttons->button(QDialogButtonBox::Save)->setEnabled(!waiting);
        buttons->button(QDialogButtonBox::Apply)->setEnabled(!waiting);
    });
    layout->addWidget(buttons);
    dialog->open();
}
void Window::importFiles() {
    auto paths=QFileDialog::getOpenFileNames(this,ui("Импорт конфигураций"),{},ui("Конфигурации AmneziaWG (*.conf *.zip)"));if(paths.isEmpty())return;
    auto files=std::make_shared<ConfigFiles>();try{for(const auto &path:paths){auto next=readConfigs(path);if(files->size()+next.size()>256)throw std::runtime_error(ui("Можно импортировать не более 256 профилей за раз").toStdString());files->append(next);}}catch(const std::exception &e){showError(QString::fromUtf8(e.what()));return;}
    importNext(files,0,std::make_shared<QStringList>());
}
void Window::importNext(std::shared_ptr<ConfigFiles> files,int index,std::shared_ptr<QStringList> errors) {
    Q_UNUSED(errors)
    if(index>=files->size()){refresh();return;}
    auto file=files->at(index);call("SaveProfile",{QString(),file.first,QString::fromUtf8(file.second)},[this,files,index,errors](const QVariantList &){importNext(files,index+1,errors);});
}
void Window::exportProfiles() {
    if(QMessageBox::warning(this,ui("Экспорт приватных ключей"),ui("ZIP будет содержать приватные ключи всех ваших профилей. Храните его в безопасном месте."),QMessageBox::Ok|QMessageBox::Cancel)!=QMessageBox::Ok)return;
    QString path=QFileDialog::getSaveFileName(this,ui("Экспорт профилей"),"amneziawg-profiles.zip","ZIP (*.zip)");if(path.isEmpty())return;if(!path.endsWith(".zip",Qt::CaseInsensitive))path+=".zip";
    auto ids=std::make_shared<QStringList>();for(const auto &p:current["profiles"].toArray())ids->append(p.toObject()["id"].toString());exportNext(std::make_shared<ConfigFiles>(),ids,0,path);
}
void Window::exportNext(std::shared_ptr<ConfigFiles> files,std::shared_ptr<QStringList> ids,int index,const QString &path) {
    if(index>=ids->size()){try{writeConfigs(path,*files);QMessageBox::information(this,ui("Экспорт"),ui("Профили сохранены."));}catch(const std::exception &e){showError(QString::fromUtf8(e.what()));}return;}
    call("ReadProfile",{ids->at(index)},[this,files,ids,index,path](const QVariantList &args){auto p=QJsonDocument::fromJson(args.value(0).toString().toUtf8()).object();files->append({p["name"].toString(),p["config"].toString().toUtf8()});exportNext(files,ids,index+1,path);});
}
void Window::setupTray() {
    tray=new QSystemTrayIcon(QIcon(":/assets/awgdesktop.png"),this);trayMenu=new TrayMenu(this);trayMenu->setAppearance(darkTheme,transparency);
    connect(trayMenu,&TrayMenu::startRequested,this,[this](const QString &id){startTrayProfile(id);});
    connect(trayMenu,&TrayMenu::stopRequested,this,[this](const QString &id){if(id==current["active_id"].toString()){trayMenu->hide();call("Disconnect");}});
    connect(trayMenu,&TrayMenu::restartRequested,this,[this](const QString &id){startTrayProfile(id,true);});
    auto command=[this](const QString &command){
        if(command=="open")OpenWindow();else if(command=="settings"){OpenWindow();applicationSettings();}
        else if(command=="routing"){OpenWindow();openRouting();}
        else if(command=="unlock")call("SetKillSwitch",{false});else if(command=="install"){OpenWindow();installSystem();}
        else if(command=="hide")close();else if(command=="quit")qApp->quit();
    };
    connect(trayMenu,&TrayMenu::commandRequested,this,command);
    auto *nativeMenu=new QMenu(this);
    nativeMenu->addAction(ui("Профили и трафик"),this,[this,nativeMenu](){nativeMenu->hide();QTimer::singleShot(0,this,[this](){refresh();trayMenu->popupForTray(tray->geometry());});});
    nativeMenu->addSeparator();
    auto addCommand=[this,nativeMenu,command](const QString &text,const QString &name){return nativeMenu->addAction(text,this,[command,name](){command(name);});};
    addCommand(ui("Открыть AmneziaWG"),"open");addCommand(ui("Настройки приложения"),"settings");
    trayRouting=addCommand(ui("Настройки маршрутизации"),"routing");
    trayUnlock=addCommand(ui("Выключить kill switch"),"unlock");addCommand(ui("Установить системный компонент"),"install");addCommand(ui("Скрыть окно"),"hide");nativeMenu->addSeparator();addCommand(ui("Выйти из приложения"),"quit");tray->setContextMenu(nativeMenu);
    // Keep this popup local: exporting QWidgetAction over KDE's D-Bus menu
    // protocol would discard the embedded scroll area and profile buttons.
    connect(tray,&QSystemTrayIcon::activated,this,[this](QSystemTrayIcon::ActivationReason reason){
        if(reason==QSystemTrayIcon::DoubleClick){trayMenu->hide();OpenWindow();}
        else if(reason==QSystemTrayIcon::Trigger){if(trayMenu->isVisible())trayMenu->hide();else{refresh();trayMenu->popupForTray(tray->geometry());}}
    });
    // Register even if the desktop's tray appears after this process starts.
    tray->show();
}
void Window::OpenWindow() {
    if(trayMenu)trayMenu->hide();
    showNormal();raise();activateWindow();
}
void Window::startTrayProfile(const QString &id,bool restart) {
    if(busy||!serviceOK||current["busy_other"].toBool())return;
    bool exists=false;for(const auto &profile:current["profiles"].toArray())if(profile.toObject()["id"].toString()==id)exists=true;
    if(!exists)return;
    const auto active=current["active_id"].toString();
    if(restart&&active!=id)return;
    if(!restart&&active==id)return;
    trayMenu->hide();
    if(!active.isEmpty())call("Disconnect",{},[this,id](const QVariantList &){call("Connect",{id});});
    else call("Connect",{id});
}
void Window::showOnStartup(bool startInTray) {
    const bool hide=Startup::shouldHideWindow(startInTray,QSystemTrayIcon::isSystemTrayAvailable());
    if(hide){qApp->setQuitOnLastWindowClosed(false);return;}
    OpenWindow();
}
void Window::openRouting() {
    auto open=[this](const QJsonObject &payload){auto *dialog=new RoutingDialog(bus,payload,selectedID(),demo,this);connect(dialog,&RoutingDialog::routingSaved,this,&Window::refresh);dialog->open();};
    if(demo){
        QJsonArray rows{QJsonObject{{"id","aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},{"enabled",true},{"kind","domain"},{"value","example.com"},{"target","vpn"}},QJsonObject{{"id","bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"},{"enabled",true},{"kind","ip"},{"value","192.0.2.0/24"},{"target","wlan0"}},QJsonObject{{"id","cccccccccccccccccccccccccccccccc"},{"enabled",true},{"kind","application"},{"value","/usr/bin/firefox"},{"target","vpn"},{"arguments",QJsonArray{}}}};
        open({{"store",QJsonObject{{"scope","global"},{"global",QJsonObject{{"enabled",true},{"mode","whitelist"},{"direct_interface","auto"},{"rules",rows}}},{"profiles",QJsonObject{}}}},{"profiles",current["profiles"]},{"active_id",current["active_id"]},{"interfaces",QJsonArray{QJsonObject{{"name","wlan0"},{"up",true}}}}});return;
    }
    if(!current["routing_available"].toBool()){
        auto *box=new QMessageBox(QMessageBox::Information,ui("Нужен новый системный компонент"),ui("Обновите системный компонент из этой сборки, чтобы использовать маршрутизацию. Во время обновления VPN-служба будет перезапущена."),QMessageBox::Close,this);box->setAttribute(Qt::WA_DeleteOnClose);auto *update=box->addButton(ui("Обновить компонент"),QMessageBox::ActionRole);connect(update,&QAbstractButton::clicked,this,&Window::installSystem);box->open();return;
    }
    call("GetRouting",{},[open](const QVariantList &args){auto data=QJsonDocument::fromJson(args.value(0).toString().toUtf8());open(data.object());});
}
void Window::applicationSettings() {
    auto *dialog=new QDialog(this);dialog->setAttribute(Qt::WA_DeleteOnClose);dialog->setWindowTitle(ui("Настройки приложения"));dialog->setMinimumSize(520,640);dialog->resize(540,680);
    auto *root = new QVBoxLayout(dialog);
    auto *scroll = new QScrollArea;
    scroll->setObjectName("routingScroll");
    scroll->viewport()->setObjectName("routingScrollViewport");
    scroll->setFrameShape(QFrame::NoFrame);
    scroll->setWidgetResizable(true);
    auto *body = new QWidget;
    body->setObjectName("routingScrollBody");
    scroll->setWidget(body);
    body->setAutoFillBackground(false);
    root->addWidget(scroll, 1);
    auto *layout=new QVBoxLayout(body);layout->setSpacing(14);
    auto *theme=new QComboBox;theme->setObjectName("settingsTheme");theme->setMinimumHeight(34);theme->addItem(ui("Тёмная"),"dark");theme->addItem(ui("Светлая"),"light");theme->setCurrentIndex(darkTheme?0:1);theme->setAccessibleName(ui("Тема интерфейса"));
    auto *appearance=new QFormLayout;appearance->addRow(ui("Тема интерфейса"),theme);
    auto *language = new QComboBox;
    language->setObjectName("settingsLanguage");
    language->addItem("Русский", "ru");
    language->addItem("English", "en");
    language->setCurrentIndex(QSettings().value("appearance/language", "ru").toString() == "en" ? 1 : 0);
    appearance->addRow(ui("Язык интерфейса"), language);
    auto *opacityRow=new QHBoxLayout;auto *slider=new QSlider(Qt::Horizontal);slider->setObjectName("settingsTransparency");slider->setRange(0,45);slider->setValue(transparency);slider->setAccessibleName(ui("Прозрачность окна"));auto *value=label(QString::number(transparency)+"%");value->setMinimumWidth(36);opacityRow->addWidget(slider,1);opacityRow->addWidget(value);appearance->addRow(ui("Прозрачность"),opacityRow);layout->addLayout(appearance);
    connect(slider,&QSlider::valueChanged,dialog,[value](int amount){value->setText(QString::number(amount)+"%");});
    layout->addWidget(label(ui("Размытие фона зависит от композитора."),"muted"));
    auto *login=new QCheckBox(ui("Запускать при входе в систему"));login->setObjectName("launchAtLogin");login->setChecked(Startup::autostartEnabled());login->setEnabled(!demo);layout->addWidget(login);
    auto *inTray=new QCheckBox(ui("Запускать в трее"));inTray->setObjectName("startInTray");inTray->setChecked(QSettings().value("startup/startInTray",false).toBool());layout->addWidget(inTray);
    layout->addWidget(label(ui("Окно можно открыть нажатием на значок в трее или через его меню. Если трей недоступен, откроется обычное окно."),"muted"));
    layout->addWidget(label(ui("Автоподключение VPN настраивается отдельно на главном экране. Закрытие окна не отключает VPN."),"muted"));
    if(demo)layout->addWidget(label(ui("В демонстрации автозапуск при входе не изменяется."),"muted"));
    auto *componentTitle=label(ui("Системный компонент"));componentTitle->setStyleSheet("font-weight:600;");layout->addWidget(componentTitle);
    auto *componentInfo=label(ui("Служба VPN, движок туннеля и помощник запуска приложений. Установка обновит файлы из открытой AppImage и перезапустит VPN-службу. Профили сохранятся."),"muted");componentInfo->setWordWrap(true);layout->addWidget(componentInfo);
    auto *componentVersion=label(componentStatus(),"muted");componentVersion->setObjectName("systemComponentVersion");layout->addWidget(componentVersion);
    connect(this,&Window::systemComponentBusyChanged,componentVersion,[this,componentVersion](bool){componentVersion->setText(componentStatus());});
    auto *componentButton=new QPushButton(ui("Установить / обновить системный компонент"));componentButton->setObjectName("settingsSystemComponent");componentButton->setEnabled(!demo&&!busy&&!installingSystem);layout->addWidget(componentButton);
    connect(this,&Window::systemComponentBusyChanged,componentButton,[this,componentButton](bool waiting){componentButton->setEnabled(!demo&&!waiting);});
    connect(componentButton,&QPushButton::clicked,this,&Window::installSystem);
    auto *routingTitle = label(ui("Маршрутизация"));
    routingTitle->setStyleSheet("font-weight:600;");
    layout->addWidget(routingTitle);
    auto addRoutingAction = [this, layout](const QString &text, const char *name, auto slot) {
        auto *button = new QPushButton(text);
        button->setObjectName(name);
        button->setEnabled(!demo && serviceOK && current["routing_available"].toBool() && !busy);
        connect(this, &Window::systemComponentBusyChanged, button, [this, button](bool waiting) {
            button->setEnabled(!demo && serviceOK && current["routing_available"].toBool() && !waiting);
        });
        connect(button, &QPushButton::clicked, this, slot);
        layout->addWidget(button);
    };
    addRoutingAction(ui("Интерфейсы в выпадающем меню…"), "routingInterfaceSettings", &Window::chooseRoutingInterfaces);
    addRoutingAction(ui("Создать конфиг маршрутизации…"), "routingExportConfig", &Window::exportRouting);
    addRoutingAction(ui("Загрузить конфиг маршрутизации…"), "routingImportConfig", &Window::importRouting);
    addRoutingAction(ui("Удалить конфиг режима…"), "routingDeleteMode", &Window::deleteRoutingMode);
    addRoutingAction(ui("Сбросить настройки маршрутизации…"), "routingResetSettings", &Window::resetRouting);
    auto *status = label({}, "muted");
    status->hide();
    root->addWidget(status);
    connect(login, &QCheckBox::toggled, status, &QWidget::hide);
    connect(inTray, &QCheckBox::toggled, status, &QWidget::hide);
    connect(theme, &QComboBox::currentIndexChanged, status, &QWidget::hide);
    connect(language, &QComboBox::currentIndexChanged, status, &QWidget::hide);
    connect(slider, &QSlider::valueChanged, status, &QWidget::hide);
    auto *buttons = makeSaveButtons(dialog, [this, dialog, login, inTray, theme, slider, status, language](bool close) {
        QString error;if(!demo&&!Startup::setAutostart(login->isChecked(),&error)){showError(error);return;}
        const auto nextLanguage = language->currentData().toString();
        const auto currentLanguage = qApp->property("uiLanguage").toString() == "en" ? QString("en") : QString("ru");
        const bool languageChanged = nextLanguage != currentLanguage;
        QSettings preferences;preferences.setValue("startup/startInTray",inTray->isChecked());preferences.setValue("appearance/theme",theme->currentData().toString());preferences.setValue("appearance/transparency",slider->value());
        preferences.setValue("appearance/language", nextLanguage);
        preferences.sync();
        if(preferences.status()!=QSettings::NoError){showError(ui("Не удалось сохранить настройки приложения."));return;}
        darkTheme=theme->currentData().toString()=="dark";transparency=slider->value();applyTheme();
        if (close) {
            if (languageChanged)
                QMessageBox::information(dialog, ui("Язык интерфейса"), ui("Язык изменится при следующем запуске приложения."));
            dialog->accept();
        } else {
            status->setText(languageChanged ? ui("Язык изменится при следующем запуске приложения.") : ui("Настройки применены."));
            status->show();
        }
    });
    root->addWidget(buttons);
    dialog->open();
}

void Window::chooseRoutingInterfaces() {
    const QPointer<QWidget> parent(QApplication::activeModalWidget());
    call("GetRouting", {}, [this, parent](const QVariantList &args) {
        const auto payload = QJsonDocument::fromJson(args.value(0).toString().toUtf8()).object();
        auto *dialog = new QDialog(parent ? parent.data() : this);
        dialog->setAttribute(Qt::WA_DeleteOnClose);
        dialog->setWindowTitle(ui("Интерфейсы в выпадающем меню…"));
        dialog->resize(480, 420);
        auto *layout = new QVBoxLayout(dialog);
        layout->addWidget(label(ui("Отметьте интерфейсы, которые хотите видеть при выборе маршрута. Текущие правила сохраняют свои выходы."), "muted"));
        auto *items = new QListWidget;
        const auto preferences = QSettings().value("routing/interfaceVisibility").toMap();
        for (const auto &value : payload["interfaces"].toArray()) {
            const auto entry = value.toObject();
            const auto name = entry["name"].toString();
            if (!knownInterface(name))
                continue;
            auto *item = new QListWidgetItem(interfaceLabel(entry), items);
            item->setData(Qt::UserRole, name);
            item->setFlags(item->flags() | Qt::ItemIsUserCheckable);
            item->setCheckState(interfaceShown(name, preferences) ? Qt::Checked : Qt::Unchecked);
        }
        layout->addWidget(items, 1);
        layout->addWidget(makeSaveButtons(dialog, [this, dialog, items](bool close) {
            QSettings settings;
            auto choices = settings.value("routing/interfaceVisibility").toMap();
            for (int i = 0; i < items->count(); ++i) {
                const auto *item = items->item(i);
                const auto name = item->data(Qt::UserRole).toString();
                const bool shown = item->checkState() == Qt::Checked;
                if (shown == interfaceShown(name, {}))
                    choices.remove(name);
                else
                    choices[name] = shown;
            }
            settings.setValue("routing/interfaceVisibility", choices);
            settings.sync();
            if (settings.status() != QSettings::NoError)
                showError(ui("Не удалось сохранить настройки приложения."));
            else if (close)
                dialog->accept();
        }));
        dialog->open();
    });
}

void Window::exportRouting() {
    const QPointer<QWidget> parent(QApplication::activeModalWidget());
    call("GetRouting", {}, [this, parent](const QVariantList &args) {
        const auto payload = QJsonDocument::fromJson(args.value(0).toString().toUtf8()).object();
        if (!payload["store"].isObject()) {
            showError(ui("Не удалось прочитать настройки маршрутизации."));
            return;
        }
        auto path = QFileDialog::getSaveFileName(parent ? parent.data() : this, ui("Создать конфиг маршрутизации…"),
            "amneziawg-routing.json", "JSON (*.json)");
        if (path.isEmpty())
            return;
        if (!path.endsWith(".json", Qt::CaseInsensitive))
            path += ".json";
        QJsonObject profiles;
        for (const auto &value : payload["profiles"].toArray()) {
            const auto profile = value.toObject();
            profiles[profile["id"].toString()] = profile["name"];
        }
        const QJsonObject document{{"format", "amneziawg-routing"}, {"version", 1},
            {"store", payload["store"]}, {"profiles", profiles}};
        const auto data = QJsonDocument(document).toJson();
        QSaveFile file(path);
        if (!file.open(QIODevice::WriteOnly) || !file.setPermissions(QFile::ReadOwner | QFile::WriteOwner)
            || file.write(data) != data.size() || !file.commit()) {
            showError(ui("Не удалось сохранить конфиг маршрутизации."));
        }
    });
}

void Window::importRouting() {
    const QPointer<QWidget> parent(QApplication::activeModalWidget());
    const auto path = QFileDialog::getOpenFileName(parent ? parent.data() : this, ui("Загрузить конфиг маршрутизации…"),
        {}, "JSON (*.json)");
    if (path.isEmpty())
        return;
    QFile file(path);
    constexpr int maxFile = 1024 * 1024;
    if (!file.open(QIODevice::ReadOnly) || file.size() > maxFile) {
        showError(ui("Не удалось открыть конфиг маршрутизации или файл больше 1 МиБ."));
        return;
    }
    const auto data = file.read(maxFile + 1);
    const auto document = QJsonDocument::fromJson(data).object();
    const auto store = document["store"].toObject();
    if (data.size() > maxFile || document["format"] != "amneziawg-routing" || document["version"].toInt() != 1
        || !store["global"].isObject() || !store["profiles"].isObject()
        || (store["scope"] != "global" && store["scope"] != "profile")) {
        showError(ui("Неверный формат конфига маршрутизации."));
        return;
    }
    call("GetRouting", {}, [this, parent, store, names = document["profiles"].toObject()](const QVariantList &args) mutable {
        const auto payload = QJsonDocument::fromJson(args.value(0).toString().toUtf8()).object();
        if (!payload["mode_profiles_supported"].toBool()) {
            bool usesModeProfiles = !store["global"].toObject()["mode_profiles"].toObject().isEmpty();
            const auto imported = store["profiles"].toObject();
            for (const auto &policy : imported)
                usesModeProfiles |= !policy.toObject()["mode_profiles"].toObject().isEmpty();
            if (usesModeProfiles) {
                showError(ui("Обновите системный компонент до 0.3.5 для отдельных настроек режимов."));
                return;
            }
        }
        QSet<QString> owned;
        QMultiMap<QString, QString> byName;
        for (const auto &value : payload["profiles"].toArray()) {
            const auto profile = value.toObject();
            const auto id = profile["id"].toString();
            owned.insert(id);
            byName.insert(profile["name"].toString(), id);
        }
        const auto saved = store["profiles"].toObject();
        QJsonObject copies;
        for (auto item = saved.begin(); item != saved.end(); ++item) {
            auto id = item.key();
            if (!owned.contains(id)) {
                const auto matches = byName.values(names[id].toString());
                if (matches.size() != 1) {
                    showError(ui("Не удалось однозначно сопоставить профили VPN из конфига. Сначала импортируйте нужные профили."));
                    return;
                }
                id = matches.first();
            }
            if (copies.contains(id)) {
                showError(ui("Не удалось однозначно сопоставить профили VPN из конфига. Сначала импортируйте нужные профили."));
                return;
            }
            copies[id] = item.value();
        }
        auto next = store;
        next["profiles"] = copies;
        if (QMessageBox::question(parent ? parent.data() : this, ui("Загрузить конфиг маршрутизации…"),
            ui("Заменить текущие правила настройками из файла?"),
            QMessageBox::Yes | QMessageBox::No, QMessageBox::No) != QMessageBox::Yes)
            return;
        call("SaveRouting", {QString::fromUtf8(QJsonDocument(next).toJson(QJsonDocument::Compact))}, [this, parent](const QVariantList &) {
            QMessageBox::information(parent ? parent.data() : this, ui("Маршрутизация"), ui("Правила сохранены."));
        });
    });
}

void Window::deleteRoutingMode() {
    const QPointer<QWidget> parent(QApplication::activeModalWidget());
    call("GetRouting", {}, [this, parent](const QVariantList &args) {
        const auto payload = QJsonDocument::fromJson(args.value(0).toString().toUtf8()).object();
        if (!payload["reset_mode_supported"].toBool()) {
            showError(ui("Обновите системный компонент до 0.3.5, чтобы удалять конфиги режимов."));
            return;
        }
        const auto store = payload["store"].toObject();
        const auto profilesWithRules = store["profiles"].toObject();
        auto *dialog = new QDialog(parent ? parent.data() : this);
        dialog->setAttribute(Qt::WA_DeleteOnClose);
        dialog->setWindowTitle(ui("Удалить конфиг режима…"));
        auto *layout = new QVBoxLayout(dialog);
        auto *form = new QFormLayout;
        layout->addLayout(form);

        auto *scope = new QComboBox;
        scope->addItem(ui("Общие для всего клиента"), "global");
        for (const auto &value : payload["profiles"].toArray()) {
            const auto profile = value.toObject();
            const auto id = profile["id"].toString();
            if (profilesWithRules.contains(id))
                scope->addItem(profile["name"].toString(), id);
        }
        if (store["scope"] == "profile") {
            const int selected = scope->findData(selectedID());
            if (selected >= 0)
                scope->setCurrentIndex(selected);
        }
        form->addRow(ui("Набор правил"), scope);

        auto *mode = new QComboBox;
        mode->addItem(ui("Обычный — маршруты VPN и отдельные исключения"), "exceptions");
        mode->addItem(ui("Белый список — через VPN только выбранное"), "whitelist");
        mode->addItem(ui("Адаптивный — по доступности сервиса"), "adaptive");
        form->addRow(ui("Режим"), mode);
        auto selectCurrentMode = [scope, mode, store, profilesWithRules] {
            const auto id = scope->currentData().toString();
            const auto policy = (id == "global" ? store["global"] : profilesWithRules[id]).toObject();
            mode->setCurrentIndex(qMax(0, mode->findData(policy["mode"].toString())));
        };
        selectCurrentMode();
        connect(scope, &QComboBox::currentIndexChanged, dialog, selectCurrentMode);
        layout->addWidget(label(ui("Выбранный режим вернётся к настройкам по умолчанию. Если он выбран для этого набора, маршрутизация в нём будет выключена.")));
        auto *buttons = new QDialogButtonBox;
        auto *remove = buttons->addButton(ui("Удалить"), QDialogButtonBox::DestructiveRole);
        buttons->addButton(ui("Отмена"), QDialogButtonBox::RejectRole)->setDefault(true);
        layout->addWidget(buttons);
        connect(buttons, &QDialogButtonBox::rejected, dialog, &QDialog::reject);
        connect(this, &Window::systemComponentBusyChanged, remove, &QWidget::setDisabled);
        connect(remove, &QPushButton::clicked, dialog, [this, dialog, scope, mode] {
            if (QMessageBox::question(dialog, dialog->windowTitle(),
                ui("Удалить настройки режима «%1» из набора «%2»?").arg(mode->currentText(), scope->currentText()),
                QMessageBox::Yes | QMessageBox::No, QMessageBox::No) != QMessageBox::Yes)
                return;
            call("ResetRoutingMode", {scope->currentData(), mode->currentData()},
                [guard = QPointer<QDialog>(dialog)](const QVariantList &) {
                    if (guard)
                        guard->accept();
                });
        });
        dialog->open();
    });
}

void Window::resetRouting() {
    const QPointer<QWidget> parent(QApplication::activeModalWidget());
    if (QMessageBox::question(parent ? parent.data() : this, ui("Сбросить настройки маршрутизации…"),
        ui("Удалить все правила, группы и закрепления маршрутизации? Профили VPN сохранятся."),
        QMessageBox::Yes | QMessageBox::No, QMessageBox::No) != QMessageBox::Yes)
        return;
    const QJsonObject policy{{"enabled", false}, {"mode", "exceptions"}, {"direct_interface", "auto"}, {"rules", QJsonArray{}}};
    const QJsonObject clean{{"scope", "global"}, {"global", policy}, {"profiles", QJsonObject{}}};
    call("SaveRouting", {QString::fromUtf8(QJsonDocument(clean).toJson(QJsonDocument::Compact))}, [this, parent](const QVariantList &) {
        QMessageBox::information(parent ? parent.data() : this, ui("Маршрутизация"), ui("Настройки маршрутизации сброшены."));
    });
}
void Window::installSystem() {
        if(demo||busy||installingSystem)return;
        QString appDir=qEnvironmentVariable("APPDIR");if(appDir.isEmpty()){showError(ui("Установите пакет для вашей системы: Arch (.pkg.tar.zst), Debian/Ubuntu (.deb) или Fedora (.rpm).\nСборка из исходников: sudo scripts/install-system.sh"));return;}
        if(!QFileInfo("/usr/bin/pkexec").isExecutable()){
            showError(ui("Для установки требуется pkexec. Установите polkit с pkexec и запустите агент авторизации рабочего стола. Утилиты Amnezia входят в AppImage."));
            return;
        }
        // A root process cannot reliably read a user-mounted FUSE AppImage.
        // Stage the fixed installer payload on the ordinary filesystem first.
        auto payload=std::make_shared<QTemporaryDir>(QDir::tempPath()+"/awgdesktop-install-XXXXXX");
        if(!payload->isValid()){showError(ui("Не удалось подготовить временную папку установщика."));return;}
        const QStringList files={"usr/lib/awgdesktop/awgd","usr/lib/awgdesktop/awg-launch","usr/lib/awgdesktop/amneziawg-go","usr/lib/awgdesktop/awg","usr/lib/systemd/system/awgdesktop.service","usr/lib/modules-load.d/awgdesktop.conf","usr/share/dbus-1/system.d/org.amneziawg.Desktop1.conf","usr/share/dbus-1/system-services/org.amneziawg.Desktop1.service","usr/share/polkit-1/actions/org.amneziawg.desktop.policy","usr/share/awgdesktop/install-system.sh"};
        for(const auto &file:files){QString dest=payload->path()+"/"+file;if(!QDir().mkpath(QFileInfo(dest).absolutePath())||!QFile::copy(appDir+"/"+file,dest)){showError(ui("Не удалось подготовить системный компонент: ")+file);return;}}
        // The helper installs fixed files bundled in this AppImage after polkit
        // authorization. It is never invoked by the privileged network service.
        QProcess *process=new QProcess(this);process->setProgram("/usr/bin/pkexec");process->setArguments({payload->path()+"/usr/share/awgdesktop/install-system.sh","--bundle",payload->path()});
        busy=true;installingSystem=true;updateActions();footer->setText(ui("Устанавливаем системный компонент… Подтвердите системный запрос пароля."));
        auto finish=[this,process,payload](){
            process->deleteLater();
            busy=false;installingSystem=false;
            footer->setText(ui("Проверяем системную службу…"));
            updateActions();refresh();
        };
        connect(process,&QProcess::finished,this,[this,process,finish](int code,QProcess::ExitStatus exitStatus){
            const auto err=QString::fromUtf8(process->readAllStandardError()).trimmed();
            finish();
            if(exitStatus==QProcess::NormalExit && code==0)
                QMessageBox::information(this,ui("Установка"),ui("Системный компонент установлен."));
            else if(exitStatus==QProcess::NormalExit && code==126)
                showError(ui("Установка отменена в окне авторизации."));
            else
                showError(ui("Установка не завершена.\n")+(err.isEmpty()?QString(ui("Проверьте права администратора и агент polkit.")):err));
        });
        connect(process,&QProcess::errorOccurred,this,[this,finish](QProcess::ProcessError error){
            if(error!=QProcess::FailedToStart)return;
            finish();showError(ui("Не удалось запустить pkexec. Проверьте установку polkit."));
        });
        process->start();
}
void Window::closeEvent(QCloseEvent *event) {
    if(QSystemTrayIcon::isSystemTrayAvailable()&&tray->isVisible()){hide();event->ignore();}else{qApp->setQuitOnLastWindowClosed(true);QMainWindow::closeEvent(event);}
}
