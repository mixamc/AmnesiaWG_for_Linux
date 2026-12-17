#pragma once
#include <QWidget>
class TitleBar : public QWidget {
public:
    explicit TitleBar(QWidget *parent=nullptr):QWidget(parent){}
protected:
    void mousePressEvent(QMouseEvent *event)override;
    void mouseDoubleClickEvent(QMouseEvent *event)override;
};
