package engine

import (
	"context"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Run ONLY via scripts/test-firewall.sh, inside a fresh network namespace.
func TestRealFirewall(t *testing.T) {
	if os.Getenv("AWGDESKTOP_ISOLATED_NETNS") != "yes" {
		t.Skip("requires an isolated network namespace")
	}
	ctx := context.Background()
	e := &Engine{Runner: ExecRunner{}, Runtime: t.TempDir()}
	for _, args := range [][]string{{"link", "set", "lo", "name", "uplink0"}, {"link", "set", "uplink0", "up"}, {"-4", "addr", "add", "192.0.2.1/32", "dev", "uplink0"}, {"-6", "addr", "add", "2001:db8::1/128", "dev", "uplink0"}} {
		if out, err := exec.Command("ip", args...).CombinedOutput(); err != nil {
			t.Fatalf("ip %v: %s: %v", args, out, err)
		}
	}
	type testSocket struct {
		conn   *net.UDPConn
		target *net.UDPAddr
		seen   chan bool
	}
	sockets := []testSocket{}
	for _, ip := range []string{"192.0.2.1", "2001:db8::1"} {
		conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP(ip)})
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		seen := make(chan bool, 32)
		sockets = append(sockets, testSocket{conn, conn.LocalAddr().(*net.UDPAddr), seen})
		go func() {
			b := make([]byte, 64)
			for {
				n, addr, err := conn.ReadFromUDP(b)
				if err != nil {
					return
				}
				seen <- true
				_, _ = conn.WriteToUDP(b[:n], addr)
			}
		}()
	}
	probe := func(target *net.UDPAddr, marked bool) bool {
		c, err := net.DialUDP("udp", nil, target)
		if err != nil {
			return false
		}
		defer c.Close()
		if marked {
			raw, _ := c.SyscallConn()
			var markErr error
			_ = raw.Control(func(fd uintptr) { markErr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_MARK, 47321) })
			if markErr != nil {
				t.Fatal(markErr)
			}
		}
		_ = c.SetDeadline(time.Now().Add(300 * time.Millisecond))
		if _, err = c.Write([]byte("probe")); err != nil {
			return false
		}
		b := make([]byte, 64)
		_, err = c.Read(b)
		return err == nil
	}
	for _, s := range sockets {
		if !probe(s.target, false) {
			t.Fatal("unprotected probe did not work")
		}
	}
	for _, s := range sockets {
		<-s.seen
	}
	remotes := []Remote{}
	for _, s := range sockets {
		ip, _ := netip.AddrFromSlice(s.target.IP)
		remotes = append(remotes, Remote{ip.Unmap(), uint16(s.target.Port)})
	}
	// The echo server's replies also need the VPN mark, since both ends live
	// inside this namespace and all output is protected by the same firewall.
	for _, s := range sockets {
		raw, _ := s.conn.SyscallConn()
		_ = raw.Control(func(fd uintptr) {
			if err := syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_MARK, 47321); err != nil {
				t.Error(err)
			}
		})
	}
	// Replies use an ephemeral destination port and are correctly blocked;
	// observing receipt verifies the exact marked endpoint exception.
	check := exec.Command("nft", "-c", "-f", "-")
	check.Stdin = strings.NewReader(FirewallRules(remotes))
	if out, err := check.CombinedOutput(); err != nil {
		t.Fatalf("kernel rejected firewall rules: %s: %v", out, err)
	}
	if err := e.ApplyFirewall(ctx, true, remotes); err != nil {
		t.Fatal(err)
	}
	defer e.ApplyFirewall(ctx, false, nil)
	for _, s := range sockets {
		if probe(s.target, false) {
			t.Fatal("IPv4/IPv6 traffic bypassed kill switch")
		}
		select {
		case <-s.seen:
			t.Fatal("unmarked packet reached endpoint")
		default:
		}
	}
	for _, s := range sockets {
		probe(s.target, true)
		select {
		case <-s.seen:
		case <-time.After(time.Second):
			t.Fatal("marked VPN endpoint packet was blocked")
		}
	}
	if enabled, err := e.FirewallEnabled(ctx); err != nil || !enabled {
		t.Fatalf("firewall state: %v %v", enabled, err)
	}
	if out, err := exec.Command("nft", "add", "rule", "inet", "awgdesktop", "output", "accept").CombinedOutput(); err != nil {
		t.Fatalf("external rule change: %s %v", out, err)
	}
	if enabled, err := e.FirewallEnabled(ctx); err != nil || enabled {
		t.Fatalf("changed firewall was presented as intact: %v %v", enabled, err)
	}
	// An atomic replacement must work with a pre-existing table too.
	if err := e.ApplyFirewall(ctx, true, remotes); err != nil {
		t.Fatal("atomic replacement:", err)
	}
	if err := e.Down(ctx); err != nil {
		t.Fatal(err)
	}
	if enabled, err := e.FirewallEnabled(ctx); err != nil || !enabled {
		t.Fatalf("disconnect removed protection: %v %v", enabled, err)
	}
	if err := e.ApplyFirewall(ctx, false, nil); err != nil {
		t.Fatal(err)
	}
	for _, s := range sockets {
		if !probe(s.target, false) {
			t.Fatal("ordinary network did not recover")
		}
	}
}
