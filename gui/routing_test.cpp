#include "routingdialog.h"
#include "domaingroups.h"
#include "interfacechoice.h"
#include "theme.h"
#include <QtTest>
#include <QCheckBox>
#include <QComboBox>
#include <QDBusConnection>
#include <QDialogButtonBox>
#include <QFileDialog>
#include <QJsonArray>
#include <QJsonDocument>
#include <QLabel>
#include <QPushButton>
#include <QTableWidget>
#include <QTemporaryDir>
#include <QTimer>
#include <QLineEdit>
#include <QPlainTextEdit>
#include <QMessageBox>
#include <QListWidget>
#include <QTabWidget>
#include <QSpinBox>
#include <QScopeGuard>

static const QString p1="11111111111111111111111111111111",p2="22222222222222222222222222222222",ruleID="aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa";
static QJsonObject data(){QJsonObject rule{{"id",ruleID},{"enabled",true},{"kind","domain"},{"value","example.com"},{"target","vpn"}};QJsonObject policy{{"enabled",true},{"mode","whitelist"},{"direct_interface","auto"},{"rules",QJsonArray{rule}}};return {{"mode_profiles_supported",true},{"store",QJsonObject{{"scope","global"},{"global",policy},{"profiles",QJsonObject{}}}},{"profiles",QJsonArray{QJsonObject{{"id",p1},{"name","Первый профиль"}},QJsonObject{{"id",p2},{"name","Второй профиль"}}}},{"interfaces",QJsonArray{QJsonObject{{"name","wlan0"},{"up",true}}}}};}
class FakeRouting : public QObject {
    Q_OBJECT
    Q_CLASSINFO("D-Bus Interface","org.amneziawg.Desktop1")
public:
    QJsonObject saved;
    int count = 0;
    QJsonArray cacheEntries;
    QStringList cacheClearArgs;
public slots:
    Q_SCRIPTABLE void SaveRouting(const QString &document){saved=QJsonDocument::fromJson(document.toUtf8()).object();++count;}
    Q_SCRIPTABLE QString GetAdaptiveCache() {
        return QString::fromUtf8(QJsonDocument(QJsonObject{
            {"scope", "global"}, {"hours", 0}, {"entries", cacheEntries}
        }).toJson(QJsonDocument::Compact));
    }
    Q_SCRIPTABLE void ClearAdaptiveCache(const QString &scope, const QString &name) {
        cacheClearArgs = {scope, name};
        cacheEntries = {};
    }
};
class RoutingTest : public QObject {
    Q_OBJECT
    FakeRouting backend;
private slots:
    void initTestCase(){QApplication::setAttribute(Qt::AA_DontUseNativeDialogs);auto bus=QDBusConnection::sessionBus();QVERIFY(bus.registerService("org.amneziawg.Desktop1"));QVERIFY(bus.registerObject("/org/amneziawg/Desktop1",&backend,QDBusConnection::ExportScriptableSlots));}
    void domainImportNormalizesAndRejectsBadFields() {
        const auto imported = parseDomainList(QString(QChar(0xfeff)) +
            " \"PORTAL.example.\" ;\t*.corp.example| portal.example\r\nпример.рф,");
        QVERIFY2(imported.error.isEmpty(), qPrintable(imported.error));
        QCOMPARE(imported.domains, (QStringList{"portal.example", "corp.example", "xn--e1afmkfd.xn--p1ai"}));
        QCOMPARE(parseDomainList("one.example::two.example::", "::").domains,
            (QStringList{"one.example", "two.example"}));
        for (const auto &bad : QStringList{"bad name.example", "https://a.example", "192.0.2.1",
                "a.example:443", "bad-.example", "a.example/path", "a..example"}) {
            const auto checked = parseDomainList("valid.example;" + bad);
            QVERIFY2(!checked.error.isEmpty(), qPrintable(bad));
            QVERIFY(checked.domains.isEmpty());
        }
    }

