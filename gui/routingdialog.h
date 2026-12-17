#pragma once
#include <QDialog>
#include <QDBusConnection>
#include <QJsonObject>
#include <functional>

class AdaptivePanel;class DomainGroups;class QCheckBox;class QComboBox;class QTableWidget;class QLabel;class QDialogButtonBox;
class RoutingDialog : public QDialog {
    Q_OBJECT
public:
    RoutingDialog(const QDBusConnection &connection,const QJsonObject &payload,const QString &selectedProfile,bool demo=false,QWidget *parent=nullptr);
signals:
    void routingSaved();
private:
    QDBusConnection bus;
    QJsonObject store,payload,savedDocument;
    QString scope,profile,editingMode;
    bool demo=false,loading=false,busy=false;
    bool adaptiveSeen = false;
    bool separateModes = false;
    std::function<void(bool)> updateModeView;
    QCheckBox *enabled;
    QComboBox *scopeChoice,*profileChoice,*mode,*direct;
    QTableWidget *tables[3];
    AdaptivePanel *adaptive;
    DomainGroups *groups;
    QLabel *message;
    QDialogButtonBox *saveButtons;
    QWidget *cacheActions;
    QString kind(int tab)const;
    QJsonObject policy()const;
    QJsonObject rowRule(QTableWidget *table,int row)const;
    void stash();
    void setPolicy(const QJsonObject &policy);
    void loadPolicy(bool focus = false);
    void addRow(QTableWidget *table,const QJsonObject &rule,int row=-1);
    QComboBox *interfaceChoice(const QString &selected,bool includeVPN=true);
    void editRule(int tab,int row=-1);
    void applicationAction(const QString &id,bool shortcut);
    void save(std::function<void()> success);
    void setBusy(bool value);
    QString context()const;
};
