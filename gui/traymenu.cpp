// SPDX-License-Identifier: MIT
#include "language.h"
#include "traymenu.h"
#include "theme.h"
#include <QApplication>
#include <QDateTime>
#include <QFrame>
#include <QGuiApplication>
#include <QHBoxLayout>
#include <QJsonArray>
#include <QLabel>
#include <QPushButton>
#include <QScreen>
#include <QScrollArea>
#include <QScrollBar>
#include <QStyle>
#include <QTimer>
#include <array>
#include <algorithm>
#include <QVBoxLayout>
#include <QWidgetAction>

static QString amount(double value) {
    const QStringList units={ui("Б"),ui("КиБ"),ui("МиБ"),ui("ГиБ"),ui("ТиБ")};int unit=0;
    while(value>=1024&&unit<units.size()-1){value/=1024;++unit;}
    return QString::number(value,'f',unit?1:0)+" "+units[unit];
}
static QLabel *textLabel(const QString &text,const QString &name,QWidget *parent=nullptr) {
    auto *label=new QLabel(text,parent);label->setTextFormat(Qt::PlainText);label->setObjectName(name);return label;
}

class TrayProfileRow : public QFrame {
public:
    QLabel *title,*detail;
    QPushButton *start,*stop,*restart;
    QString name;
    TrayProfileRow(const QString &id,TrayMenu *menu,QWidget *parent):QFrame(parent) {
        setObjectName("trayProfile");setProperty("profileID",id);setFixedHeight(106);
        auto *layout=new QVBoxLayout(this);layout->setContentsMargins(12,9,12,9);layout->setSpacing(5);
        title=textLabel({},"trayProfileName");title->setMinimumWidth(0);title->setSizePolicy(QSizePolicy::Ignored,QSizePolicy::Preferred);layout->addWidget(title);
        detail=textLabel({},"trayProfileDetail");detail->setMinimumWidth(0);detail->setSizePolicy(QSizePolicy::Ignored,QSizePolicy::Preferred);layout->addWidget(detail);
        auto *buttons=new QHBoxLayout;buttons->setSpacing(6);buttons->addStretch();
        auto makeButton=[&](const QString &text,const QString &object){auto *button=new QPushButton(text);button->setObjectName(object);button->setProperty("profileID",id);button->setCursor(Qt::PointingHandCursor);buttons->addWidget(button);return button;};
        start=makeButton(ui("Запустить"),"trayStart");stop=makeButton(ui("Остановить"),"trayStop");restart=makeButton(ui("Перезапустить"),"trayRestart");
        restart->setToolTip(ui("Отключить и заново подключить этот профиль"));
        layout->addLayout(buttons);
        QObject::connect(start,&QPushButton::clicked,menu,[menu,id](){emit menu->startRequested(id);});
        QObject::connect(stop,&QPushButton::clicked,menu,[menu,id](){emit menu->stopRequested(id);});
        QObject::connect(restart,&QPushButton::clicked,menu,[menu,id](){emit menu->restartRequested(id);});
    }
    void elide() {title->setText(title->fontMetrics().elidedText(name,Qt::ElideRight,title->width()));}
    void update(const QString &newName,bool active,bool enabled,bool anotherActive,const QString &traffic) {
        name=newName;title->setToolTip(name);title->setAccessibleName(name);elide();
        detail->setText(active?traffic:ui("○  Отключён"));
        detail->setToolTip(active?ui("Получено / отправлено с момента подключения"):ui("Профиль не подключён"));
        start->setVisible(!active);stop->setVisible(active);restart->setVisible(active);
        start->setEnabled(enabled);stop->setEnabled(enabled);restart->setEnabled(enabled);
        start->setToolTip(anotherActive?ui("Переключиться с текущего VPN на этот профиль"):ui("Подключить этот профиль"));
        if(property("active").toBool()!=active){setProperty("active",active);style()->unpolish(this);style()->polish(this);}
    }
protected:
    void resizeEvent(QResizeEvent *event) override {QFrame::resizeEvent(event);elide();}
};

