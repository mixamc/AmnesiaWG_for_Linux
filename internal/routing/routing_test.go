package routing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"testing"

	"awgdesktop/internal/engine"
)

const firstID = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
const secondID = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

func TestResetModePreservesOtherModes(t *testing.T) {
	p := DefaultPolicy()
	p.Mode = "whitelist"
	p.Enabled = true
	p.Rules = []Rule{{ID: firstID, Kind: "ip", Value: "192.0.2.1/32", Target: "vpn", Enabled: true}}
	if err := p.ResetMode("exceptions"); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var restored Policy
	if err := json.Unmarshal(data, &restored); err != nil {
		t.Fatal(err)
	}
	restored.SeparateModes()
	if restored.ModeProfiles == nil || len(restored.ModeProfiles) != 0 {
		t.Fatal("the empty archive was mistaken for a legacy policy")
	}
	if restored.Mode != "whitelist" || !restored.Enabled || len(restored.Rules) != 1 {
		t.Fatal("removing an inactive mode changed the current mode")
	}
	restored.ModeProfiles["adaptive"] = modeDefaults("adaptive").modeSettings()
	if err := restored.ResetMode("whitelist"); err != nil {
		t.Fatal(err)
	}
	if restored.Mode != "whitelist" || restored.Enabled || len(restored.Rules) != 0 {
		t.Fatal("the current mode was not reset to its defaults")
	}
	if len(restored.ModeProfiles) != 1 || restored.ModeProfiles["adaptive"].Adaptive == nil {
		t.Fatal("resetting the current mode changed an inactive mode")
	}
	if err := restored.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestScopeCopiesAreIndependent(t *testing.T) {
	s := DefaultStore()
	s.Global.Enabled = true
	s.Global.Mode = "whitelist"
	s.Global.Rules = []Rule{{ID: firstID, Enabled: true, Kind: "application", Value: "/usr/bin/firefox", Target: "vpn", Arguments: []string{"--private-window"}}}
	if err := s.SetScope("profile", []string{firstID, secondID}); err != nil {
		t.Fatal(err)
	}
	p := s.Profiles[firstID]
	p.Rules[0].Target = "wlan0"
	p.Rules[0].Arguments[0] = "--new-window"
	s.Profiles[firstID] = p
	if s.Profiles[secondID].Rules[0].Target != "vpn" || s.Global.Rules[0].Arguments[0] != "--private-window" {
		t.Fatal("profile changes leaked into other copies")
	}
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
}
func TestValidation(t *testing.T) {
	for _, rule := range []Rule{{ID: firstID, Kind: "ip", Value: "1.2.3.4; flush ruleset", Target: "vpn"}, {ID: firstID, Kind: "domain", Value: "https://example.com/x", Target: "vpn"}, {ID: firstID, Kind: "domain", Value: "*.example.com", Target: "vpn"}, {ID: firstID, Kind: "application", Value: "firefox", Target: "vpn"}, {ID: firstID, Kind: "ip", Value: "1.2.3.4", Target: "eth0\";drop"}} {
		p := DefaultPolicy()
		p.Rules = []Rule{rule}
		if p.Validate() == nil {
			t.Fatalf("accepted invalid rule: %#v", rule)
		}
	}
	p := DefaultPolicy()
	p.Rules = []Rule{{ID: firstID, Kind: "ip", Value: "192.0.2.45/24", Target: "vpn"}}
	if err := p.Validate(); err != nil || p.Rules[0].Value != "192.0.2.0/24" {
		t.Fatal("CIDR normalization failed", err)
	}
}
func TestInactiveModesValidateButDoNotAffectEffectivePolicy(t *testing.T) {
	s := DefaultStore()
	s.Global.Enabled = true
	s.Global.ModeProfiles = map[string]ModeProfile{
		"whitelist": {Enabled: true, DirectInterface: "ppp0",
			Rules: []Rule{{ID: firstID, Kind: "ip", Enabled: true, Value: "192.0.2.5", Target: "vpn"}}},
	}
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	if got := s.Global.ModeProfiles["whitelist"].Rules[0].Value; got != "192.0.2.5/32" {
		t.Fatal("inactive rules weren't normalized", got)
	}
	if active := s.Policy(""); len(active.Rules) != 0 || active.ModeProfiles != nil {
		t.Fatal("inactive modes leaked into active routing", active)
	}
	s.Global.ModeProfiles["adaptive"] = ModeProfile{DirectInterface: "auto"}
	if err := s.Validate(); err == nil {
		t.Fatal("invalid inactive settings accepted")
	}
}

type recordingRunner struct {
	nft  []string
	fail bool
}

func (r *recordingRunner) Run(_ context.Context, name string, args []string, input string) (string, error) {
	if name == "nft" {
		if r.fail {
			return "", errors.New("nft failed")
		}
		r.nft = append(r.nft, input)
		return "", nil
	}
	return "[]", nil
}
func (r *recordingRunner) Start(string, []string) (engine.Process, error) {
	return nil, errors.New("unused")
}
func TestRulesAndRefresh(t *testing.T) {
	ctx := context.Background()
	runner := &recordingRunner{}
	manager := Manager{Runner: runner, Lookup: func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("203.0.113.1")}, nil
	}}
	p := DefaultPolicy()
	p.Enabled = true
	p.Rules = []Rule{{ID: firstID, Enabled: true, Kind: "domain", Value: "example.com", Target: "vpn"}}
	if err := manager.Resolve(ctx, p, true); err != nil {
		t.Fatal(err)
	}
	if err := manager.Apply(ctx, p, true, firstID, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(runner.nft[0], "ip daddr 203.0.113.1") {
		t.Fatal("first domain resolution was lost")
	}
	if err := manager.Apply(ctx, p, true, firstID, nil); err != nil {
		t.Fatal(err)
	}
	if len(runner.nft) != 1 {
		t.Fatal("identical state was reapplied")
	}
	manager.Lookup = func(context.Context, string) ([]netip.Addr, error) { return nil, errors.New("DNS unavailable") }
	if err := manager.Resolve(ctx, p, true); err != nil || len(manager.Cache["example.com"]) != 1 {
		t.Fatal("cached addresses must survive DNS refresh failure")
	}
	runner.fail = true
	manager.ForceRefresh()
	if err := manager.Apply(ctx, p, true, firstID, nil); err == nil {
		t.Fatal("nft failure ignored")
	}
}
func TestRulePriorityAndMarkIsolation(t *testing.T) {
	m := Manager{Runner: &recordingRunner{}, Cache: map[string][]netip.Addr{"example.com": {netip.MustParseAddr("203.0.113.1")}}}
	p := DefaultPolicy()
	p.Enabled = true
	p.Rules = []Rule{{ID: firstID, Enabled: true, Kind: "domain", Value: "example.com", Target: "vpn"}, {ID: secondID, Enabled: true, Kind: "ip", Value: "203.0.113.0/24", Target: "eth0"}}
	rules, _, err := m.Rules(context.Background(), p, true, firstID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Index(rules, "meta mark 47321 return") > strings.Index(rules, "ip daddr 203.0.113.0/24") {
		t.Fatal("engine endpoint mark must bypass policy")
	}
	if strings.Index(rules, "ip daddr 203.0.113.0/24") > strings.Index(rules, "ip daddr 203.0.113.1") {
		t.Fatal("IP rules must precede domain resolutions")
	}
	if !strings.Contains(rules, "priority -160") || !strings.Contains(rules, "masquerade") || !strings.Contains(rules, "ct mark set meta mark") {
		t.Fatal("missing reroute, source NAT or reply mark handling")
	}
}
func TestRealPolicyNamespace(t *testing.T) {
	if os.Getenv("AWGDESKTOP_ROUTING_NETNS") != "yes" {
		t.Skip("requires its own user/network namespace")
	}
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("ip", args...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("ip %v: %s %v", args, out, err)
		}
	}
	run("link", "set", "lo", "up")
	run("link", "add", "wan0", "type", "dummy")
	run("address", "add", "192.0.2.2/24", "dev", "wan0")
	run("link", "set", "wan0", "up")
	run("route", "add", "default", "via", "192.0.2.1", "dev", "wan0")
	run("link", "add", "awgd0", "type", "dummy")
	run("address", "add", "10.77.0.2/32", "dev", "awgd0")
	run("link", "set", "awgd0", "up")
	m := Manager{Runner: engine.ExecRunner{}, Runtime: t.TempDir()}
	p := DefaultPolicy()
	p.Enabled = true
	p.Rules = []Rule{{ID: firstID, Enabled: true, Kind: "ip", Value: "203.0.113.1/32", Target: "wan0"}, {ID: secondID, Enabled: true, Kind: "ip", Value: "198.51.100.1/32", Target: "vpn"}}
	if err := m.Apply(context.Background(), p, true, firstID, nil); err != nil {
		t.Fatal(err)
	}
	m.DNSCapture = []netip.Addr{netip.MustParseAddr("192.0.2.53"), netip.MustParseAddr("127.0.0.53"), netip.IPv6Loopback()}
	m.DNSIPv6 = true
	if err := m.Apply(context.Background(), p, true, firstID, nil); err != nil {
		t.Fatal("DNS interception rules:", err)
	}
	for _, item := range []struct{ target, device string }{{"wan0", "wan0"}, {"vpn", "awgd0"}} {
		output, err := exec.Command("ip", "route", "get", "203.0.113.1", "mark", fmt.Sprint(m.PacketMark(item.target))).CombinedOutput()
		if err != nil || !strings.Contains(string(output), "dev "+item.device) {
			t.Fatalf("wrong route: %s %v", output, err)
		}
	}
	if err := m.Apply(context.Background(), p, false, "", nil); err != nil {
		t.Fatal(err)
	}
}

func TestUsableInterface(t *testing.T) {
	ip := func(addr string) net.Addr { return &net.IPNet{IP: net.ParseIP(addr), Mask: net.CIDRMask(64, 128)} }
	lan := []net.Addr{&net.IPNet{IP: net.IPv4(192, 168, 1, 2), Mask: net.CIDRMask(24, 32)}}
	if UsableInterface(net.FlagUp, nil) || UsableInterface(0, lan) ||
		UsableInterface(net.FlagUp, []net.Addr{ip("fe80::1"), ip("::1")}) ||
		!UsableInterface(net.FlagUp, lan) || !UsableInterface(net.FlagUp, []net.Addr{ip("fd00::1")}) {
		t.Fatal("incorrect interface availability")
	}
}
