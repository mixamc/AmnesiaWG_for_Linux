// SPDX-License-Identifier: MIT
#include "traymenu.h"
#include "window.h"
#include <QtTest>
#include <QDBusContext>
#include <QDBusConnection>
#include <QJsonArray>
#include <QJsonDocument>
#include <QLabel>
#include <QPushButton>
#include <QScrollArea>
#include <QScrollBar>
#include <QTemporaryDir>
#include <QMessageBox>
#include <QTimer>
#include <QScopeGuard>
#include <QScreen>
#include <QCursor>
#include <QAbstractButton>
#include <QDialog>
#include <QDialogButtonBox>
#include <QLineEdit>
#include <QComboBox>
#include <QSystemTrayIcon>

static QJsonObject sample(int count=3) {
    QJsonArray profiles;
    const QStringList names={"Нидерланды — основной","Рабочий профиль","Резервный сервер"};
    for(int i=0;i<count;++i)profiles.append(QJsonObject{{"id",QString::number(i)},{"name",i<names.size()?names[i]:"Профиль "+QString::number(i+1)}});
    return {{"profiles",profiles},{"active_id",count?"0":""},{"active_name",names[0]},{"status","connected"},{"peers",QJsonArray{QJsonObject{{"rx",287300000},{"tx",52800000}}}}};
}
static QPushButton *profileButton(TrayMenu *menu,const QString &name,const QString &id) {
    for(auto *button:menu->findChildren<QPushButton*>(name))if(button->property("profileID").toString()==id)return button;
    return nullptr;
}

class FakeService : public QObject,protected QDBusContext {
    Q_OBJECT
    Q_CLASSINFO("D-Bus Interface","org.amneziawg.Desktop1")
public:
    QJsonObject state=sample();QStringList events;bool failDisconnect=false;
    QStringList savedProfileIDs;
public slots:
    Q_SCRIPTABLE QString GetState(){return QString::fromUtf8(QJsonDocument(state).toJson(QJsonDocument::Compact));}
    Q_SCRIPTABLE QString GetRouting(){events<<"GetRouting";return "{}";}
    Q_SCRIPTABLE void Disconnect(){events<<"Disconnect";if(failDisconnect){sendErrorReply("org.amneziawg.Desktop1.Error","test disconnect failed");return;}state["active_id"]="";}
    Q_SCRIPTABLE void Connect(const QString &id){events<<"Connect:"+id;state["active_id"]=id;}
    Q_SCRIPTABLE QString GenerateKey() { return "{}"; }
    Q_SCRIPTABLE QString SaveProfile(const QString &id, const QString &, const QString &) {
        savedProfileIDs.append(id);
        return "1234567890abcdef1234567890abcdef";
    }
};