TrayMenu::TrayMenu(QWidget *parent):QMenu(parent) {
    setObjectName("trayMenu");setSeparatorsCollapsible(false);
    setAttribute(Qt::WA_TranslucentBackground);
    panel=new QWidget;panel->setObjectName("trayPanel");
    auto *root=new QVBoxLayout(panel);root->setContentsMargins(16,14,16,14);root->setSpacing(12);
    auto *header=new QHBoxLayout;auto *icon=new QLabel;icon->setPixmap(QIcon(":/assets/awgdesktop.png").pixmap(24,24));header->addWidget(icon);auto *brand=textLabel("AmneziaWG","trayBrand");header->addWidget(brand);header->addStretch();summary=textLabel(ui("Проверяем службу…"),"traySummary");header->addWidget(summary);root->addLayout(header);
    auto *body=new QHBoxLayout;body->setSpacing(14);root->addLayout(body,1);
    profileColumn=new QWidget;auto *profiles=new QVBoxLayout(profileColumn);profiles->setContentsMargins(0,0,0,0);profiles->setSpacing(8);
    count=textLabel(ui("ПРОФИЛИ · 0"),"muted");profiles->addWidget(count);
    scroll=new QScrollArea;scroll->setObjectName("trayProfileList");scroll->setWidgetResizable(true);scroll->setHorizontalScrollBarPolicy(Qt::ScrollBarAlwaysOff);scroll->setFrameShape(QFrame::NoFrame);scroll->setFixedHeight(320);
    content=new QWidget;content->setObjectName("trayProfileContent");list=new QVBoxLayout(content);list->setContentsMargins(0,0,6,0);list->setSpacing(8);list->setAlignment(Qt::AlignTop);scroll->setWidget(content);profiles->addWidget(scroll);
    empty=textLabel(ui("Пока нет профилей.\nДобавьте конфигурацию в приложении."),"trayEmpty",content);empty->setWordWrap(true);empty->setMinimumHeight(100);list->addWidget(empty);
    notice=textLabel("","trayNotice");notice->setMinimumWidth(0);notice->setSizePolicy(QSizePolicy::Ignored,QSizePolicy::Preferred);profiles->addWidget(notice);body->addWidget(profileColumn);
    auto *separator=new QFrame;separator->setObjectName("trayDivider");separator->setFixedWidth(1);body->addWidget(separator);
    auto *commands=new QWidget;commands->setFixedWidth(218);auto *actions=new QVBoxLayout(commands);actions->setContentsMargins(0,0,0,0);actions->setSpacing(4);actions->addWidget(textLabel(ui("ПРИЛОЖЕНИЕ"),"muted"));actions->addSpacing(4);
    auto addCommand=[this,actions](const QString &text,const QString &command){auto *button=new QPushButton(text);button->setObjectName("trayCommand");button->setProperty("command",command);button->setCursor(Qt::PointingHandCursor);actions->addWidget(button);connect(button,&QPushButton::clicked,this,[this,command](){hide();emit commandRequested(command);});};
    addCommand(ui("Открыть AmneziaWG"),"open");addCommand(ui("Настройки приложения"),"settings");
    addCommand(ui("Настройки маршрутизации"),"routing");
    addCommand(ui("Выключить kill switch"),"unlock");addCommand(ui("Системный компонент"),"install");addCommand(ui("Скрыть окно"),"hide");actions->addStretch();addCommand(ui("Выйти из приложения"),"quit");body->addWidget(commands);
    auto *action=new QWidgetAction(this);action->setDefaultWidget(panel);addAction(action);
    setAppearance(true,0);
}

void TrayMenu::setAppearance(bool dark,int transparency) {
    setStyleSheet(glassStyle(dark,qMin(transparency,12)));
}

void TrayMenu::setState(const QJsonObject &state,bool serviceAvailable,bool busy) {
    current=state;available=serviceAvailable;working=busy;
    const auto profiles=state["profiles"].toArray();QStringList next;
    for(const auto &value:profiles)next<<value.toObject()["id"].toString();
    if(next!=order){
        const int position=scroll->verticalScrollBar()->value();
        qDeleteAll(rows);rows.clear();order=next;
        for(const auto &id:order){auto *row=new TrayProfileRow(id,this,content);rows.insert(id,row);list->addWidget(row);}
        list->activate();scroll->verticalScrollBar()->setValue(position);
    }
    empty->setVisible(profiles.isEmpty());
    const auto active=state["active_id"].toString();const bool usable=available&&!working&&!state["busy_other"].toBool();
    double rx=0,tx=0;for(const auto &peer:state["peers"].toArray()){rx+=peer.toObject()["rx"].toDouble();tx+=peer.toObject()["tx"].toDouble();}
    const QString traffic="●  ↓ "+amount(rx)+"   ↑ "+amount(tx);
    for(const auto &value:profiles){const auto profile=value.toObject();const auto id=profile["id"].toString();rows[id]->update(profile["name"].toString(),id==active,usable,!active.isEmpty(),traffic);}
    count->setText(ui("ПРОФИЛИ · ")+QString::number(profiles.size()));
    summary->setText(!available?ui("Служба недоступна"):working?ui("Выполняется…"):!active.isEmpty()?ui("●  Туннель включён"):state["protected"].toBool()?ui("Сеть заблокирована"):ui("VPN отключён"));
    const QString message=!available?ui("Откройте приложение для проверки службы."):working?ui("Дождитесь завершения операции."):state["busy_other"].toBool()?ui("Подключение используется другим пользователем."):!state["error"].toString().isEmpty()?state["error"].toString():ui("Профили и трафик обновляются автоматически.");
    notice->setToolTip(message);notice->setText(notice->fontMetrics().elidedText(message,Qt::ElideRight,qMax(100,profileColumn->width())));
    for (auto *button : findChildren<QPushButton *>("trayCommand")) {
        const auto command = button->property("command").toString();
        if (command == "unlock")
            button->setEnabled(usable && state["kill_switch"].toBool());
        else if (command == "routing")
            button->setEnabled(available && !working);
    }
    if(isVisible())fitToScreen();
}

