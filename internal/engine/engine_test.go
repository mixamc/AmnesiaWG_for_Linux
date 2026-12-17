package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"awgdesktop/internal/config"
)

const clientConfig = `[Interface]
PrivateKey = AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=
Address = 10.77.0.2/32, fd00:77::2/128
[Peer]
PublicKey = AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE=
Endpoint = 198.51.100.1:51820
AllowedIPs = 0.0.0.0/0, ::/0
`

type fakeProcess struct{ r *fakeRunner }

func (p fakeProcess) Stop() error { p.r.link = false; return nil }

type fakeRunner struct {
	link, firewall, mangle bool
	rules                  map[string]map[int]bool
	routes                 map[string]bool
	mark                   string
	dns                    bool
	steps, fail            int
	calls                  []string
}

func newFake() *fakeRunner {
	return &fakeRunner{rules: map[string]map[int]bool{"-4": {}, "-6": {}}, routes: map[string]bool{}, mark: "0"}
}
func (r *fakeRunner) Start(_ string, _ []string) (Process, error) {
	r.steps++
	if r.steps == r.fail {
		return nil, errors.New("injected start failure")
	}
	r.link = true
	return fakeProcess{r}, nil
}
func (r *fakeRunner) Run(_ context.Context, name string, a []string, input string) (string, error) {
	r.calls = append(r.calls, name+" "+strings.Join(a, " "))
	// Mutations fail once; rollback operations then have a working environment.
	mutating := name == "nft" && (len(a) > 0 && (a[0] == "-f" || a[0] == "delete")) || name == "ip" && (strings.Contains(strings.Join(a, " "), " add ") || strings.Contains(strings.Join(a, " "), "link set")) || name == "awg" && a[0] == "setconf" || name == "sysctl" && a[0] == "-q" || name == "resolvconf" && a[0] == "-a" || name == "resolvectl" && a[0] != "status" && a[0] != "revert"
	if mutating {
		r.steps++
		if r.steps == r.fail {
			return "", fmt.Errorf("injected failure at %s", name)
		}
	}
	if name == "nft" {
		joined := strings.Join(a, " ")
		switch {
		case strings.HasPrefix(joined, "-j list"):
			entries := []any{}
			if r.firewall {
				entries = append(entries, map[string]any{"table": map[string]string{"family": "inet", "name": "awgdesktop"}})
			}
			b, _ := json.Marshal(map[string]any{"nftables": entries})
			return string(b), nil
		case a[0] == "-f":
			if strings.Contains(input, "add table inet awgdesktop_route") {
				r.mangle = true
			} else {
				r.firewall = true
			}
			return "", nil
		case a[0] == "delete":
			if a[len(a)-1] == "awgdesktop_route" {
				r.mangle = false
			} else {
				r.firewall = false
			}
			return "", nil
		case a[0] == "list":
			if a[len(a)-1] == "awgdesktop_route" && r.mangle {
				return "", nil
			}
			return "", errors.New("missing table")
		}
	}
	if name == "sysctl" {
		if a[0] == "-n" {
			return r.mark + "\n", nil
		}
		r.mark = strings.SplitN(a[2], "=", 2)[1]
		return "", nil
	}
	if name == "resolvconf" || name == "resolvectl" {
		switch a[0] {
		case "-a", "dns":
			r.dns = true
		case "-d", "revert":
			r.dns = false
		}
		return "", nil
	}
	if name == "awg" {
		if !r.link {
			return "", errors.New("not running")
		}
		return "public-key\n", nil
	}
	if name == "ip" {
		if a[0] == "link" {
			switch a[1] {
			case "show":
				if !r.link {
					return "", errors.New("missing")
				}
			case "delete":
				r.link = false
			}
			return "", nil
		}
		f := a[0]
		if len(a) > 1 && a[1] == "-j" {
			if a[2] == "rule" {
				list := []map[string]any{}
				for p := range r.rules[f] {
					row := map[string]any{"priority": p}
					if p == 10321 {
						row["table"] = "main"
						row["suppress_prefixlen"] = 0
					}
					if p == 10322 {
						row["table"] = 47321
						row["fwmark"] = "0xb8d9"
						row["not"] = nil
					}
					list = append(list, row)
				}
				b, _ := json.Marshal(list)
				return string(b), nil
			}
			if r.routes[f] {
				return `[{"dst":"default","table":47321}]`, nil
			}
			return "[]", nil
		}
		if len(a) > 2 && a[1] == "rule" {
			p, _ := strconv.Atoi(a[4])
			if a[2] == "add" {
				r.rules[f][p] = true
			} else {
				delete(r.rules[f], p)
			}
		}
		if len(a) > 2 && a[1] == "route" {
			r.routes[f] = a[2] == "add"
		}
		return "", nil
	}
	return "", nil
}
func parsed(t *testing.T) *config.Config {
	t.Helper()
	c, err := config.Parse(clientConfig)
	if err != nil {
		t.Fatal(err)
	}
	return c
}
func assertClean(t *testing.T, r *fakeRunner) {
	t.Helper()
	if r.link || r.mangle || r.dns || len(r.rules["-4"]) > 0 || len(r.rules["-6"]) > 0 || r.routes["-4"] || r.routes["-6"] || r.mark != "0" {
		t.Fatalf("network resources leaked: %+v", r)
	}
}
func TestDNSRollback(t *testing.T) {
	c := parsed(t)
	c.DNS = []netip.Addr{netip.MustParseAddr("1.1.1.1")}
	c.Domains = []string{"vpn.example"}
	remotes := []Remote{{netip.MustParseAddr("198.51.100.1"), 51820}}
	base := newFake()
	e := &Engine{Runner: base, Runtime: t.TempDir()}
	if err := e.Up(context.Background(), c, remotes); err != nil {
		t.Fatal(err)
	}
	if !base.dns {
		t.Fatal("DNS was not configured")
	}
	count := base.steps
	if err := e.Down(context.Background()); err != nil {
		t.Fatal(err)
	}
	assertClean(t, base)
	for n := 1; n <= count; n++ {
		t.Run(strconv.Itoa(n), func(t *testing.T) {
			r := newFake()
			r.fail = n
			e := &Engine{Runner: r, Runtime: t.TempDir()}
			if err := e.Up(context.Background(), c, remotes); err == nil {
				t.Fatal("injected DNS-path failure was ignored")
			}
			assertClean(t, r)
		})
	}
}
func TestUpDownKeepsKillSwitch(t *testing.T) {
	r := newFake()
	e := &Engine{Runner: r, Runtime: t.TempDir()}
	ctx := context.Background()
	remotes := []Remote{{netip.MustParseAddr("198.51.100.1"), 51820}}
	if err := e.ApplyFirewall(ctx, true, remotes); err != nil {
		t.Fatal(err)
	}
	if err := e.Up(ctx, parsed(t), remotes); err != nil {
		t.Fatal(err)
	}
	if !r.link || !r.mangle || !r.firewall || len(r.rules["-6"]) != 2 {
		t.Fatalf("bad connection: %+v", r)
	}
	if err := e.Down(ctx); err != nil {
		t.Fatal(err)
	}
	assertClean(t, r)
	if !r.firewall {
		t.Fatal("disconnect disabled the kill switch")
	}
	if err := e.ApplyFirewall(ctx, false, nil); err != nil {
		t.Fatal(err)
	}
	if r.firewall {
		t.Fatal("kill switch was not disabled")
	}
}
func TestRollbackAtEveryMutation(t *testing.T) {
	// First determine all successful up mutation points. Then fail each one.
	base := newFake()
	e := &Engine{Runner: base, Runtime: t.TempDir()}
	remotes := []Remote{{netip.MustParseAddr("198.51.100.1"), 51820}}
	if err := e.Up(context.Background(), parsed(t), remotes); err != nil {
		t.Fatal(err)
	}
	count := base.steps
	_ = e.Down(context.Background())
	for n := 1; n <= count; n++ {
		t.Run(strconv.Itoa(n), func(t *testing.T) {
			r := newFake()
			r.fail = n
			r.firewall = true
			e := &Engine{Runner: r, Runtime: t.TempDir()}
			if err := e.Up(context.Background(), parsed(t), remotes); err == nil {
				t.Fatal("injected failure did not fail connection")
			}
			assertClean(t, r)
			if !r.firewall {
				t.Fatal("rollback opened ordinary traffic")
			}
		})
	}
}
func TestCrashRecovery(t *testing.T) {
	r := newFake()
	dir := t.TempDir()
	e := &Engine{Runner: r, Runtime: dir}
	remotes := []Remote{{netip.MustParseAddr("198.51.100.1"), 51820}}
	if err := e.Up(context.Background(), parsed(t), remotes); err != nil {
		t.Fatal(err)
	}
	r.link = false // foreground engine died with the previous daemon
	restarted := &Engine{Runner: r, Runtime: dir}
	if err := restarted.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	assertClean(t, r)
}
func TestReservedResourcesAreNotTouched(t *testing.T) {
	for _, kind := range []string{"link", "rules", "routes"} {
		t.Run(kind, func(t *testing.T) {
			r := newFake()
			switch kind {
			case "link":
				r.link = true
			case "rules":
				r.rules["-4"][10321] = true
			case "routes":
				r.routes["-4"] = true
			}
			e := &Engine{Runner: r, Runtime: t.TempDir()}
			if err := e.Up(context.Background(), parsed(t), []Remote{{netip.MustParseAddr("198.51.100.1"), 51820}}); err == nil {
				t.Fatal("accepted conflicting resources")
			}
			for _, call := range r.calls {
				if strings.Contains(call, "delete") || strings.Contains(call, "flush") {
					t.Fatalf("touched foreign resource: %s", call)
				}
			}
		})
	}
}
func TestFirewallNoGeneralBypass(t *testing.T) {
	rules := FirewallRules([]Remote{{netip.MustParseAddr("198.51.100.1"), 51820}, {netip.MustParseAddr("2001:db8::1"), 1234}})
	for _, want := range []string{"table inet awgdesktop", "hook output", "hook forward", "policy drop", "meta skuid 0 meta mark 47321 ip daddr 198.51.100.1 udp dport 51820", "ip6 daddr 2001:db8::1 udp dport 1234"} {
		if !strings.Contains(rules, want) {
			t.Fatalf("missing %s", want)
		}
	}
	for _, line := range strings.Split(rules, "\n") {
		if strings.Contains(line, "output") && strings.Contains(line, "ct state established") {
			t.Fatal("existing sockets could bypass kill switch")
		}
		if strings.Contains(line, "dport 53") {
			t.Fatal("general DNS exception leaks")
		}
	}
}
func TestLockedResolutionUsesCacheOnly(t *testing.T) {
	c := parsed(t)
	c.Endpoints[0].Host = "does-not-resolve.invalid"
	if _, _, err := Resolve(context.Background(), c, nil, true); err == nil {
		t.Fatal("accepted missing cache")
	}
	remotes, _, err := Resolve(context.Background(), c, map[string]string{"does-not-resolve.invalid": "2001:db8::9"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if remotes[0].IP.String() != "2001:db8::9" {
		t.Fatal(remotes)
	}
}
func TestAtomicStateIsPrivate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	if err := AtomicJSON(path, map[string]string{"key": "private"}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatal(info.Mode())
	}
}

// A second VPN can acquire a released priority while our stale journal still
// exists. A priority alone is not proof that the listed rule belongs to us.
type foreignPriorityRunner struct{ *fakeRunner }

func (r foreignPriorityRunner) Run(ctx context.Context, name string, args []string, input string) (string, error) {
	if name == "ip" && strings.Join(args, " ") == "-4 -j rule show" {
		return `[{"priority":10321,"table":51820,"fwmark":"0xca6c","not":true}]`, nil
	}
	if name == "ip" && len(args) > 2 && args[1] == "rule" && args[2] == "del" {
		return "", errors.New("attempted to delete a foreign rule")
	}
	return r.fakeRunner.Run(ctx, name, args, input)
}
func TestDownIgnoresForeignRuleAtOwnedPriority(t *testing.T) {
	base := newFake()
	e := &Engine{Runner: foreignPriorityRunner{base}, Runtime: t.TempDir()}
	e.journal.Families = []string{"-4"}
	e.journal.Link = true
	if err := e.Down(context.Background()); err != nil {
		t.Fatalf("cleanup depends on another VPN's rule: %v", err)
	}
	if e.journal.Link || len(e.journal.Families) > 0 {
		t.Fatal("stale state not cleared")
	}
	if err := e.Down(context.Background()); err != nil {
		t.Fatal("cleanup is not idempotent", err)
	}
}
