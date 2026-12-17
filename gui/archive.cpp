// SPDX-License-Identifier: MIT
#include "language.h"
#include "archive.h"
#include <archive.h>
#include <archive_entry.h>
#include <QFile>
#include <QFileInfo>
#include <QSaveFile>
#include <QSet>
#include <stdexcept>
#include <memory>

static constexpr qint64 MaxConfig = 128*1024;
ConfigFiles readConfigs(const QString &path) {
    if (QFileInfo(path).suffix().compare("zip",Qt::CaseInsensitive)!=0) {
        QFile file(path);
        if (!file.open(QIODevice::ReadOnly)||file.size()>MaxConfig) throw std::runtime_error(ui("Не удалось прочитать конфиг или файл больше 128 КиБ").toStdString());
        return {{QFileInfo(path).completeBaseName(),file.readAll()}};
    }
    std::unique_ptr<archive,decltype(&archive_read_free)> a(archive_read_new(),archive_read_free);
    archive_read_support_format_zip(a.get());
    if(archive_read_open_filename(a.get(),QFile::encodeName(path).constData(),16384)!=ARCHIVE_OK) throw std::runtime_error(ui("Не удалось открыть ZIP").toStdString());
    ConfigFiles result; archive_entry *entry=nullptr; int count=0; qint64 total=0; int status=0;
    while((status=archive_read_next_header(a.get(),&entry))==ARCHIVE_OK) {
        if(++count>1024) throw std::runtime_error(ui("В ZIP слишком много файлов").toStdString());
        const char *entryName=archive_entry_pathname_utf8(entry);
        if(!entryName) entryName=archive_entry_pathname(entry);
        QString name=QString::fromUtf8(entryName ? entryName : "");
        if(QFileInfo(name).suffix().compare("conf",Qt::CaseInsensitive)!=0) {archive_read_data_skip(a.get());continue;}
        if(archive_entry_filetype(entry)!=AE_IFREG || archive_entry_symlink(entry) || archive_entry_is_encrypted(entry)>0) throw std::runtime_error(ui("В ZIP допускаются только обычные незашифрованные конфиги").toStdString());
        if(archive_entry_size(entry)>MaxConfig || result.size()>=256) throw std::runtime_error(ui("Превышен лимит конфигов").toStdString());
        QByteArray data; char buffer[8192]; la_ssize_t n;
        while((n=archive_read_data(a.get(),buffer,sizeof(buffer)))>0) {
            data.append(buffer,static_cast<int>(n)); total+=n;
            if(data.size()>MaxConfig || total>16*1024*1024) throw std::runtime_error(ui("ZIP превышает допустимый размер").toStdString());
        }
        if(n<0) throw std::runtime_error(ui("Повреждённый или зашифрованный ZIP").toStdString());
        // Entries are read in memory, never extracted to an attacker-chosen path.
        result.append({QFileInfo(name).completeBaseName(),data});
    }
    if(status!=ARCHIVE_EOF || result.isEmpty()) throw std::runtime_error(ui("ZIP повреждён или не содержит .conf").toStdString());
    return result;
}
void writeConfigs(const QString &path,const ConfigFiles &files) {
    // QSaveFile creates the destination atomically; exported keys are owner-only.
    QSaveFile file(path);if(!file.open(QIODevice::WriteOnly)) throw std::runtime_error(ui("Не удалось создать файл экспорта").toStdString());
    if(!file.setPermissions(QFileDevice::ReadOwner|QFileDevice::WriteOwner))
        throw std::runtime_error(ui("Не удалось ограничить доступ к файлу с приватными ключами").toStdString());
    std::unique_ptr<archive,decltype(&archive_write_free)> a(archive_write_new(),archive_write_free);
    archive_write_set_format_zip(a.get());
    auto callback=[](archive *,void *data,const void *buffer,size_t size)->la_ssize_t {
        return static_cast<QSaveFile*>(data)->write(static_cast<const char*>(buffer),static_cast<qint64>(size));
    };
    if(archive_write_open(a.get(),&file,nullptr,callback,nullptr)!=ARCHIVE_OK) throw std::runtime_error(ui("Не удалось создать ZIP").toStdString());
    QSet<QString> names;
    for(int i=0;i<files.size();++i) {
        QString base=files[i].first;for(QChar &c:base){if(!c.isLetterOrNumber() && c!='-' && c!='_')c='_';}
        if(base.isEmpty())base="tunnel";
        QString name=base+".conf";
        for(int suffix=2;names.contains(name.toCaseFolded());++suffix)
            name=base+"-"+QString::number(suffix)+".conf";
        names.insert(name.toCaseFolded());
        auto *entry=archive_entry_new();QByteArray encoded=name.toUtf8();
        archive_entry_set_pathname(entry,encoded.constData());archive_entry_set_size(entry,files[i].second.size());archive_entry_set_filetype(entry,AE_IFREG);archive_entry_set_perm(entry,0600);
        int rc=archive_write_header(a.get(),entry);archive_entry_free(entry);
        if(rc!=ARCHIVE_OK || archive_write_data(a.get(),files[i].second.constData(),files[i].second.size())!=files[i].second.size()) throw std::runtime_error(ui("Не удалось записать ZIP").toStdString());
    }
    if(archive_write_close(a.get())!=ARCHIVE_OK || !file.commit())throw std::runtime_error(ui("Не удалось сохранить ZIP").toStdString());
}
