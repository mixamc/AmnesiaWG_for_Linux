#include "titlebar.h"
#include <QMouseEvent>
#include <QWindow>
void TitleBar::mousePressEvent(QMouseEvent *event){
    if(event->button()==Qt::LeftButton && window()->windowHandle()){window()->windowHandle()->startSystemMove();event->accept();return;}
    QWidget::mousePressEvent(event);
}
void TitleBar::mouseDoubleClickEvent(QMouseEvent *event){
    if(event->button()==Qt::LeftButton){if(window()->isMaximized())window()->showNormal();else window()->showMaximized();event->accept();return;}
    QWidget::mouseDoubleClickEvent(event);
}
