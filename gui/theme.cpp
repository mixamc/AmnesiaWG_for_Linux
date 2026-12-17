// SPDX-License-Identifier: MIT
#include "theme.h"
#include <QtGlobal>
#include <QList>
#include <utility>

QString glassStyle(bool dark,int transparency) {
    QString style=R"(
        QWidget {font-family:"Noto Sans","DejaVu Sans";font-size:13px;color:@fg;}
        QMainWindow {background:transparent;}
        QWidget#glassRoot {background:rgba(@base,@alpha);border:1px solid @edge;border-radius:12px;}
        QDialog,QMessageBox {background:@dialog;}
        QFrame#sidebar {background:@side;border:1px solid @edge;border-radius:9px;}
        QLabel {background:transparent;border:0;}
        QLabel#brand {font-size:21px;font-weight:650;letter-spacing:-0.5px;}
        QLabel#windowTitle {font-size:12px;color:@muted;}
        QLabel#headline {font-size:26px;font-weight:650;letter-spacing:-0.4px;}
        QLabel#muted {color:@muted;}
        QLabel#status {font-size:14px;font-weight:600;}
        QLabel#banner {background:@inset;border:1px solid @edge;color:@fg;padding:11px;border-radius:7px;}
        QLabel#metric {font-size:21px;font-weight:550;}
        QFrame#card {background:@card;border:1px solid @edge;border-radius:9px;}
        QPushButton {background:@button;border:1px solid @edge;border-radius:6px;padding:8px 12px;font-weight:500;}
        QPushButton:hover {background:@hover;border-color:@focus;}
        QPushButton:pressed {background:@selected;}
        QPushButton:disabled {background:@disabled;color:@dim;border-color:@edge;}
        QPushButton#primary {background:@accent;color:@inverse;border:1px solid @accent;font-weight:650;padding:12px 24px;}
        QPushButton#primary:hover {background:@accentHover;border-color:@accentHover;}
        QPushButton#primary:disabled {background:@selected;color:@dim;border-color:@edge;}
        QToolButton {background:transparent;border:0;border-radius:5px;padding:4px 10px;font-size:16px;}
        QToolButton:hover {background:@hover;}
        QToolButton#close:hover {background:@accent;color:@inverse;}
        QListWidget {background:transparent;border:0;outline:0;font-size:14px;}
        QListWidget::item {padding:13px 10px;border:1px solid transparent;border-radius:5px;margin:2px;}
        QListWidget::item:selected {background:@selected;border-color:@focus;}
        QListWidget::item:hover {background:@hover;}
        QCheckBox {spacing:10px;padding:6px 0;background:transparent;}
        QCheckBox::indicator {width:17px;height:17px;border:1px solid @focus;border-radius:4px;background:@inset;}
        QCheckBox::indicator:checked {background:@accent;border:4px solid @inset;}
        QCheckBox:disabled {color:@dim;}
        QListWidget#adaptiveOrder::item {padding:5px 8px;margin:1px;}
        QSpinBox,QPlainTextEdit,QLineEdit,QTableWidget {background:@inset;border:1px solid @edge;border-radius:7px;padding:7px;selection-background-color:@selected;selection-color:@fg;}
        QPlainTextEdit {font-family:"Noto Sans Mono","DejaVu Sans Mono";font-size:12px;}
        QTableWidget {gridline-color:@edge;alternate-background-color:@hover;}
        QTabWidget::pane {border:0;background:transparent;}
        QScrollArea#routingScroll,QWidget#routingScrollViewport,QWidget#routingScrollBody {background:transparent;border:0;}
        QTabBar::tab {padding:10px 14px;color:@muted;border-bottom:1px solid transparent;background:transparent;}
        QTabBar::tab:selected {color:@fg;border-bottom:1px solid @accent;}
        QHeaderView::section {background:@header;padding:8px;border:0;color:@muted;}
        QMenu {background:@dialog;border:1px solid @edge;padding:5px;}
        QMenu::item {padding:8px 20px;} QMenu::item:selected {background:@selected;}
        QMenu#trayMenu {background:rgba(@base,@alpha);border:1px solid @edge;border-radius:12px;padding:4px;}
        QMenu#trayMenu::item:selected {background:transparent;}
        QWidget#trayPanel,QWidget#trayProfileContent,QScrollArea#trayProfileList {background:transparent;border:0;}
        QLabel#trayBrand {font-size:17px;font-weight:650;}
        QLabel#traySummary,QLabel#trayNotice,QLabel#trayProfileDetail {font-size:12px;color:@muted;}
        QLabel#trayProfileName {font-size:14px;font-weight:600;}
        QLabel#trayEmpty {padding:12px;color:@muted;}
        QFrame#trayDivider {background:@edge;border:0;}
        QFrame#trayProfile {background:@card;border:1px solid @edge;border-radius:8px;}
        QFrame#trayProfile[active="true"] {background:@selected;border-color:@focus;}
        QMenu#trayMenu QPushButton {padding:5px 10px;font-size:12px;}
        QPushButton#trayStart {background:@accent;color:@inverse;border-color:@accent;font-weight:600;}
        QPushButton#trayStart:hover {background:@accentHover;}
        QPushButton#trayCommand {text-align:left;background:transparent;border:1px solid transparent;padding:8px 10px;}
        QPushButton#trayCommand:hover {background:@hover;border-color:@edge;}
        QComboBox {background:@button;border:1px solid @edge;border-radius:5px;padding:5px 25px 5px 9px;}
        QComboBox::drop-down {border:0;width:20px;}
        QComboBox::down-arrow {image:url(:/assets/chevron-@chevron.svg);width:12px;height:8px;}
        QComboBox QAbstractItemView {background:@dialog;color:@fg;selection-background-color:@selected;}
        QSlider::groove:horizontal {height:3px;background:@edge;border-radius:1px;}
        QSlider::sub-page:horizontal {background:@focus;}
        QSlider::handle:horizontal {width:10px;margin:-4px 0;border-radius:5px;background:@accent;}
        QScrollBar:vertical {background:transparent;width:8px;margin:2px;}
        QScrollBar::handle:vertical {background:@focus;border-radius:3px;min-height:20px;}
        QScrollBar::add-line:vertical,QScrollBar::sub-line:vertical {height:0;}
        QScrollBar::add-page:vertical,QScrollBar::sub-page:vertical {background:transparent;}
        QToolTip {background:@dialog;color:@fg;border:1px solid @edge;padding:6px;}
    )";
    const QList<std::pair<QString,QString>> colors={
        {"@chevron",dark?"light":"dark"},
        {"@accentHover",dark?"#d3d3d3":"#363636"},
        {"@accent",dark?"#eeeeee":"#202020"},
        {"@inverse",dark?"#181818":"#fafafa"},
        {"@selected",dark?"rgba(255,255,255,29)":"rgba(0,0,0,23)"},
        {"@disabled",dark?"rgba(255,255,255,5)":"rgba(0,0,0,4)"},
        {"@dialog",dark?"#252525":"#f5f5f5"},
        {"@header",dark?"#303030":"#e5e5e5"},
        {"@button",dark?"rgba(255,255,255,12)":"rgba(255,255,255,115)"},
        {"@hover",dark?"rgba(255,255,255,21)":"rgba(0,0,0,13)"},
        {"@card",dark?"rgba(255,255,255,6)":"rgba(255,255,255,95)"},
        {"@side",dark?"rgba(0,0,0,36)":"rgba(255,255,255,43)"},
        {"@inset",dark?"rgba(0,0,0,23)":"rgba(255,255,255,80)"},
        {"@focus",dark?"rgba(255,255,255,95)":"rgba(0,0,0,80)"},
        {"@edge",dark?"rgba(255,255,255,30)":"rgba(0,0,0,29)"},
        {"@muted",dark?"#ababab":"#656565"},
        {"@dim",dark?"#6e6e6e":"#a0a0a0"},
        {"@fg",dark?"#eeeeee":"#202020"},
        {"@base",dark?"27,27,27":"243,243,243"},
        {"@alpha",QString::number(qRound((100-qBound(0,transparency,45))*2.55))}
    };
    for(const auto &[token,value]:colors)style.replace(token,value);
    return style;
}
