package main

import (
	"fmt"
	"net/netip"
	"os"
	"runtime"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == "--dns-exec" {
		if err := dnsExec(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	os.Exit(m.Run())
}
func TestDNSContextChild(t *testing.T) {
	if os.Getenv("AWG_DNS_CHILD") != "yes" {
		t.Skip("DNS namespace child")
	}
	if os.Getuid() != os.Geteuid() || os.Getuid() == 0 {
		t.Fatal("wrong application user")
	}
	data, err := os.ReadFile("/etc/resolv.conf")
	if err != nil || !strings.Contains(string(data), "nameserver 192.0.2.53") {
		t.Fatal("missing private DNS", err)
	}
	nss, err := os.ReadFile("/etc/nsswitch.conf")
	if err != nil || !strings.Contains(string(nss), "hosts: files dns") {
		t.Fatal("NSS delegates to host DNS", err)
	}
	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"CapEff:\t0000000000000000", "CapPrm:\t0000000000000000", "CapAmb:\t0000000000000000", "NoNewPrivs:\t1"} {
		if !strings.Contains(string(status), field) {
			t.Fatalf("privileges not dropped: %s", field)
		}
	}
	fmt.Println("PRIVATE_DNS_CHILD_OK")
}
func TestRealDNSNamespace(t *testing.T) {
	if os.Getenv("AWG_TEST_USER_SCOPE") != "yes" || os.Getuid() == 0 {
		t.Skip("opt-in ordinary-user mount namespace test")
	}
	original, err := os.ReadFile("/etc/resolv.conf")
	if err != nil {
		t.Fatal(err)
	}
	own, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err = unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	if err = runWithDNS(own, []string{own, "-test.run=^TestDNSContextChild$", "-test.v"}, append(os.Environ(), "AWG_DNS_CHILD=yes"), []netip.Addr{netip.MustParseAddr("192.0.2.53")}); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile("/etc/resolv.conf")
	if err != nil || string(after) != string(original) {
		t.Fatal("host resolver changed", err)
	}
}
