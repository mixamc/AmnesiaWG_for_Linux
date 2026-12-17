#include "archive.h"
#include <QCoreApplication>
#include <QTemporaryDir>
#include <QFile>
#include <QFileInfo>
#include <cstdio>

int main(int argc,char **argv){
    QCoreApplication app(argc,argv);QTemporaryDir dir;
    try{
        ConfigFiles files={{"../../profile","private config\n"},{"profile","second\n"}};
        QString path=dir.path()+"/export.zip";writeConfigs(path,files);auto result=readConfigs(path);
        if(result.size()!=2 || result[0].second!=files[0].second || result[1].second!=files[1].second)return 1;
        if(result[0].first.contains('/')||result[0].first.contains(".."))return 2;
        auto permissions=QFileInfo(path).permissions();if(permissions.testFlag(QFileDevice::ReadOther)||permissions.testFlag(QFileDevice::ReadGroup))return 3;
        QFile huge(dir.path()+"/huge.conf");if(!huge.open(QIODevice::WriteOnly))return 4;huge.write(QByteArray(129*1024,'x'));huge.close();
        bool rejected=false;try{readConfigs(huge.fileName());}catch(const std::exception &){rejected=true;}if(!rejected)return 5;
        QFile invalid(dir.path()+"/invalid.zip");if(!invalid.open(QIODevice::WriteOnly))return 6;invalid.write("invalid");invalid.close();
        rejected=false;try{readConfigs(invalid.fileName());}catch(const std::exception &){rejected=true;}if(!rejected)return 7;
        writeConfigs(path,{{"work","a"},{"work-3","b"},{"work","c"},{"WORK","d"}});
        auto exported=readConfigs(path);
        if(exported.size()!=4 || exported[2].first!="work-2" || exported[3].first!="WORK-4")return 9;
    }catch(const std::exception &e){std::fprintf(stderr,"%s\n",e.what());return 8;}
    return 0;
}