// The D-Bus tray backend has no icon geometry. In particular, XWayland's
// QCursor can retain a position inside the main window after a Plasma click.
// Use a stable panel edge on the chosen screen instead of that stale cursor.
QPoint TrayMenu::anchoredPosition(const QRect &screen,const QRect &available,const QRect &icon,const QSize &menuSize) {
    enum Edge { Top,Bottom,Left,Right };Edge edge=Top;
    if(icon.isValid()) {
        const auto center=icon.center();
        const std::array<int,4> distance={qAbs(center.y()-screen.top()),qAbs(screen.bottom()-center.y()),qAbs(center.x()-screen.left()),qAbs(screen.right()-center.x())};
        edge=static_cast<Edge>(std::min_element(distance.begin(),distance.end())-distance.begin());
    } else if(available.top()>screen.top())edge=Top;
    else if(available.bottom()<screen.bottom())edge=Bottom;
    else if(available.left()>screen.left())edge=Left;
    else if(available.right()<screen.right())edge=Right;
    constexpr int gap=6;
    int x=icon.isValid()?icon.right()-menuSize.width()+1:available.right()-menuSize.width()-gap+1;
    int y=icon.isValid()?icon.top():available.top()+gap;
    if(edge==Top)y=available.top()+gap;
    if(edge==Bottom)y=available.bottom()-menuSize.height()-gap+1;
    if(edge==Left)x=available.left()+gap;
    if(edge==Right)x=available.right()-menuSize.width()-gap+1;
    return {qBound(available.left(),x,qMax(available.left(),available.right()-menuSize.width()+1)),qBound(available.top(),y,qMax(available.top(),available.bottom()-menuSize.height()+1))};
}
void TrayMenu::fitToScreen() {
    if(!anchorScreen)anchorScreen=QGuiApplication::primaryScreen();
    auto *screen=anchorScreen.data();
    const auto available=screen?screen->availableGeometry():QRect(0,0,1280,720);
    int widest=0;
    for(auto *row:rows)widest=qMax(widest,row->title->fontMetrics().horizontalAdvance(row->name));
    const int limit=qMax(220,qMin(620,available.width()-320));
    profileColumn->setFixedWidth(qBound(qMin(340,limit),widest+40,limit));
    scroll->setFixedHeight(qMin(320,qMax(120,available.height()-130)));
    panel->adjustSize();adjustSize();resize(sizeHint());
    if(trayAnchored)move(anchoredPosition(screen?screen->geometry():available,available,iconAnchor,size()));
    else move(qBound(available.left(),anchorPosition.x(),qMax(available.left(),available.right()-width()+1)),qBound(available.top(),anchorPosition.y(),qMax(available.top(),available.bottom()-height()+1)));
}
void TrayMenu::showPopup() {
    fitToScreen();popup(pos());
    // QMenu and the window manager may adjust a new popup's initial geometry.
    // Reapply its logical anchor once the native window and layout exist.
    QTimer::singleShot(0,this,[this](){if(isVisible())fitToScreen();});
}
void TrayMenu::popupAt(const QPoint &position) {
    trayAnchored=false;anchorPosition=position;anchorScreen=QGuiApplication::screenAt(position);showPopup();
}
void TrayMenu::popupForTray(const QRect &iconGeometry) {
    trayAnchored=true;iconAnchor=iconGeometry;
    if(iconGeometry.isValid())anchorScreen=QGuiApplication::screenAt(iconGeometry.center());
    if(!anchorScreen){
        anchorScreen=QGuiApplication::primaryScreen();
        // Prefer a screen with a reserved panel area if the primary has none.
        if(anchorScreen && anchorScreen->geometry()==anchorScreen->availableGeometry())
            for(auto *screen:QGuiApplication::screens())if(screen->geometry()!=screen->availableGeometry()){anchorScreen=screen;break;}
    }
    showPopup();
}
