// SPDX-License-Identifier: MIT
#include "language.h"
#include "window.h"
#include "startup.h"
#include <QApplication>
#include <QCommandLineParser>
#include <QTimer>
#include <QPixmap>
#include <QIcon>
#include <QJsonArray>
#include <QSettings>
#include <QPushButton>
#include <QLabel>
#include <QDBusConnectionInterface>
#include <QDBusReply>
#include <QDBusMessage>
#include <cstdio>

int main(int argc,char **argv) {
    Startup::configurePlatform();
    QApplication app(argc,argv);
    app.setApplicationName("AmneziaWG Desktop");app.setApplicationVersion(AWGDESKTOP_VERSION);app.setOrganizationName("AWG Desktop");
    app.setProperty("uiLanguage", QSettings().value("appearance/language", "ru").toString());
    app.setWindowIcon(QIcon(":/assets/awgdesktop.png"));
    QCommandLineParser parser;parser.setApplicationDescription(ui("Linux-клиент AmneziaWG"));parser.addHelpOption();parser.addVersionOption();
    parser.addOption({"demo",ui("Показать демонстрацию без изменения сети")});
    parser.addOption({"theme",ui("Тема интерфейса: dark или light"),"theme"});
    parser.addOption({"write-icon",ui("Сохранить PNG-иконку для упаковки"),"path"});
    parser.addOption({"session-bus",ui("Использовать тестовую сессионную шину D-Bus")});
    parser.addOption({"smoke-test",ui("Проверить создание интерфейса и завершиться")});
    parser.addOption({"start-in-tray",ui("Запустить в трее, если он доступен")});
    parser.addOption({"show-window",ui("Открыть окно независимо от настройки запуска")});
    parser.addOption({"autostart",ui("Запуск при входе в систему")});
    parser.addOption({"screenshot",ui("Сохранить изображение окна (только --demo)"),"path"});parser.process(app);
    if(parser.isSet("write-icon"))return QIcon(":/assets/awgdesktop.png").pixmap(256,256).save(parser.value("write-icon"))?0:1;
    if(parser.isSet("screenshot")&&!parser.isSet("demo")){std::fprintf(stderr,"--screenshot requires --demo\n");return 2;}
    if(parser.isSet("theme")&&parser.value("theme")!="dark"&&parser.value("theme")!="light"){std::fprintf(stderr,"--theme must be dark or light\n");return 2;}
    // A second launch opens the existing window instead of creating another
    // hidden GUI. Demo/test processes do not claim the real session's name.
    auto session=QDBusConnection::sessionBus();
    const QString guiService="org.amneziawg.Desktop.GUI",guiPath="/org/amneziawg/Desktop/GUI";
    bool unique=false;
    if(!parser.isSet("demo")&&!parser.isSet("session-bus")&&!parser.isSet("smoke-test")&&session.isConnected()){
        auto registered=session.interface()->registerService(guiService);
        if(registered.isValid()&&registered.value()==QDBusConnectionInterface::ServiceNotRegistered){
            if(!parser.isSet("autostart")||parser.isSet("show-window")){
                auto message=QDBusMessage::createMethodCall(guiService,guiPath,guiService,"OpenWindow");
                auto reply=session.call(message,QDBus::Block,3000);
                if(reply.type()==QDBusMessage::ErrorMessage){std::fprintf(stderr,qPrintable(ui("Не удалось открыть уже запущенное окно: %s\n")),qPrintable(reply.errorMessage()));return 1;}
            }
            return 0;
        }
        unique=registered.isValid()&&registered.value()==QDBusConnectionInterface::ServiceRegistered;
    }
    Window window(parser.isSet("demo"),parser.isSet("session-bus"),parser.value("theme"));
    if(unique)session.registerObject(guiPath,&window,QDBusConnection::ExportScriptableSlots);
    const bool startInTray=(parser.isSet("start-in-tray")||QSettings().value("startup/startInTray",false).toBool())&&!parser.isSet("show-window")&&!parser.isSet("demo");
    window.showOnStartup(startInTray);
    if(parser.isSet("screenshot"))QTimer::singleShot(500,&app,[&](){bool ok=window.grab().save(parser.value("screenshot"));app.exit(ok?0:1);});
    if(parser.isSet("smoke-test")){
        auto *check=new QTimer(&app);
        QObject::connect(check,&QTimer::timeout,&app,[&](){
            if(parser.isSet("theme")&&window.property("appearanceTheme").toString()!=parser.value("theme"))return;
            if(parser.isSet("demo")){
                if(window.state()["profiles"].toArray().size()==2)app.exit(0);
                return;
            }
            auto *install=window.findChild<QPushButton*>("firstRunInstall");
            auto *banner=window.findChild<QLabel*>("banner");
            const bool setup=install && install->isVisible() && install->isEnabled() && banner && banner->text().contains("AppImage");
            if(setup || (!parser.isSet("session-bus") && window.state()["profiles"].isArray()))app.exit(0);
        });
        check->start(100);
        QTimer::singleShot(5000,&app,[&](){app.exit(1);});
    }
    return app.exec();
}
