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
	"awgdesktop/internal/routing"
	"github.com/godbus/dbus/v5"
)

type policyRunner struct {
	mu       sync.Mutex
	failOnce bool
}

func (r *policyRunner) Run(_ context.Context, name string, args []string, input string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if name == "nft" {
		if args[0] == "-f" && r.failOnce {
			r.failOnce = false
			return "", errors.New("simulated nft transaction failure")
		}
		if args[0] == "-j" {
			return `{"nftables":[]}`, nil
		}
		return "", nil
	}
	return "[]", nil
}
func (r *policyRunner) Start(string, []string) (engine.Process, error) {
	return nil, errors.New("no real network processes in this test")
}
func TestRoutingDBusAuthorizationOwnershipAndRollback(t *testing.T) {
	if os.Getenv("AWGDESKTOP_TEST_DBUS") != "1" {
		t.Skip("requires an isolated session bus")
	}
	authConn, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	defer authConn.Close()
	auth := &authority{allow: false}
	if err = authConn.Export(auth, "/org/freedesktop/PolicyKit1/Authority", "org.freedesktop.PolicyKit1.Authority"); err != nil {
		t.Fatal(err)
	}
	if _, err = authConn.RequestName("org.freedesktop.PolicyKit1", dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	server, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	runner := &policyRunner{}
	s := Service{Conn: server, Engine: &engine.Engine{Runner: runner, Runtime: t.TempDir()}, Data: t.TempDir()}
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
	object := client.Object(BusName, ObjectPath)
	uid := uint32(os.Getuid())
	store := routing.DefaultStore()
	store.Global.Enabled = true
	ruleID := "cccccccccccccccccccccccccccccccc"
	store.Global.Rules = []routing.Rule{{ID: ruleID, Enabled: true, Kind: "application", Value: "/usr/bin/true", Target: "auto"}}
	document, _ := json.Marshal(store)
	if call := object.Call(Interface+".SaveRouting", 0, string(document)); call.Err == nil {
		t.Fatal("unauthorized save accepted")
	}
	if call := object.Call(Interface+".ResetRoutingMode", 0, "global", "exceptions"); call.Err == nil {
		t.Fatal("unauthorized reset accepted")
	}
	if _, e := os.Stat(s.routingPath(uid)); !os.IsNotExist(e) {
		t.Fatal("denied save wrote settings")
	}
	auth.mu.Lock()
	auth.allow = true
	auth.mu.Unlock()
	if call := object.Call(Interface+".SaveRouting", 0, string(document)); call.Err != nil {
		t.Fatal(call.Err)
	}
	saved, err := s.routingStore(uid)
	if err != nil || !saved.Global.Enabled {
		t.Fatal("settings not saved", err)
	}
	foreign := routing.DefaultStore()
	foreign.Global.Rules = []routing.Rule{{ID: ruleID, Kind: "domain", Value: "private-other.example", Target: "vpn"}}
	if err = engine.AtomicJSON(s.routingPath(uid+1), foreign); err != nil {
		t.Fatal(err)
	}
	if err = engine.AtomicJSON(filepath.Join(s.Data, "profiles", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.json"), Profile{ID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Name: "Foreign profile", UID: uid + 1, Config: profile}); err != nil {
		t.Fatal(err)
	}
	var reply string
	if err = object.Call(Interface+".GetRouting", 0).Store(&reply); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(reply, "private-other.example") || strings.Contains(reply, "Foreign profile") || strings.Contains(reply, "PrivateKey") {
		t.Fatal("another user or private configuration was exposed")
	}
	if err = object.Call(Interface+".GetApplicationRule", 0, "global", ruleID).Store(&reply); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(reply, "/usr/bin/true") {
		t.Fatal("approved application rule missing")
	}
	if _, e := routing.GroupPath(uint32(os.Getpid())); e != nil {
		if call := object.Call(Interface+".PrepareApplication", 0, "global", ruleID); call.Err == nil {
			t.Fatal("unmanaged sender was accepted")
		}
	}
	store.Global.Mode = "whitelist"
	document, _ = json.Marshal(store)
	runner.mu.Lock()
	runner.failOnce = true
	runner.mu.Unlock()
	if call := object.Call(Interface+".SaveRouting", 0, string(document)); call.Err == nil {
		t.Fatal("failed nft transaction accepted")
	}
	restored, err := s.routingStore(uid)
	if err != nil || restored.Global.Mode != "exceptions" {
		t.Fatal("old settings were not restored", err)
	}
	store = restored
	store.Global.ModeProfiles = map[string]routing.ModeProfile{"whitelist": {DirectInterface: "auto"}}
	document, _ = json.Marshal(store)
	if call := object.Call(Interface+".SaveRouting", 0, string(document)); call.Err != nil {
		t.Fatal(call.Err)
	}
	if call := object.Call(Interface+".ResetRoutingMode", 0, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "whitelist"); call.Err == nil {
		t.Fatal("reset accepted for another user's profile")
	}
	runner.mu.Lock()
	runner.failOnce = true
	runner.mu.Unlock()
	if call := object.Call(Interface+".ResetRoutingMode", 0, "global", "whitelist"); call.Err != nil {
		t.Fatal(call.Err)
	}
	runner.mu.Lock()
	untouched := runner.failOnce
	runner.failOnce = false
	runner.mu.Unlock()
	if !untouched {
		t.Fatal("resetting an inactive mode reapplied the firewall")
	}
	saved, err = s.routingStore(uid)
	if err != nil || len(saved.Global.ModeProfiles) != 0 || !saved.Global.Enabled || len(saved.Global.Rules) != 1 {
		t.Fatal("reset did not preserve the current mode", err)
	}
	if call := object.Call(Interface+".ResetRoutingMode", 0, "global", "exceptions"); call.Err != nil {
		t.Fatal(call.Err)
	}
	saved, err = s.routingStore(uid)
	if err != nil || saved.Global.Mode != "exceptions" || saved.Global.Enabled || len(saved.Global.Rules) != 0 {
		t.Fatal("reset did not clear the current mode", err)
	}
}
