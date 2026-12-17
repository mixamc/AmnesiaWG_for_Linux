Name: awgdesktop
Version: 1.0.0
Release: 1%{?dist}
Summary: AmneziaWG desktop VPN client
License: MIT AND GPL-2.0-only
Source0: awgdesktop-stage.tar.gz
Requires: qt6-qtbase-gui, qt6-qtsvg, libarchive, iproute, nftables, polkit, systemd, kmod
%description
Qt desktop interface with profiles and an optional IPv4/IPv6 kill switch.
%prep
%setup -q -c
%build
%install
mkdir -p %{buildroot}
cp -a usr %{buildroot}/
%files
/usr/bin/awgdesktop
/usr/lib/awgdesktop
/usr/lib/systemd/system/awgdesktop.service
/usr/lib/modules-load.d/awgdesktop.conf
/usr/share/applications/awgdesktop.desktop
/usr/share/icons/hicolor/256x256/apps/awgdesktop.png
/usr/share/dbus-1/system.d/org.amneziawg.Desktop1.conf
/usr/share/dbus-1/system-services/org.amneziawg.Desktop1.service
/usr/share/polkit-1/actions/org.amneziawg.desktop.policy
/usr/share/awgdesktop
/usr/share/doc/awgdesktop
/usr/share/licenses/awgdesktop
