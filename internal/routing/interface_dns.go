// SPDX-License-Identifier: MIT
package routing

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"

	"github.com/godbus/dbus/v5"
)

func nameServerData(value dbus.Variant, device string) []netip.Addr {
	var result []netip.Addr
	var rows []map[string]dbus.Variant
	if dbus.Store([]any{value.Value()}, &rows) != nil {
		return nil
	}
	for _, row := range rows {
		address, ok := row["address"].Value().(string)
		if !ok {
			continue
		}
		ip, err := netip.ParseAddr(address)
		if err != nil || ip.IsUnspecified() || ip.IsLoopback() || ip.IsMulticast() {
			continue
		}
		if ip.Is6() && ip.IsLinkLocalUnicast() {
			ip = ip.WithZone(device)
		}
		result = append(result, ip)
	}
	return result
}

// InterfaceDNS reads only the selected link. The host resolver may already
// point at a tunnel-only DNS server and is not a safe fallback.
func InterfaceDNS(ctx context.Context, bus *dbus.Conn, device string) ([]netip.Addr, error) {
	if bus == nil || !ifaceName.MatchString(device) || device == "lo" || device == "awgd0" {
		return nil, errors.New("нет обычного DNS-интерфейса")
	}
	property := func(obj dbus.BusObject, iface, name string) (dbus.Variant, error) {
		var v dbus.Variant
		err := obj.CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, iface, name).Store(&v)
		return v, err
	}
	iface, err := net.InterfaceByName(device)
	if err != nil {
		return nil, fmt.Errorf("интерфейс %s недоступен", device)
	}
	addresses, _ := iface.Addrs()
	if !UsableInterface(iface.Flags, addresses) {
		return nil, fmt.Errorf("у интерфейса %s нет рабочего IP-адреса; выберите подключённый Wi-Fi/Ethernet", device)
	}
	var path dbus.ObjectPath
	var servers []netip.Addr
	if bus.Object("org.freedesktop.NetworkManager", "/org/freedesktop/NetworkManager").CallWithContext(ctx, "org.freedesktop.NetworkManager.GetDeviceByIpIface", 0, device).Store(&path) == nil {
		object := bus.Object("org.freedesktop.NetworkManager", path)
		for _, family := range []string{"4", "6"} {
			value, e := property(object, "org.freedesktop.NetworkManager.Device", "Ip"+family+"Config")
			if e != nil {
				continue
			}
			config, ok := value.Value().(dbus.ObjectPath)
			if !ok || config == "/" {
				continue
			}
			value, e = property(bus.Object("org.freedesktop.NetworkManager", config), "org.freedesktop.NetworkManager.IP"+family+"Config", "NameserverData")
			if e == nil {
				servers = append(servers, nameServerData(value, device)...)
			}
		}
	}
	if len(servers) == 0 {
		var link dbus.ObjectPath
		if bus.Object("org.freedesktop.resolve1", "/org/freedesktop/resolve1").CallWithContext(ctx, "org.freedesktop.resolve1.Manager.GetLink", 0, int32(iface.Index)).Store(&link) == nil {
			value, e := property(bus.Object("org.freedesktop.resolve1", link), "org.freedesktop.resolve1.Link", "DNS")
			if e == nil {
				var rows []struct {
					Family  int32
					Address []byte
				}
				if dbus.Store([]any{value.Value()}, &rows) == nil {
					for _, row := range rows {
						if ip, ok := netip.AddrFromSlice(row.Address); ok && !ip.IsLoopback() && !ip.IsUnspecified() && !ip.IsMulticast() {
							if ip.Is6() && ip.IsLinkLocalUnicast() {
								ip = ip.WithZone(device)
							}
							servers = append(servers, ip)
						}
					}
				}
			}
		}
	}
	if len(servers) == 0 {
		return nil, fmt.Errorf("не найден DNS интерфейса %s в NetworkManager/systemd-resolved; проверьте настройки DNS этого подключения", device)
	}
	unique := []netip.Addr{}
	seen := map[netip.Addr]bool{}
	for _, ip := range servers {
		if !seen[ip] {
			seen[ip] = true
			unique = append(unique, ip)
		}
		if len(unique) == 3 {
			break
		}
	}
	return unique, nil
}
