package routing

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

func TestNameServerData(t *testing.T) {
	rows := []map[string]dbus.Variant{{"address": dbus.MakeVariant("192.168.1.1")}, {"address": dbus.MakeVariant("127.0.0.53")}, {"address": dbus.MakeVariant("fe80::1")}, {"address": dbus.MakeVariant("not-an-ip")}}
	servers := nameServerData(dbus.MakeVariant(rows), "wlan0")
	if len(servers) != 2 || servers[0].String() != "192.168.1.1" || servers[1].String() != "fe80::1%wlan0" {
		t.Fatal(servers)
	}
}

func TestLiveInterfaceDNS(t *testing.T) {
	device := os.Getenv("AWG_TEST_DNS_LINK")
	if device == "" {
		t.Skip("opt-in read-only resolver check")
	}
	bus, err := dbus.ConnectSystemBus()
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	servers, err := InterfaceDNS(ctx, bus, device)
	if err != nil || len(servers) == 0 {
		t.Fatal(servers, err)
	}
	t.Log(device, servers)
}
