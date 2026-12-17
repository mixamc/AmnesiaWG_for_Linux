package service

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"awgdesktop/internal/engine"
	"github.com/godbus/dbus/v5"
)

type testRunner struct {
	mu sync.Mutex
	fw bool
}

func (r *testRunner) Run(_ context.Context, name string, a []string, input string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if name == "nft" {
		if a[0] == "-f" {
			r.fw = true
			return "", nil
		}
		if a[0] == "delete" {
			r.fw = false
			return "", nil
		}
		if r.fw {
			return `{"nftables":[{"table":{"family":"inet","name":"awgdesktop"}}]}`, nil
		}
		return `{"nftables":[]}`, nil
	}
	return "", errors.New("unavailable")
}
func (r *testRunner) Start(string, []string) (engine.Process, error) {
	return nil, errors.New("not a network test")
}

type subject struct {
	Kind    string
	Details map[string]dbus.Variant
}
type authResult struct {
	Authorized bool
	Challenge  bool
	Details    map[string]string
}
type authority struct {
	mu    sync.Mutex
	allow bool
	last  subject
}

func (a *authority) CheckAuthorization(s subject, _ string, _ map[string]string, _ uint32, _ string) (authResult, *dbus.Error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.last = s
	return authResult{a.allow, false, map[string]string{}}, nil
}

const profile = `[Interface]
PrivateKey = AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=
Address = 10.77.0.2/32
[Peer]
PublicKey = AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE=
Endpoint = 198.51.100.1:51820
AllowedIPs = 0.0.0.0/0
`

func TestDBusAuthorizationAndProfileIsolation(t *testing.T) {
	if os.Getenv("AWGDESKTOP_TEST_DBUS") != "1" || os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
		t.Skip("run under dbus-run-session for transport and authorization tests")
	}
	authConn, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	defer authConn.Close()
	auth := &authority{allow: true}
	if err = authConn.Export(auth, "/org/freedesktop/PolicyKit1/Authority", "org.freedesktop.PolicyKit1.Authority"); err != nil {
		t.Fatal(err)
	}
	if _, err = authConn.RequestName("org.freedesktop.PolicyKit1", dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	runner := &testRunner{}
	dir := t.TempDir()
	s := &Service{Conn: conn, Engine: &engine.Engine{Runner: runner, Runtime: filepath.Join(dir, "run")}, Data: filepath.Join(dir, "data")}
	if err = s.Initialize(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err = s.Export(); err != nil {
		t.Fatal(err)
	}
	client, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	obj := client.Object(BusName, ObjectPath)
	var id string
	if err = obj.Call(Interface+".SaveProfile", 0, "", "Test", profile).Store(&id); err != nil {
		t.Fatal(err)
	}
	if !validID.MatchString(id) {
		t.Fatal(id)
	}
	auth.mu.Lock()
	if auth.last.Kind != "system-bus-name" || !strings.HasPrefix(auth.last.Details["name"].Value().(string), ":") {
		t.Fatal("authorization is not bound to unique sender")
	}
	auth.mu.Unlock()
	var raw string
	if err = obj.Call(Interface+".ReadProfile", 0, id).Store(&raw); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(raw, "PrivateKey") {
		t.Fatal("missing private config")
	}
	if err = obj.Call(Interface+".GetState", 0).Store(&raw); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(raw, "PrivateKey") {
		t.Fatal("private key exposed in public status")
	}
	var state Snapshot
	if err = json.Unmarshal([]byte(raw), &state); err != nil {
		t.Fatal(err)
	}
	if len(state.Profiles) != 1 {
		t.Fatal(raw)
	}
	otherID := strings.Repeat("a", 32)
	if err = engine.AtomicJSON(filepath.Join(s.Data, "profiles", otherID+".json"), Profile{otherID, "Other", uint32(os.Getuid() + 1), profile}); err != nil {
		t.Fatal(err)
	}
	if err = obj.Call(Interface+".ReadProfile", 0, otherID).Err; err == nil {
		t.Fatal("read another user's profile")
	}
	if err = obj.Call(Interface+".ReadProfile", 0, "../../settings").Err; err == nil {
		t.Fatal("accepted path traversal")
	}
	if err = obj.Call(Interface+".SetKillSwitch", 0, true).Err; err != nil {
		t.Fatal(err)
	}
	if err = obj.Call(Interface+".Disconnect", 0).Err; err != nil {
		t.Fatal(err)
	}
	runner.mu.Lock()
	if !runner.fw {
		t.Fatal("disconnect removed kill switch")
	}
	runner.mu.Unlock()
	if err = obj.Call(Interface+".SetKillSwitch", 0, false).Err; err != nil {
		t.Fatal(err)
	}
	auth.mu.Lock()
	auth.allow = false
	auth.mu.Unlock()
	if err = obj.Call(Interface+".DeleteProfile", 0, id).Err; err == nil {
		t.Fatal("unauthorized mutation succeeded")
	}
	if _, err = os.Stat(filepath.Join(s.Data, "profiles", id+".json")); err != nil {
		t.Fatal("unauthorized call deleted profile")
	}
}