class TrayTest : public QObject {
    Q_OBJECT
    QTemporaryDir preferences;
private slots:
    void initTestCase(){
        QVERIFY(preferences.isValid());qputenv("XDG_CONFIG_HOME",preferences.path().toUtf8());
        QCoreApplication::setOrganizationName("AWG Tray Test");QCoreApplication::setApplicationName("AWG Tray Test");
    }
    void controlsAndTraffic(){
        TrayMenu menu;menu.setState(sample(),true,false);menu.popupAt({10,10});QCoreApplication::processEvents();
        auto *stop=profileButton(&menu,"trayStop","0");auto *restart=profileButton(&menu,"trayRestart","0");auto *start=profileButton(&menu,"trayStart","1");
        QVERIFY(stop&&restart&&start);QVERIFY(stop->isVisible());QVERIFY(restart->isVisible());QVERIFY(start->isVisible());
        QVERIFY(!profileButton(&menu,"trayStart","0")->isVisible());QVERIFY(!profileButton(&menu,"trayStop","1")->isVisible());
        bool traffic=false;for(auto *label:menu.findChildren<QLabel*>("trayProfileDetail"))if(label->text().contains("МиБ"))traffic=true;QVERIFY(traffic);
        QSignalSpy stopped(&menu,&TrayMenu::stopRequested),restarted(&menu,&TrayMenu::restartRequested),started(&menu,&TrayMenu::startRequested);
        stop->click();restart->click();start->click();QCOMPARE(stopped.takeFirst()[0].toString(),QString("0"));QCOMPARE(restarted.takeFirst()[0].toString(),QString("0"));QCOMPARE(started.takeFirst()[0].toString(),QString("1"));
        menu.setState(sample(),true,true);QVERIFY(!start->isEnabled());QVERIFY(!stop->isEnabled());
        menu.setState(sample(),false,false);QVERIFY(!start->isEnabled());
        auto other=sample();other["busy_other"]=true;menu.setState(other,true,false);QVERIFY(!start->isEnabled());
    }
    void fixedHeightAndScrollSurviveRefresh(){
        TrayMenu menu;menu.setState(sample(),true,false);menu.popupAt({10,10});QCoreApplication::processEvents();const int height=menu.height();
        auto many=sample(40);menu.setState(many,true,false);QCoreApplication::processEvents();QCOMPARE(menu.height(),height);
        auto *scroll=menu.findChild<QScrollArea*>("trayProfileList");QVERIFY(scroll);QTRY_VERIFY(scroll->verticalScrollBar()->maximum()>0);
        scroll->verticalScrollBar()->setValue(220);auto *button=profileButton(&menu,"trayStart","1");
        menu.setState(many,true,false);QCoreApplication::processEvents();QCOMPARE(scroll->verticalScrollBar()->value(),220);QCOMPARE(profileButton(&menu,"trayStart","1"),button);
        menu.setState(sample(0),true,false);QCoreApplication::processEvents();QCOMPARE(menu.height(),height);QVERIFY(menu.findChild<QLabel*>("trayEmpty")->isVisible());
    }
    void namesResizeAndRemainPlainText(){
        TrayMenu menu;auto state=sample(1);menu.setState(state,true,false);menu.popupAt({10,10});QCoreApplication::processEvents();const int width=menu.width();
        auto profiles=state["profiles"].toArray();auto profile=profiles[0].toObject();profile["name"]="Очень длинное название конфигурации для проверки адаптивной ширины";profiles[0]=profile;state["profiles"]=profiles;menu.setState(state,true,false);QCoreApplication::processEvents();QVERIFY(menu.width()>width);
        profile["name"]="<b>"+QString(76,QChar('W'));profiles[0]=profile;state["profiles"]=profiles;menu.setState(state,true,false);QCoreApplication::processEvents();
        auto *name=menu.findChild<QLabel*>("trayProfileName");QVERIFY(name);QCOMPARE(name->textFormat(),Qt::PlainText);QCOMPARE(name->toolTip(),profile["name"].toString());QVERIFY(menu.width()<1100);
        QTest::keyClick(&menu,Qt::Key_Escape);QVERIFY(!menu.isVisible());
    }
    void panelAnchorsSupportAllEdgesAndNegativeCoordinates(){
        const QRect screen(0,0,1920,1080);const QSize size(630,440);
        QCOMPARE(TrayMenu::anchoredPosition(screen,QRect(0,32,1920,1048),{},size),QPoint(1284,38));
        QCOMPARE(TrayMenu::anchoredPosition(screen,QRect(0,0,1920,1048),{},size),QPoint(1284,602));
        QCOMPARE(TrayMenu::anchoredPosition(screen,QRect(40,0,1880,1080),{},size),QPoint(46,6));
        QCOMPARE(TrayMenu::anchoredPosition(screen,QRect(0,0,1880,1080),{},size),QPoint(1244,6));
        QCOMPARE(TrayMenu::anchoredPosition(screen,QRect(0,32,1920,1048),QRect(1600,2,24,24),size),QPoint(994,38));
        const QRect secondary(-1920,0,1920,1080),available(-1920,32,1920,1048);
        const auto position=TrayMenu::anchoredPosition(secondary,available,{},size);QCOMPARE(position,QPoint(-636,38));QVERIFY(available.contains(QRect(position,size)));
    }
    void anchoredMenuSurvivesRefreshResizeAndReopen(){
        const auto restoreCursor=qScopeGuard([cursor=QCursor::pos()](){QCursor::setPos(cursor);});
        TrayMenu menu;menu.setState(sample(),true,false);menu.popupForTray();QTest::qWait(10);const QRect initial=menu.geometry();
        for(int i=0;i<4;++i){menu.setState(sample(),true,false);QCoreApplication::processEvents();QCOMPARE(menu.geometry(),initial);menu.hide();QCursor::setPos(QGuiApplication::primaryScreen()->availableGeometry().center());menu.popupForTray();QCoreApplication::processEvents();QCOMPARE(menu.geometry(),initial);}
        auto state=sample();auto profiles=state["profiles"].toArray();auto profile=profiles[0].toObject();profile["name"]=QString(80,'W');profiles[0]=profile;state["profiles"]=profiles;menu.setState(state,true,false);QCoreApplication::processEvents();
        QCOMPARE(menu.geometry().right(),initial.right());QCOMPARE(menu.geometry().top(),initial.top());
        menu.setState(sample(),true,false);QCoreApplication::processEvents();QCOMPARE(menu.geometry(),initial);
    }
    void firstLaunchAndServiceRecovery(){
        if(!qEnvironmentVariableIsSet("AWGDESKTOP_TRAY_TEST_DBUS"))QSKIP("Requires isolated session bus");
        auto bus=QDBusConnection::sessionBus();
        const auto old=qgetenv("APPDIR");
        const auto restore=qScopeGuard([&](){if(old.isNull())qunsetenv("APPDIR");else qputenv("APPDIR",old);});
        qputenv("APPDIR",preferences.path().toUtf8());
        Window window(false,true);window.showOnStartup(false);
        auto *install=window.findChild<QPushButton*>("firstRunInstall");
        auto *routing=window.findChild<QPushButton*>("routingButton");
        QVERIFY(install&&routing);QVERIFY(!routing->isEnabled());
        QTRY_VERIFY(install->isVisible());QVERIFY(install->isEnabled());
        QVERIFY(window.findChild<QLabel*>("banner")->text().contains("AppImage"));
        window.findChild<QAbstractButton*>("applicationSettings")->click();
        auto *version=window.findChild<QLabel*>("systemComponentVersion");
        QVERIFY(version);QCOMPARE(version->text(),QString("Служба недоступна"));
        FakeService fake;fake.state=sample(0);fake.state["version"]="0.3.0";
        QVERIFY(bus.registerService("org.amneziawg.Desktop1"));
        QVERIFY(bus.registerObject("/org/amneziawg/Desktop1",&fake,QDBusConnection::ExportScriptableSlots));
        QTRY_VERIFY(!install->isVisible());QVERIFY(routing->isEnabled());
        QCOMPARE(version->text(),QString("Версия службы: 0.3.0"));
        bus.unregisterObject("/org/amneziawg/Desktop1");bus.unregisterService("org.amneziawg.Desktop1");
        QTRY_VERIFY(install->isVisible());QVERIFY(!routing->isEnabled());
        QCOMPARE(version->text(),QString("Служба недоступна"));
    }
    void settingsOfferComponentUpdateWithInstalledService(){
        if(!qEnvironmentVariableIsSet("AWGDESKTOP_TRAY_TEST_DBUS"))QSKIP("Requires isolated session bus");
        auto bus=QDBusConnection::sessionBus();FakeService fake;fake.state["version"]="0.2.1";
        QVERIFY(bus.registerService("org.amneziawg.Desktop1"));QVERIFY(bus.registerObject("/org/amneziawg/Desktop1",&fake,QDBusConnection::ExportScriptableSlots));
        {Window window(false,true);window.show();QTRY_COMPARE(window.state()["version"].toString(),QString("0.2.1"));window.findChild<QAbstractButton*>("applicationSettings")->click();auto *button=window.findChild<QPushButton*>("settingsSystemComponent");QVERIFY(button);QVERIFY(button->isVisible());QVERIFY(button->isEnabled());QVERIFY(button->text().contains("обновить"));QCOMPARE(window.findChild<QLabel*>("systemComponentVersion")->text(),QString("Версия службы: 0.2.1"));window.findChild<QDialog*>()->reject();}
        bus.unregisterObject("/org/amneziawg/Desktop1");bus.unregisterService("org.amneziawg.Desktop1");
    }
    void routingSettingsOpenFromBothTrayMenus() {
        if (!qEnvironmentVariableIsSet("AWGDESKTOP_TRAY_TEST_DBUS"))
            QSKIP("Requires isolated session bus");
        auto bus = QDBusConnection::sessionBus();
        FakeService fake;
        fake.state["routing_available"] = true;
        const QString service = "org.amneziawg.Desktop1";
        const QString path = "/org/amneziawg/Desktop1";
        QVERIFY(bus.registerService(service));
        const auto unregister = qScopeGuard([&]() { bus.unregisterObject(path); bus.unregisterService(service); });
        QVERIFY(bus.registerObject(path, &fake, QDBusConnection::ExportScriptableSlots));
        Window window(false, true);
        auto *popup = window.findChild<TrayMenu *>();
        QPushButton *routing = nullptr;
        for (auto *button : popup->findChildren<QPushButton *>("trayCommand")) {
            if (button->property("command") == "routing")
                routing = button;
        }
        QVERIFY(routing);
        QTRY_VERIFY(routing->isEnabled());
        routing->click();
        QTRY_VERIFY(window.findChild<QComboBox *>("routingMode"));
        QCOMPARE(fake.events, QStringList{"GetRouting"});
        QVERIFY(window.isVisible());
        qobject_cast<QDialog *>(window.findChild<QComboBox *>("routingMode")->window())->reject();
        QTRY_VERIFY(!window.findChild<QComboBox *>("routingMode"));
        window.hide();
        QAction *nativeRouting = nullptr;
        for (auto *action : window.findChild<QSystemTrayIcon *>()->contextMenu()->actions()) {
            if (action->text() == "Настройки маршрутизации")
                nativeRouting = action;
        }
        QVERIFY(nativeRouting && nativeRouting->isEnabled());
        nativeRouting->trigger();
        QTRY_VERIFY(window.findChild<QComboBox *>("routingMode"));
        QCOMPARE(fake.events, (QStringList{"GetRouting", "GetRouting"}));
    }
    void applyNewProfileKeepsItsID() {
        if (!qEnvironmentVariableIsSet("AWGDESKTOP_TRAY_TEST_DBUS"))
            QSKIP("Requires isolated session bus");
        auto bus = QDBusConnection::sessionBus();
        FakeService fake;
        const QString service = "org.amneziawg.Desktop1";
        const QString path = "/org/amneziawg/Desktop1";
        QVERIFY(bus.registerService(service));
        const auto unregister = qScopeGuard([&]() { bus.unregisterObject(path); bus.unregisterService(service); });
        QVERIFY(bus.registerObject(path, &fake, QDBusConnection::ExportScriptableSlots));
        Window window(false, true);
        window.show();
        QPushButton *create = nullptr;
        for (auto *button : window.findChildren<QPushButton *>()) {
            if (button->text() == "Создать профиль")
                create = button;
        }
        QVERIFY(create);
        QTRY_VERIFY(create->isEnabled());
        create->click();
        QTRY_VERIFY(window.findChild<QDialogButtonBox *>());
        auto *buttons = window.findChild<QDialogButtonBox *>();
        auto *dialog = qobject_cast<QDialog *>(buttons->window());
        QVERIFY(dialog);
        buttons->button(QDialogButtonBox::Apply)->click();
        QTRY_COMPARE(dialog->windowTitle(), QString("Редактирование профиля"));
        QVERIFY(dialog->isVisible());
        dialog->findChild<QLineEdit *>()->setText("Изменённый профиль");
        buttons->button(QDialogButtonBox::Save)->click();
        QTRY_COMPARE(fake.savedProfileIDs, (QStringList{QString{}, "1234567890abcdef1234567890abcdef"}));
        QTRY_VERIFY(!window.findChild<QDialogButtonBox *>());
    }
    void restartAndSwitchUseExistingServiceMethods(){
        if(!qEnvironmentVariableIsSet("AWGDESKTOP_TRAY_TEST_DBUS"))QSKIP("Run on the isolated D-Bus session provided by CTest");
        auto bus=QDBusConnection::sessionBus();FakeService fake;
        QVERIFY(bus.registerService("org.amneziawg.Desktop1"));QVERIFY(bus.registerObject("/org/amneziawg/Desktop1",&fake,QDBusConnection::ExportScriptableSlots));
        {
            Window window(false,true);QTRY_COMPARE(window.state()["active_id"].toString(),QString("0"));auto *menu=window.findChild<TrayMenu*>();QVERIFY(menu);
            profileButton(menu,"trayRestart","0")->click();QTRY_COMPARE(fake.events.size(),2);QCOMPARE(fake.events,QStringList({"Disconnect","Connect:0"}));
            QTRY_VERIFY(profileButton(menu,"trayStart","1")->isEnabled());fake.events.clear();
            profileButton(menu,"trayStart","1")->click();QTRY_COMPARE(fake.events.size(),2);QCOMPARE(fake.events,QStringList({"Disconnect","Connect:1"}));
            QTRY_COMPARE(window.state()["active_id"].toString(),QString("1"));
            QTRY_VERIFY(profileButton(menu,"trayStop","1")->isEnabled());fake.events.clear();
            profileButton(menu,"trayStop","1")->click();QTRY_COMPARE(fake.events,QStringList({"Disconnect"}));
            QTRY_VERIFY(window.state()["active_id"].toString().isEmpty());
            QTRY_VERIFY(profileButton(menu,"trayStart","2")->isEnabled());fake.events.clear();
            profileButton(menu,"trayStart","2")->click();QTRY_COMPARE(fake.events,QStringList({"Connect:2"}));
            QTRY_COMPARE(window.state()["active_id"].toString(),QString("2"));QTRY_VERIFY(profileButton(menu,"trayRestart","2")->isEnabled());
            fake.events.clear();fake.failDisconnect=true;
            QTimer dismiss;connect(&dismiss,&QTimer::timeout,[](){for(auto *widget:QApplication::topLevelWidgets())if(auto *box=qobject_cast<QMessageBox*>(widget))box->accept();});dismiss.start(10);
            profileButton(menu,"trayRestart","2")->click();QTRY_COMPARE(fake.events,QStringList({"Disconnect"}));QTRY_VERIFY(profileButton(menu,"trayRestart","2")->isEnabled());QCOMPARE(fake.state["active_id"].toString(),QString("2"));dismiss.stop();
        }
        bus.unregisterObject("/org/amneziawg/Desktop1");bus.unregisterService("org.amneziawg.Desktop1");
    }
    void screenshots(){
        const auto directory=qEnvironmentVariable("AWG_TRAY_SCREENSHOT_DIR");if(directory.isEmpty())return;
        QVERIFY(QDir().mkpath(directory));TrayMenu menu;menu.setState(sample(9),true,false);
        for(const auto &theme:QStringList{"dark","light"}){menu.setAppearance(theme=="dark",8);menu.popupAt({10,10});QTest::qWait(50);QVERIFY(menu.grab().save(directory+"/tray-"+theme+".png"));menu.hide();}
    }
};
QTEST_MAIN(TrayTest)
#include "tray_test.moc"
