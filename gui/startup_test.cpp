// SPDX-License-Identifier: MIT
#include "startup.h"
#include "window.h"
#include "traymenu.h"
#include <QtTest>
#include <QCheckBox>
#include <QDialog>
#include <QDialogButtonBox>
#include <QFile>
#include <QMenu>
#include <QPushButton>
#include <QSettings>
#include <QTemporaryDir>
#include <QAbstractButton>
#include <QComboBox>
#include <QSlider>
#include <QDBusConnectionInterface>
#include <QDBusMessage>
#include <QDBusPendingCall>
#include <QDBusInterface>
#include <QCursor>
#include <QScopeGuard>

class StartupTest : public QObject {
    Q_OBJECT
    QTemporaryDir directory;
private slots:
    void initTestCase() {
        QVERIFY(directory.isValid());
        qputenv("XDG_CONFIG_HOME",directory.path().toUtf8());
        qputenv("XDG_DATA_HOME",directory.path().toUtf8());
        QCoreApplication::setOrganizationName("AWG Startup Test");
        QCoreApplication::setApplicationName("AWG Startup Test");
        QSettings::setDefaultFormat(QSettings::IniFormat);
        QSettings::setPath(QSettings::IniFormat,QSettings::UserScope,directory.path());
    }
    void init() {
        QFile::remove(Startup::autostartPath());
        QSettings().clear();
        qunsetenv("APPIMAGE");
    }
    void loginEntryUsesDurableAppImage() {
        const auto image=directory.path()+"/VPN with spaces 100%.AppImage";
        QFile executable(image);QVERIFY(executable.open(QIODevice::WriteOnly));executable.close();
        QVERIFY(executable.setPermissions(QFile::ReadOwner|QFile::WriteOwner|QFile::ExeOwner));
        qputenv("APPIMAGE",image.toUtf8());
        QString error;QVERIFY2(Startup::setAutostart(true,&error),qPrintable(error));
        QVERIFY(Startup::autostartEnabled());
        QFile entry(Startup::autostartPath());QVERIFY(entry.open(QIODevice::ReadOnly));
        auto content=entry.readAll();
        QVERIFY(content.contains("VPN with spaces 100%%.AppImage\" --autostart"));
        QVERIFY(!content.contains("/tmp/.mount_"));
        QVERIFY(QFile::exists(directory.path()+"/awgdesktop/icon.png"));
        QVERIFY(Startup::setAutostart(false,&error));QVERIFY(!Startup::autostartEnabled());
        QVERIFY(Startup::setAutostart(false,&error));
    }
    void invalidPathDoesNotReplaceExistingEntry() {
        QString error;QVERIFY(Startup::setAutostart(true,&error));
        QFile old(Startup::autostartPath());QVERIFY(old.open(QIODevice::ReadOnly));auto before=old.readAll();old.close();
        qputenv("APPIMAGE","/nonexistent/app.AppImage");
        QVERIFY(!Startup::setAutostart(true,&error));QVERIFY(!error.isEmpty());
        QVERIFY(old.open(QIODevice::ReadOnly));QCOMPARE(old.readAll(),before);
        QVERIFY(Startup::desktopEntry("relative.AppImage").isEmpty());
        QVERIFY(Startup::desktopEntry("/tmp/a\nb.AppImage").isEmpty());
        QVERIFY(Startup::desktopEntry("/tmp/a=b.AppImage").isEmpty());
        const auto escaped=Startup::desktopEntry("/tmp/a\\b\"$`%.AppImage");
        QVERIFY(escaped.contains("a\\\\\\\\b\\\\\"\\\\$\\\\`%%.AppImage"));
    }
    void settingsSaveAndCancel() {
        Window window(true);window.show();
        auto *button=window.findChild<QAbstractButton*>("applicationSettings");QVERIFY(button);
        button->click();auto *dialog=window.findChild<QDialog*>();QVERIFY(dialog);
        auto *inTray=dialog->findChild<QCheckBox*>("startInTray");QVERIFY(inTray);QVERIFY(!inTray->isChecked());
        auto *component=dialog->findChild<QPushButton*>("settingsSystemComponent");QVERIFY(component);QVERIFY(component->isVisible());QVERIFY(!component->isEnabled());
        inTray->setChecked(true);
        dialog->findChild<QComboBox*>("settingsTheme")->setCurrentIndex(1);
        dialog->findChild<QSlider*>("settingsTransparency")->setValue(35);
        dialog->findChild<QDialogButtonBox*>()->button(QDialogButtonBox::Cancel)->click();
        QCoreApplication::sendPostedEvents(nullptr,QEvent::DeferredDelete);
        QVERIFY(!QSettings().value("startup/startInTray",false).toBool());
        QVERIFY(!QSettings().contains("appearance/theme"));
        button->click();dialog=window.findChild<QDialog*>();QVERIFY(dialog);
        dialog->findChild<QCheckBox*>("startInTray")->setChecked(true);
        dialog->findChild<QComboBox*>("settingsTheme")->setCurrentIndex(1);
        dialog->findChild<QSlider*>("settingsTransparency")->setValue(35);
        dialog->findChild<QDialogButtonBox*>()->button(QDialogButtonBox::Apply)->click();
        QCoreApplication::sendPostedEvents(nullptr,QEvent::DeferredDelete);
        QVERIFY(dialog->isVisible());
        QVERIFY(QSettings().value("startup/startInTray").toBool());
        QCOMPARE(QSettings().value("appearance/theme").toString(),QString("light"));
        QCOMPARE(QSettings().value("appearance/transparency").toInt(),35);
        QCOMPARE(window.property("appearanceTheme").toString(),QString("light"));
        QVERIFY(!Startup::autostartEnabled()); // Demo cannot alter login startup.
        dialog->findChild<QSlider*>("settingsTransparency")->setValue(12);
        dialog->findChild<QDialogButtonBox*>()->button(QDialogButtonBox::Cancel)->click();
        QCoreApplication::sendPostedEvents(nullptr,QEvent::DeferredDelete);
        QCOMPARE(QSettings().value("appearance/transparency").toInt(),35);
        button->click();dialog=window.findChild<QDialog*>();QVERIFY(dialog);
        QVERIFY(dialog->findChild<QCheckBox*>("startInTray")->isChecked());
        dialog->reject();
    }
    void trayStartupCanAlwaysReopen() {
        Window window(true);
        const bool available=QSystemTrayIcon::isSystemTrayAvailable();
        qInfo()<<"System tray available:"<<available;
        window.showOnStartup(true);
        QCOMPARE(window.isVisible(),!available);
        window.OpenWindow();QVERIFY(window.isVisible());
        if(available){
            window.close();QVERIFY(!window.isVisible());
            auto *tray=window.findChild<QSystemTrayIcon*>();QVERIFY(tray);
            tray->activated(QSystemTrayIcon::Trigger);
            auto *menu=window.findChild<TrayMenu*>();QVERIFY(menu);QVERIFY(menu->isVisible());
            for(auto *button:menu->findChildren<QPushButton*>("trayCommand"))if(button->property("command")=="open")button->click();
            QVERIFY(window.isVisible());
        }
        Window regular(true);regular.showOnStartup(false);QVERIFY(regular.isVisible());
    }
    void englishInterfaceUsesSavedPreference() {
        Window russian(true);
        russian.show();
        russian.findChild<QAbstractButton *>("applicationSettings")->click();
        auto *settings = russian.findChild<QDialog *>();
        QVERIFY(settings);
        auto *language = settings->findChild<QComboBox *>("settingsLanguage");
        QVERIFY(language);
        language->setCurrentIndex(language->findData("en"));
        settings->findChild<QDialogButtonBox *>()->button(QDialogButtonBox::Apply)->click();
        QCOMPARE(QSettings().value("appearance/language").toString(), QString("en"));
        settings->reject();

        const auto previous = qApp->property("uiLanguage");
        const auto restore = qScopeGuard([&]() { qApp->setProperty("uiLanguage", previous); });
        qApp->setProperty("uiLanguage", QSettings().value("appearance/language"));
        Window english(true);
        english.show();
        QCOMPARE(english.findChild<QPushButton *>("routingButton")->text(), QString("Routing"));
        english.findChild<QAbstractButton *>("applicationSettings")->click();
        settings = english.findChild<QDialog *>();
        QCOMPARE(settings->windowTitle(), QString("Application settings"));
        QCOMPARE(settings->findChild<QDialogButtonBox *>()->button(QDialogButtonBox::Save)->text(), QString("Save"));
        settings->reject();
    }
    void nativeTrayRequestsOpenCustomMenu() {
        if(!QSystemTrayIcon::isSystemTrayAvailable())QSKIP("No system tray on this platform");
        auto bus=QDBusConnection::sessionBus();
        QDBusInterface watcher("org.kde.StatusNotifierWatcher","/StatusNotifierWatcher","org.kde.StatusNotifierWatcher",bus);
        const auto before=watcher.property("RegisteredStatusNotifierItems").toStringList();
        Window window(true);window.showOnStartup(true);QString item;
        auto locate=[&](){for(const auto &name:watcher.property("RegisteredStatusNotifierItems").toStringList())if(!before.contains(name))item=name;return !item.isEmpty();};
        QTRY_VERIFY(locate());
        auto *menu=window.findChild<TrayMenu*>();QVERIFY(menu);
        const int slash=item.indexOf('/');QVERIFY(slash>0);
        for(const auto &method:QStringList{"Activate","ContextMenu"}){
            auto message=QDBusMessage::createMethodCall(item.left(slash),item.mid(slash),"org.kde.StatusNotifierItem",method);message.setArguments({QCursor::pos().x(),QCursor::pos().y()});
            auto pending=bus.asyncCall(message);QTRY_VERIFY(pending.isFinished());QVERIFY2(!pending.isError(),qPrintable(pending.error().message()));
            if(method=="ContextMenu")window.findChild<QSystemTrayIcon*>()->contextMenu()->actions().first()->trigger();
            QTRY_VERIFY(menu->isVisible());menu->hide();
        }
    }
    void trayAnchorSurvivesMainWindowCycles(){
        const auto restoreCursor=qScopeGuard([cursor=QCursor::pos()](){QCursor::setPos(cursor);});
        Window window(true);auto *tray=window.findChild<QSystemTrayIcon*>();auto *menu=window.findChild<TrayMenu*>();QVERIFY(tray&&menu);
        window.show();tray->activated(QSystemTrayIcon::Trigger);QTRY_VERIFY(menu->isVisible());QTest::qWait(30);const QRect initial=menu->geometry();
        for(int i=0;i<4;++i){window.OpenWindow();QVERIFY(!menu->isVisible());window.move(50+i*25,60+i*20);window.close();QCursor::setPos(window.geometry().center());tray->activated(QSystemTrayIcon::Trigger);QTRY_VERIFY(menu->isVisible());QTest::qWait(10);QCOMPARE(menu->geometry(),initial);}
        window.OpenWindow();QVERIFY(!menu->isVisible());
    }
    void settingsScreenshot(){
        const auto path=qEnvironmentVariable("AWG_SETTINGS_SCREENSHOT");if(path.isEmpty())return;
        Window window(true,false,qEnvironmentVariable("AWG_SETTINGS_THEME","dark"));window.show();window.findChild<QAbstractButton*>("applicationSettings")->click();auto *dialog=window.findChild<QDialog*>();QVERIFY(dialog);QTest::qWait(50);QVERIFY(dialog->grab().save(path));dialog->reject();
    }
    void routingButtonIsInConnectionCard() {
        Window window(true);window.show();auto *button=window.findChild<QPushButton*>("routingButton");QVERIFY(button);QVERIFY(button->isVisible());QCOMPARE(button->parentWidget()->objectName(),QString("card"));QVERIFY(button->mapTo(&window,QPoint()).x()>window.width()/2);button->click();auto *dialog=window.findChild<QDialog*>("routingDialog");QVERIFY(dialog);QVERIFY(dialog->findChild<QComboBox*>("routingScope"));dialog->reject();
    }
};

QTEST_MAIN(StartupTest)
#include "startup_test.moc"
