package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"awgdesktop/internal/routing"
	"github.com/godbus/dbus/v5"
)

func TestApplicationEnvironment(t *testing.T) {
	environment := applicationEnvironment([]string{"APPDIR=/tmp/mount", "APPIMAGE=/tmp/client.AppImage", "LD_LIBRARY_PATH=/tmp/mount/usr/lib:/keep/lib", "PATH=/tmp/mount/usr/bin:/usr/bin", "QT_PLUGIN_PATH=/tmp/mount/plugins", "QT_QPA_PLATFORM=xcb;wayland", "AWGDESKTOP_QPA_AUTOMATIC=1", "HOME=/home/user"})
	text := strings.Join(environment, "\n")
	for _, unexpected := range []string{"/tmp/mount", "APPIMAGE=", "QT_PLUGIN_PATH=", "QT_QPA_PLATFORM="} {
		if strings.Contains(text, unexpected) {
			t.Fatal("AppImage environment escaped into user application:", text)
		}
	}
	for _, wanted := range []string{"LD_LIBRARY_PATH=/keep/lib", "PATH=/usr/bin", "HOME=/home/user"} {
		if !strings.Contains(text, wanted) {
			t.Fatal("user environment lost:", text)
		}
	}
}
func TestAppImageDetection(t *testing.T) {
	path := filepath.Join(t.TempDir(), "binary")
	if err := os.WriteFile(path, []byte("\x7fELF\x02\x01\x01\x00AI\x02"), 0700); err != nil {
		t.Fatal(err)
	}
	if !isAppImage(path) || isAppImage("/usr/bin/true") {
		t.Fatal("wrong AppImage detection")
	}
}
func TestManagedChild(t *testing.T) {
	if os.Getenv("AWG_LAUNCH_CHILD") != "yes" {
		t.Skip("managed exec child")
	}
	if os.Geteuid() == 0 {
		t.Fatal("application was launched as root")
	}
	data, err := os.ReadFile("/proc/self/status")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "NoNewPrivs:\t1") {
		t.Fatal("privilege elevation was not disabled")
	}
	if os.Getenv("APPDIR") != "" || os.Getenv("QT_QPA_PLATFORM") != "" {
		t.Fatal("parent AppImage variables leaked")
	}
	group, err := routing.GroupPath(uint32(os.Getpid()))
	if err != nil || !strings.Contains(group, "app-awgdesktop-") {
		t.Fatal("missing managed cgroup", group, err)
	}
	output, err := exec.Command("cat", "/proc/self/cgroup").Output()
	if err != nil || !strings.Contains(string(output), group) {
		t.Fatal("child did not inherit cgroup", string(output), err)
	}
	resolver, err := os.ReadFile("/etc/resolv.conf")
	if err != nil || !strings.Contains(string(resolver), "nameserver 10.77.0.53") {
		t.Fatal("missing private VPN DNS", err)
	}
	fmt.Println("MANAGED_CHILD_OK")
}

type launchBackend struct {
	conn     *dbus.Conn
	target   string
	mu       sync.Mutex
	prepared bool
}

func (b *launchBackend) GetApplicationRule(string, string) (string, *dbus.Error) {
	data, err := json.Marshal(application{VPNDNS: []netip.Addr{netip.MustParseAddr("10.77.0.53")}, Rule: routing.Rule{Kind: "application", Value: b.target, Arguments: []string{"-test.run=^TestManagedChild$", "-test.v"}, Target: "vpn"}, Enabled: true, Profile: "global"})
	if err != nil {
		return "", dbus.MakeFailedError(err)
	}
	return string(data), nil
}
func (b *launchBackend) PrepareApplication(sender dbus.Sender, _ string, _ string) *dbus.Error {
	var pid uint32
	if err := b.conn.BusObject().Call("org.freedesktop.DBus.GetConnectionUnixProcessID", 0, string(sender)).Store(&pid); err != nil {
		return dbus.MakeFailedError(err)
	}
	if _, err := routing.GroupPath(pid); err != nil {
		return dbus.MakeFailedError(err)
	}
	b.mu.Lock()
	b.prepared = true
	b.mu.Unlock()
	return nil
}
func TestRealManagedLauncher(t *testing.T) {
	if os.Getenv("AWG_TEST_USER_SCOPE") != "yes" {
		t.Skip("opt-in transient user scope test; no host routing changes")
	}
	if os.Geteuid() == 0 {
		t.Skip("must run as the desktop user")
	}
	temporary := t.TempDir()
	binary := filepath.Join(temporary, "awg-launch")
	if output, err := exec.Command("go", "build", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %s %v", output, err)
	}
	own, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(own)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(temporary, "unique-managed-application")
	if err = os.WriteFile(target, contents, 0700); err != nil {
		t.Fatal(err)
	}
	daemon := exec.Command("dbus-daemon", "--session", "--nofork", "--print-address=1")
	pipe, err := daemon.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = daemon.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = daemon.Process.Kill(); _ = daemon.Wait() }()
	address, err := bufio.NewReader(pipe).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	conn, err := dbus.Dial(strings.TrimSpace(address))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err = conn.Auth(nil); err != nil {
		t.Fatal(err)
	}
	if err = conn.Hello(); err != nil {
		t.Fatal(err)
	}
	backend := &launchBackend{conn: conn, target: target}
	if err = conn.Export(backend, "/org/amneziawg/Desktop1", "org.amneziawg.Desktop1"); err != nil {
		t.Fatal(err)
	}
	if _, err = conn.RequestName("org.amneziawg.Desktop1", dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, binary, "--rule", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	command.Env = append(os.Environ(), "DBUS_SYSTEM_BUS_ADDRESS="+strings.TrimSpace(address), "AWG_LAUNCH_CHILD=yes", "APPDIR=/tmp/fake-client-mount", "APPIMAGE=/tmp/client.AppImage", "QT_QPA_PLATFORM=xcb;wayland", "AWGDESKTOP_QPA_AUTOMATIC=1")
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("managed launch: %s %v", output, err)
	}
	if !strings.Contains(string(output), "MANAGED_CHILD_OK") {
		t.Fatalf("child was not executed: %s", output)
	}
	backend.mu.Lock()
	prepared := backend.prepared
	backend.mu.Unlock()
	if !prepared {
		t.Fatal("program executed before route preparation")
	}
}