    void adaptiveManualGroupUsesSelectedInterface() {
        auto payload = data();
        payload["domain_groups_supported"] = true;
        payload["network_groups_supported"] = true;
        payload["adaptive_supported"] = true;
        backend.count = 0;
        auto *dialog = new RoutingDialog(QDBusConnection::sessionBus(), payload, p1);
        dialog->show();
        auto *mode = dialog->findChild<QComboBox *>("routingMode");
        mode->setCurrentIndex(mode->findData("adaptive"));
        auto *tabs = dialog->findChild<QTabWidget *>();
        tabs->setCurrentIndex(5);
        QVERIFY(!dialog->findChild<QPushButton *>("adaptiveAddDomainGroup"));
        tabs->setCurrentIndex(3);
        dialog->findChild<QPushButton *>("domainGroupAdd")->click();
        auto *domains = dialog->findChild<QPlainTextEdit *>("domainGroupDomains");
        QVERIFY(domains);
        auto *editor = qobject_cast<QDialog *>(domains->window());
        QVERIFY(!editor->findChild<QCheckBox *>("domainGroupAdaptiveOnly"));
        editor->findChild<QLineEdit *>("domainGroupName")->setText("Work");
        auto *iface = editor->findChild<QComboBox *>("domainGroupInterface");
        iface->setCurrentIndex(iface->findData("wlan0"));
        auto *match = editor->findChild<QComboBox *>("domainMatch");
        QVERIFY(match && !match->currentData().toBool());
        match->setCurrentIndex(match->findData(true));
        domains->setPlainText(" portal.example, MAIL.example. ; portal.example");
        editor->findChild<QPlainTextEdit *>("routingGroupNetworks")->setPlainText("192.0.2.31/24; 2001:DB8::9");
        editor->findChild<QDialogButtonBox *>()->button(QDialogButtonBox::Save)->click();
        QCOMPARE(dialog->findChild<QTableWidget *>("domainGroupsTable")->rowCount(), 1);
        auto *buttons = dialog->findChild<QDialogButtonBox *>(QString(), Qt::FindDirectChildrenOnly);
        buttons->button(QDialogButtonBox::Apply)->click();
        QTRY_COMPARE(backend.count, 1);
        const auto group = backend.saved["global"].toObject()["domain_groups"].toArray()[0].toObject();
        QCOMPARE(group["name"].toString(), QString("Work"));
        QCOMPARE(group["target"].toString(), QString("wlan0"));
        QCOMPARE(group["domains"].toArray(), (QJsonArray{"portal.example", "mail.example"}));
        QCOMPARE(group["networks"].toArray(), (QJsonArray{"192.0.2.0/24", "2001:db8::9/128"}));
        QVERIFY(group["adaptive_only"].toBool());
        QVERIFY(group["exact_domain"].toBool());
        tabs->setCurrentIndex(3);
        for (int i=0; i<3; ++i) QVERIFY(!tabs->isTabVisible(i));
        auto *table = dialog->findChild<QTableWidget *>("domainGroupsTable");
        QVERIFY(table && !table->isRowHidden(0));
        mode->setCurrentIndex(mode->findData("exceptions"));
        QCOMPARE(table->rowCount(), 0);
        QVERIFY(!tabs->isTabVisible(3));
        QVERIFY(tabs->isTabVisible(0) && tabs->isTabVisible(1) && tabs->isTabVisible(2));
        dialog->reject();
    }
    void switchingModesRestoresIndependentRulesAndToggles() {
        auto payload = data();
        payload["adaptive_supported"] = true;
        auto *dialog = new RoutingDialog(QDBusConnection::sessionBus(), payload, p1);
        dialog->show();
        auto *mode = dialog->findChild<QComboBox *>("routingMode");
        auto *enabled = dialog->findChild<QCheckBox *>("routingEnabled");
        auto *domains = dialog->findChild<QTableWidget *>("routingTable0");
        auto *tabs = dialog->findChild<QTabWidget *>();
        QVERIFY(enabled->isChecked());
        QCOMPARE(domains->rowCount(), 1);
        mode->setCurrentIndex(mode->findData("adaptive"));
        QVERIFY(!enabled->isChecked());
        QCOMPARE(domains->rowCount(), 0);
        for (int index = 0; index < 3; ++index)
            QVERIFY(!tabs->isTabVisible(index));
        QVERIFY(tabs->currentWidget()->isAncestorOf(domains));
        enabled->setChecked(true);
        mode->setCurrentIndex(mode->findData("exceptions"));
        QCOMPARE(domains->rowCount(), 1);
        auto *target = qobject_cast<QComboBox *>(domains->cellWidget(0, 2));
        target->setCurrentIndex(target->findData("wlan0"));
        mode->setCurrentIndex(mode->findData("whitelist"));
        QCOMPARE(qobject_cast<QComboBox *>(domains->cellWidget(0, 2))->currentData().toString(), QString("vpn"));
        mode->setCurrentIndex(mode->findData("adaptive"));
        QVERIFY(enabled->isChecked());
        QCOMPARE(domains->rowCount(), 0);
        mode->setCurrentIndex(mode->findData("exceptions"));
        QCOMPARE(qobject_cast<QComboBox *>(domains->cellWidget(0, 2))->currentData().toString(), QString("wlan0"));
        const auto hosts = dialog->findChild<QWidget *>("systemHostsPage");
        QVERIFY(hosts);
        tabs->setCurrentWidget(hosts);
        QVERIFY(hosts->findChild<QPlainTextEdit *>("systemHostsText")->isReadOnly());
        QVERIFY(!dialog->findChild<QDialogButtonBox *>(QString(), Qt::FindDirectChildrenOnly)->isVisible());
        dialog->reject();
    }
    void interfacePopupStaysAtControlAndHonorsVisibility() {
        QSettings settings;
        const auto previous = settings.value("routing/interfaceVisibility");
        const auto restore = qScopeGuard([&]() {
            if (previous.isValid())
                settings.setValue("routing/interfaceVisibility", previous);
            else
                settings.remove("routing/interfaceVisibility");
        });
        settings.setValue("routing/interfaceVisibility", QVariantMap{{"wlan0", false}, {"veth123", true}});
        InterfaceCombo combo;
        QJsonArray interfaces{QJsonObject{{"name", "wlan0"}}, QJsonObject{{"name", "veth123"}},
            QJsonObject{{"name", "veth456"}}};
        for (int i = 0; i < 50; ++i)
            interfaces.append(QJsonObject{{"name", "ppp" + QString::number(i)}});
        addVisibleInterfaces(&combo, interfaces);
        QCOMPARE(combo.findData("wlan0"), -1);
        QCOMPARE(combo.findData("veth456"), -1);
        QVERIFY(combo.findData("veth123") >= 0);
        QCOMPARE(combo.count(), 51);
        combo.resize(220, 32);
        combo.move(100, 100);
        combo.show();
        combo.showPopup();
        const auto rect = combo.view()->window()->geometry();
        QCOMPARE(rect.top(), combo.mapToGlobal(QPoint(0, combo.height())).y());
        QVERIFY(rect.height() <= (combo.view()->sizeHintForRow(0) + 10) * 8 + 8);
        combo.hidePopup();
    }
    void independentCopiesAndSave(){
        backend.count=0;auto *dialog=new RoutingDialog(QDBusConnection::sessionBus(),data(),p1);dialog->show();
        auto *scope=dialog->findChild<QComboBox*>("routingScope");auto *profiles=dialog->findChild<QComboBox*>("routingProfile");auto *table=dialog->findChild<QTableWidget*>("routingTable0");
        QVERIFY(!profiles->isEnabled());scope->setCurrentIndex(1);QVERIFY(profiles->isEnabled());QCOMPARE(table->rowCount(),1);
        auto *target=qobject_cast<QComboBox*>(table->cellWidget(0,2));target->setCurrentIndex(target->findData("wlan0"));
        profiles->setCurrentIndex(1);QCOMPARE(qobject_cast<QComboBox*>(table->cellWidget(0,2))->currentData().toString(),QString("vpn"));
        dialog->findChild<QDialogButtonBox*>()->button(QDialogButtonBox::Save)->click();QTRY_COMPARE(backend.count,1);
        auto store=backend.saved;QCOMPARE(store["scope"].toString(),QString("profile"));auto copies=store["profiles"].toObject();
        QCOMPARE(copies[p1].toObject()["rules"].toArray()[0].toObject()["target"].toString(),QString("wlan0"));QCOMPARE(copies[p2].toObject()["rules"].toArray()[0].toObject()["target"].toString(),QString("vpn"));QCOMPARE(store["global"].toObject()["rules"].toArray()[0].toObject()["target"].toString(),QString("vpn"));
    }
    void repeatedTransitionReplacesOldCopies(){
        auto payload=data();auto store=payload["store"].toObject();auto old=store["global"].toObject();auto rules=old["rules"].toArray();auto rule=rules[0].toObject();rule["target"]="wlan0";rules[0]=rule;old["rules"]=rules;store["profiles"]=QJsonObject{{p1,old},{p2,old}};payload["store"]=store;
        auto *dialog=new RoutingDialog(QDBusConnection::sessionBus(),payload,p1);dialog->show();auto *scope=dialog->findChild<QComboBox*>("routingScope");auto *profiles=dialog->findChild<QComboBox*>("routingProfile");auto *table=dialog->findChild<QTableWidget*>("routingTable0");
        scope->setCurrentIndex(1);QCOMPARE(qobject_cast<QComboBox*>(table->cellWidget(0,2))->currentData().toString(),QString("vpn"));
        auto *target=qobject_cast<QComboBox*>(table->cellWidget(0,2));target->setCurrentIndex(target->findData("wlan0"));
        scope->setCurrentIndex(0);scope->setCurrentIndex(1);QCOMPARE(qobject_cast<QComboBox*>(table->cellWidget(0,2))->currentData().toString(),QString("vpn"));
        profiles->setCurrentIndex(1);QCOMPARE(qobject_cast<QComboBox*>(table->cellWidget(0,2))->currentData().toString(),QString("vpn"));dialog->reject();
    }
    void shortcutOpensLocationPickerAndCancelDoesNotSave(){
        backend.count=0;auto payload=data();auto store=payload["store"].toObject();auto policy=store["global"].toObject();policy["rules"]=QJsonArray{QJsonObject{{"id",ruleID},{"enabled",true},{"kind","application"},{"value","/usr/bin/firefox"},{"target","vpn"}}};store["global"]=policy;payload["store"]=store;
        auto *dialog=new RoutingDialog(QDBusConnection::sessionBus(),payload,p1);dialog->show();auto *table=dialog->findChild<QTableWidget*>("routingTable2");QVERIFY(table);QPushButton *shortcut=nullptr;for(auto *button:table->findChildren<QPushButton*>())if(button->text()=="Создать ярлык")shortcut=button;QVERIFY(shortcut);
        bool picker=false;QTimer dismiss;connect(&dismiss,&QTimer::timeout,[&](){for(auto *widget:QApplication::topLevelWidgets())if(auto *file=qobject_cast<QFileDialog*>(widget)){picker=true;file->reject();}});dismiss.start(10);shortcut->click();dismiss.stop();QVERIFY(picker);QCOMPARE(backend.count,0);dialog->reject();
    }
    void adaptiveMode(){
        backend.count=0;auto payload=data();payload["adaptive_supported"]=true;
        payload["adaptive_dns_supported"] = true;
        payload["adaptive_pins_supported"] = true;
        auto interfaces = payload["interfaces"].toArray();
        interfaces.append(QJsonObject{{"name", "ppp7"}, {"up", false}, {"previous", true}});
        payload["interfaces"] = interfaces;
        auto *d=new RoutingDialog(QDBusConnection::sessionBus(),payload,p1);
        d->setStyleSheet(glassStyle(true,10));d->show();
        auto *mode=d->findChild<QComboBox*>("routingMode");mode->setCurrentIndex(mode->findData("adaptive"));
        auto *tabs=d->findChild<QTabWidget*>();QCOMPARE(tabs->currentIndex(),3);
        auto *ttl=d->findChild<QComboBox*>("adaptiveHours");ttl->setCurrentIndex(ttl->findData(0));
        QVERIFY(!d->findChild<QCheckBox*>("adaptiveBypass")->isChecked());
        auto *choice = d->findChild<QComboBox*>("adaptiveInterface");
        QVERIFY(choice);
        QVERIFY(!choice->isEditable());
        const auto previous = choice->findData("ppp7");
        QVERIFY(previous >= 0);
        QVERIFY(choice->itemText(previous).contains("ранее использовался"));
        choice->setCurrentIndex(previous);
        d->findChild<QPushButton*>("adaptiveAddInterface")->click();
        auto file=qEnvironmentVariable("AWG_TEST_ADAPTIVE_SCREENSHOT");
        if(!file.isEmpty()){QTest::qWait(80);QVERIFY(d->grab().save(file));}
        tabs->setCurrentIndex(4);d->findChild<QPushButton*>("adaptiveAdd")->click();
        auto *domain=d->findChild<QLineEdit*>("chainDomain");QVERIFY(domain);
        domain->setText("db.example.org");
        auto *editor=qobject_cast<QDialog*>(domain->window());QVERIFY(editor);
        auto *check=editor->findChild<QComboBox*>("adaptiveChainProtocol");check->setCurrentIndex(check->findData("tcp"));
        auto *dns = editor->findChild<QComboBox*>("chainDNS");
        QVERIFY(dns && dns->isEnabled());
        dns->setCurrentIndex(dns->findData("ppp7"));
        editor->findChild<QSpinBox*>()->setValue(8123);
        auto *chainButtons = editor->findChild<QDialogButtonBox*>();
        chainButtons->button(QDialogButtonBox::Apply)->click();
        QVERIFY(editor->isVisible());
        auto *chains = d->findChild<QTableWidget*>("adaptiveChains");
        QCOMPARE(chains->rowCount(), 1);
        domain->setText("db2.example.org");
        chainButtons->button(QDialogButtonBox::Save)->click();
        QCOMPARE(chains->rowCount(), 1);
        QCOMPARE(chains->item(0, 0)->text(), QString("db2.example.org"));
        auto *routingButtons = d->findChild<QDialogButtonBox*>(QString(),Qt::FindDirectChildrenOnly);
        routingButtons->button(QDialogButtonBox::Apply)->click();
        QTRY_COMPARE(backend.count,1);
        QTRY_VERIFY(routingButtons->button(QDialogButtonBox::Save)->isEnabled());
        QVERIFY(d->isVisible());
        auto g=backend.saved["global"].toObject();QCOMPARE(g["mode"].toString(),QString("adaptive"));
        QCOMPARE(g["rules"].toArray().size(),0);
        QCOMPARE(g["mode_profiles"].toObject()["whitelist"].toObject()["rules"].toArray().size(),1);
        auto a=g["adaptive"].toObject();QCOMPARE(a["hours"].toInt(-1),0);QVERIFY(a["persist"].toBool());
        auto c=a["chains"].toArray()[0].toObject();QCOMPARE(c["port"].toInt(),8123);QCOMPARE(c["protocol"].toString(),QString("tcp"));
        QCOMPARE(c["order"].toArray(), (QJsonArray{"auto", "vpn", "ppp7"}));
        QCOMPARE(c["dns_via"].toString(), QString("ppp7"));
        tabs->setCurrentIndex(5);
        auto *addDomain = d->findChild<QPushButton *>("adaptivePinDomain");
        QCOMPARE(addDomain->text(), QString("Добавить домен…"));
        addDomain->click();
        auto *pinDomain = d->findChild<QLineEdit*>("adaptivePinnedDomain");
        QVERIFY(pinDomain);
        pinDomain->setText("media.example.net");
        auto *pinEditor = qobject_cast<QDialog*>(pinDomain->window());
        QVERIFY(pinEditor);
        auto *pinDevice = pinEditor->findChild<QComboBox*>("adaptivePinnedInterface");
        pinDevice->setCurrentIndex(pinDevice->findData("ppp7"));
        pinEditor->findChild<QDialogButtonBox*>()->button(QDialogButtonBox::Save)->click();
        mode->setCurrentIndex(mode->findData("exceptions"));
        routingButtons->button(QDialogButtonBox::Apply)->click();
        QTRY_COMPARE(backend.count, 2);
        QTRY_VERIFY(routingButtons->button(QDialogButtonBox::Apply)->isEnabled());
        QCOMPARE(backend.saved["global"].toObject()["mode_profiles"].toObject()["adaptive"].toObject()["adaptive"].toObject()["pins"].toArray().size(), 1);
        mode->setCurrentIndex(mode->findData("adaptive"));
        backend.cacheEntries = QJsonArray{QJsonObject{{"name", "example.net"}, {"device", "awgd0"}}};
        backend.cacheClearArgs.clear();
        tabs->setCurrentIndex(5);
        auto *autoTable = d->findChild<QTableWidget*>("adaptiveCache");
        QTRY_COMPARE(autoTable->rowCount(), 2);
        auto *search = d->findChild<QLineEdit *>("adaptiveCacheSearch");
        auto *output = d->findChild<QComboBox *>("adaptiveCacheInterface");
        QVERIFY(search && output);
        d->activateWindow();
        QVERIFY(QTest::qWaitForWindowActive(d));
        autoTable->setFocus();
        QTRY_VERIFY(autoTable->hasFocus());
        QTest::keyClick(d->windowHandle(), Qt::Key_F, Qt::ControlModifier);
        QTRY_VERIFY(search->hasFocus());
        autoTable->selectRow(0);
        search->setText("MEDIA");
        QVERIFY(!autoTable->isRowHidden(0) && autoTable->isRowHidden(1));
        output->setCurrentIndex(output->findData("vpn"));
        QVERIFY(autoTable->isRowHidden(0) && autoTable->isRowHidden(1));
        auto *editRoute = d->findChild<QPushButton *>("adaptiveEditRoute");
        QVERIFY(!editRoute->isEnabled());
        search->clear();
        QVERIFY(autoTable->isRowHidden(0) && !autoTable->isRowHidden(1));
        autoTable->selectRow(1);
        QVERIFY(editRoute->isEnabled());
        editRoute->click();
        auto *learned = d->findChild<QLineEdit *>("adaptivePinnedDomain");
        QVERIFY(learned);
        QCOMPARE(learned->text(), QString("example.net"));
        auto *learnedEditor = qobject_cast<QDialog *>(learned->window());
        QCOMPARE(learnedEditor->findChild<QComboBox *>("adaptivePinnedInterface")->currentData().toString(), QString("vpn"));
        learnedEditor->findChild<QDialogButtonBox *>()->button(QDialogButtonBox::Cancel)->click();
        output->setCurrentIndex(0);
        tabs->setCurrentIndex(3);
        auto *reset = d->findChild<QPushButton*>("adaptiveResetCache");
        QTRY_VERIFY(reset && reset->isVisible() && reset->isEnabled());
        QTimer confirmation;
        connect(&confirmation, &QTimer::timeout, d, [d]() {
            if (auto *box = d->findChild<QMessageBox*>())
                box->button(QMessageBox::Yes)->click();
        });
        confirmation.start(10);
        reset->click();
        confirmation.stop();
        QTRY_COMPARE(backend.cacheClearArgs, (QStringList{"global", QString{}}));
        QCOMPARE(tabs->currentIndex(), 5);
        QTRY_COMPARE(autoTable->rowCount(), 1);
        QCOMPARE(autoTable->item(0, 0)->text(), QString("media.example.net"));
        QVERIFY(d->isVisible());
        routingButtons->button(QDialogButtonBox::Save)->click();
        QTRY_COMPARE(backend.count, 3);
    }
    void screenshot(){const auto path=qEnvironmentVariable("AWG_ROUTING_SCREENSHOT");if(path.isEmpty())return;auto *dialog=new RoutingDialog(QDBusConnection::sessionBus(),data(),p1,true);dialog->setStyleSheet(glassStyle(qEnvironmentVariable("AWG_ROUTING_THEME")!="light",10));dialog->show();QTest::qWait(50);QVERIFY(dialog->grab().save(path));dialog->reject();}
};
QTEST_MAIN(RoutingTest)
#include "routing_test.moc"
