#pragma once
#include <QMainWindow>
#include <QJsonObject>
#include <QDBusConnection>
#include <QSystemTrayIcon>
#include <functional>
#include <memory>
#include "archive.h"

class QLabel;class QListWidget;class QPushButton;class QCheckBox;class QPlainTextEdit;class QTableWidget;class QTimer;class TrayMenu;class QAction;
class Window : public QMainWindow {
    Q_OBJECT
    Q_CLASSINFO("D-Bus Interface","org.amneziawg.Desktop.GUI")
public:
    explicit Window(bool demo=false,bool sessionBus=false,const QString &themeOverride={});
    QJsonObject state() const {return current;}
    void showOnStartup(bool startInTray);
signals:
    void systemComponentBusyChanged(bool busy);
public slots:
    Q_SCRIPTABLE void OpenWindow();
protected:
    void closeEvent(QCloseEvent *event) override;
    void showEvent(QShowEvent *event) override;
private:
    QDBusConnection bus;
    bool demo=false,busy=false,polling=false,serviceOK=false,installingSystem=false;
    QJsonObject current;
    QListWidget *profiles;
    QLabel *headline,*statusLabel,*detail,*traffic,*handshake,*banner,*footer;
    QPushButton *connectButton,*importButton,*newButton,*editButton,*deleteButton,*exportButton,*installButton,*routingButton;
    QCheckBox *killSwitch,*autoconnect;
    QPlainTextEdit *logs;
    QTableWidget *peers;
    QSystemTrayIcon *tray;
    QTimer *timer;
    TrayMenu *trayMenu=nullptr;
    QAction *trayUnlock=nullptr;
    QAction *trayRouting=nullptr;
    int transparency=22;
    bool darkTheme=true;
    void applyTheme();
    QString selectedID() const;
    void refresh();
    void serviceUnavailable(const QString &reason, bool missing);
    QString componentStatus() const;
    void applyState(const QJsonObject &state);
    void updateActions();
    void call(const QString &method,const QVariantList &args={},std::function<void(const QVariantList &)> success={});
    void showError(const QString &message);
    void editor(const QString &id,const QString &name,const QString &config,const QString &publicKey={});
    void importFiles();
    void importNext(std::shared_ptr<ConfigFiles> files,int index,std::shared_ptr<QStringList> errors);
    void exportProfiles();
    void exportNext(std::shared_ptr<ConfigFiles> files,std::shared_ptr<QStringList> ids,int index,const QString &path);
    void setupTray();
    void startTrayProfile(const QString &id,bool restart=false);
    void applicationSettings();
    void chooseRoutingInterfaces();
    void exportRouting();
    void importRouting();
    void deleteRoutingMode();
    void resetRouting();
    void openRouting();
    void installSystem();
};
