#pragma once
#include <QMenu>
#include <QJsonObject>
#include <QHash>
#include <QPointer>

class QLabel;class QScrollArea;class QVBoxLayout;class QFrame;class TrayProfileRow;class QScreen;

class TrayMenu : public QMenu {
    Q_OBJECT
public:
    explicit TrayMenu(QWidget *parent=nullptr);
    void setState(const QJsonObject &state,bool serviceAvailable,bool busy);
    void setAppearance(bool dark,int transparency);
    void popupAt(const QPoint &position);
    void popupForTray(const QRect &iconGeometry={});
    static QPoint anchoredPosition(const QRect &screen,const QRect &available,const QRect &icon,const QSize &menuSize);
signals:
    void startRequested(const QString &id);
    void stopRequested(const QString &id);
    void restartRequested(const QString &id);
    void commandRequested(const QString &command);
private:
    QWidget *panel,*profileColumn,*content;
    QScrollArea *scroll;
    QVBoxLayout *list;
    QLabel *count,*summary,*notice,*empty;
    QHash<QString,TrayProfileRow*> rows;
    QStringList order;
    QJsonObject current;
    bool available=false,working=false;
    QPointer<QScreen> anchorScreen;
    QPoint anchorPosition;
    QRect iconAnchor;
    bool trayAnchored=false;
    void fitToScreen();
    void showPopup();
};
