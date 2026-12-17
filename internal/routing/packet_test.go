package routing

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"awgdesktop/internal/engine"
	"github.com/miekg/dns"
)

func testIP(t *testing.T, args ...string) {
	t.Helper()
	if output, err := exec.Command("ip", args...).CombinedOutput(); err != nil {
		t.Fatalf("ip %v: %s %v", args, output, err)
	}
}
func TestPolicyPeer(t *testing.T) {
	if os.Getenv("AWG_ROUTE_PEER") != "yes" {
		t.Skip("network namespace peer")
	}
	ready := os.Getenv("AWG_ROUTE_READY")
	if err := os.WriteFile(ready+".waiting", []byte("ok"), 0600); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(4 * time.Second); ; {
		_, one := net.InterfaceByName("peer0")
		_, two := net.InterfaceByName("peer1")
		if one == nil && two == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("veth interfaces not delivered")
		}
		time.Sleep(10 * time.Millisecond)
	}
	testIP(t, "link", "set", "lo", "up")
	testIP(t, "address", "add", "192.0.2.1/24", "dev", "peer0")
	testIP(t, "link", "set", "peer0", "up")
	testIP(t, "address", "add", "10.77.0.1/24", "dev", "peer1")
	testIP(t, "link", "set", "peer1", "up")
	for _, address := range []string{"203.0.113.10/32", "198.51.100.10/32"} {
		testIP(t, "address", "add", address, "dev", "lo")
	}
	for _, address := range []string{"203.0.113.10:63111", "198.51.100.10:63111"} {
		conn, err := net.ListenPacket("udp4", address)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		go func() {
			buffer := make([]byte, 64)
			for {
				_, source, err := conn.ReadFrom(buffer)
				if err != nil {
					return
				}
				_, _ = conn.WriteTo([]byte(source.String()), source)
			}
		}()
	}
	handler := dns.HandlerFunc(func(writer dns.ResponseWriter, request *dns.Msg) {
		reply := new(dns.Msg)
		reply.SetReply(request)
		if strings.HasPrefix(request.Question[0].Name, "truncated.") {
			if _, udp := writer.RemoteAddr().(*net.UDPAddr); udp {
				reply.Truncated = true
				_ = writer.WriteMsg(reply)
				return
			}
		}
		address := "198.51.100.10"
		if DomainMatches(strings.TrimSuffix(request.Question[0].Name, "."), "only.example") {
			address = "203.0.113.10"
		}
		if DomainMatches(strings.TrimSuffix(request.Question[0].Name, "."), "direct.example") {
			address = "198.18.44.9"
			if strings.HasPrefix(writer.RemoteAddr().String(), "192.0.2.2:") {
				address = "198.51.100.10"
			}
		}
		if request.Question[0].Qtype == dns.TypeA {
			reply.Answer = []dns.RR{&dns.A{Hdr: dns.RR_Header{Name: request.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 60}, A: net.ParseIP(address)}}
		}
		_ = writer.WriteMsg(reply)
	})
	udp, err := net.ListenPacket("udp4", "10.77.0.1:53")
	if err != nil {
		t.Fatal(err)
	}
	tcp, err := net.Listen("tcp4", "10.77.0.1:53")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = (&dns.Server{PacketConn: udp, Net: "udp", Handler: handler}).ActivateAndServe() }()
	go func() { _ = (&dns.Server{Listener: tcp, Net: "tcp", Handler: handler}).ActivateAndServe() }()
	if err = os.WriteFile(ready, []byte("ready"), 0600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Second)
}
func TestRealPacketRouting(t *testing.T) {
	if os.Getenv("AWGDESKTOP_ROUTING_NETNS") != "yes" {
		t.Skip("requires an isolated network namespace")
	}
	temporary := t.TempDir()
	ready := filepath.Join(temporary, "peer-ready")
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	log, err := os.Create(filepath.Join(temporary, "peer.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	peer := exec.Command("unshare", "--net", binary, "-test.run=^TestPolicyPeer$", "-test.v")
	peer.Env = append(os.Environ(), "AWG_ROUTE_PEER=yes", "AWG_ROUTE_READY="+ready)
	peer.Stdout = log
	peer.Stderr = log
	if err = peer.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = peer.Process.Kill(); _ = peer.Wait() })
	wait := func(path string) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); ; {
			if _, e := os.Stat(path); e == nil {
				return
			}
			if time.Now().After(deadline) {
				data, _ := os.ReadFile(log.Name())
				t.Fatalf("peer not ready: %s", data)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	wait(ready + ".waiting")
	testIP(t, "link", "set", "lo", "up")
	testIP(t, "link", "add", "wan0", "type", "veth", "peer", "name", "peer0")
	testIP(t, "link", "set", "peer0", "netns", fmt.Sprint(peer.Process.Pid))
	testIP(t, "link", "add", "awgd0", "type", "veth", "peer", "name", "peer1")
	testIP(t, "link", "set", "peer1", "netns", fmt.Sprint(peer.Process.Pid))
	testIP(t, "address", "add", "192.0.2.2/24", "dev", "wan0")
	testIP(t, "link", "set", "wan0", "up")
	testIP(t, "address", "add", "10.77.0.2/24", "dev", "awgd0")
	testIP(t, "link", "set", "awgd0", "up")
	testIP(t, "route", "add", "default", "via", "192.0.2.1", "dev", "wan0")
	testIP(t, "route", "add", "default", "dev", "awgd0", "table", "47321")
	testIP(t, "rule", "add", "priority", "10321", "lookup", "main", "suppress_prefixlength", "0")
	testIP(t, "rule", "add", "priority", "10322", "not", "fwmark", "47321", "lookup", "47321")
	wait(ready)
	for _, setting := range []string{"net.ipv4.conf.all.src_valid_mark=1", "net.ipv4.conf.all.rp_filter=1"} {
		if out, e := exec.Command("sysctl", "-qw", setting).CombinedOutput(); e != nil {
			t.Fatalf("sysctl: %s %v", out, e)
		}
	}
	probe := func(address string) (string, error) {
		connection, e := net.DialTimeout("udp4", address+":63111", time.Second)
		if e != nil {
			return "", e
		}
		defer connection.Close()
		_ = connection.SetDeadline(time.Now().Add(500 * time.Millisecond))
		if _, e = connection.Write([]byte("probe")); e != nil {
			return "", e
		}
		buffer := make([]byte, 100)
		n, e := connection.Read(buffer)
		return string(buffer[:n]), e
	}
	expect := func(address, prefix string) {
		t.Helper()
		out, e := probe(address)
		if e != nil || !strings.HasPrefix(out, prefix) {
			t.Fatalf("probe %s: %q, %v; wanted %s", address, out, e, prefix)
		}
	}
	expect("203.0.113.10", "10.77.0.2:")
	manager := Manager{Runner: engine.ExecRunner{}, Runtime: temporary}
	policy := DefaultPolicy()
	policy.Enabled = true
	policy.Rules = []Rule{{ID: firstID, Enabled: true, Kind: "ip", Value: "203.0.113.10/32", Target: "wan0"}}
	apply := func() {
		t.Helper()
		if e := manager.Apply(context.Background(), policy, true, firstID, nil); e != nil {
			t.Fatal(e)
		}
	}
	apply()
	expect("203.0.113.10", "192.0.2.2:")
	firewall := engine.Engine{Runner: engine.ExecRunner{}}
	for _, r := range manager.Bypass {
		firewall.RouteBypass = append(firewall.RouteBypass, engine.RouteBypass{Mark: r.Mark, Interface: r.Interface})
	}
	if e := firewall.ApplyFirewall(context.Background(), true, nil); e != nil {
		t.Fatal(e)
	}
	expect("203.0.113.10", "192.0.2.2:")
	firewall.RouteBypass = nil
	if e := firewall.ApplyFirewall(context.Background(), true, nil); e != nil {
		t.Fatal(e)
	}
	if out, e := probe("203.0.113.10"); e == nil {
		t.Fatalf("strict kill switch allowed direct traffic: %s", out)
	}
	if e := firewall.ApplyFirewall(context.Background(), false, nil); e != nil {
		t.Fatal(e)
	}
	policy.Mode = "whitelist"
	policy.DirectInterface = "wan0"
	policy.Rules = []Rule{{ID: firstID, Enabled: true, Kind: "domain", Value: "only.example", Target: "vpn"}}
	dnsServer := netip.MustParseAddr("10.77.0.1")
	policy.Rules = append(policy.Rules, Rule{ID: secondID, Enabled: true, Kind: "domain", Value: "direct.example", Target: "wan0"})
	var denyProxy atomic.Bool
	var deniedQueries atomic.Int32
	// Deliberately use the same DNS address for both paths. The peer
	// returns a synthetic VPN-only address unless the packet arrives via WAN.
	testState := DNSState{Connected: true, Servers: []netip.Addr{dnsServer}, Domains: policy.Rules, Direct: map[string]DNSRoute{}}
	proxy := &DNSProxy{Snapshot: func() (DNSState, error) {
		if denyProxy.Load() {
			deniedQueries.Add(1)
			return DNSState{}, errors.New("service mutex held during VPN connect")
		}
		return testState, nil
	}, Observe: func(_ DNSState, name string, addresses []DNSAddress) error {
		if e := manager.ObserveDNS(policy, name, addresses); e != nil {
			return e
		}
		return manager.Apply(context.Background(), policy, true, firstID, []netip.Addr{dnsServer})
	}}
	if e := proxy.Start(); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		for _, server := range proxy.servers {
			_ = server.Shutdown()
		}
	})
	manager.DNSCapture = []netip.Addr{dnsServer}
	manager.DNSIPv6 = proxy.IPv6
	if e := manager.Apply(context.Background(), policy, true, firstID, []netip.Addr{dnsServer}); e != nil {
		t.Fatal(e)
	}
	testState.Direct["wan0"] = DNSRoute{Servers: []netip.Addr{dnsServer}, Device: "wan0", Mark: manager.PacketMarks["wan0"]}
	firewall.RouteBypass = []engine.RouteBypass{{Mark: manager.PacketMarks["wan0"], Interface: "wan0"}}
	if e := firewall.ApplyFirewall(context.Background(), true, nil); e != nil {
		t.Fatal(e)
	}
	ips, e := testState.Lookup(context.Background(), "direct.example")
	if e != nil || len(ips) != 1 || ips[0].String() != "198.51.100.10" {
		t.Fatal("direct prefetch used wrong resolver", ips, e)
	}
	queryDirect := func(name, want string) {
		t.Helper()
		req := new(dns.Msg)
		req.SetQuestion(name, dns.TypeA)
		resp, _, err := (&dns.Client{Timeout: 3 * time.Second}).Exchange(req, "10.77.0.1:53")
		if err != nil || resp == nil || len(DNSAddresses(resp)) != 1 || DNSAddresses(resp)[0].IP.String() != want {
			t.Fatalf("DNS %s: %v %v want %s", name, resp, err, want)
		}
	}
	queryDirect("truncated.direct.example.", "198.51.100.10")
	expect("198.51.100.10", "192.0.2.2:")
	if e := firewall.ApplyFirewall(context.Background(), false, nil); e != nil {
		t.Fatal(e)
	}
	expect("203.0.113.10", "192.0.2.2:")
	for _, test := range []struct{ name, network, address, prefix string }{{"www.only.example.", "udp", "203.0.113.10", "10.77.0.2:"}, {"truncated.only.example.", "tcp", "203.0.113.10", "10.77.0.2:"}, {"outside.example.", "udp", "198.51.100.10", "192.0.2.2:"}} {
		request := new(dns.Msg)
		request.SetQuestion(test.name, dns.TypeA)
		response, _, e := (&dns.Client{Net: test.network, Timeout: 3 * time.Second}).Exchange(request, "10.77.0.1:53")
		if e != nil || response == nil || response.Rcode != dns.RcodeSuccess {
			t.Fatalf("DNS %s: %v %v", test.name, response, e)
		}
		expect(test.address, test.prefix)
	}
	// During Connect the DNS proxy cannot acquire the service mutex. Bootstrap
	// lookup must reach the real resolver without entering that proxy, regardless
	// of the enabled policy and its DNS capture rules.
	denyProxy.Store(true)
	resolver := engine.EndpointResolver()
	dial := resolver.Dial
	resolver.Dial = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return dial(ctx, network, "10.77.0.1:53")
	}
	lookupContext, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	addresses, lookupErr := resolver.LookupNetIP(lookupContext, "ip4", "endpoint.example")
	cancel()
	if lookupErr != nil || len(addresses) != 1 || addresses[0].String() != "198.51.100.10" || deniedQueries.Load() != 0 {
		t.Fatalf("endpoint DNS re-entered routing proxy: %v %v queries=%d", addresses, lookupErr, deniedQueries.Load())
	}
	plain := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, "10.77.0.1:53")
	}}
	lookupContext, cancel = context.WithTimeout(context.Background(), 500*time.Millisecond)
	_, lookupErr = plain.LookupNetIP(lookupContext, "ip4", "endpoint.example")
	cancel()
	if lookupErr == nil || deniedQueries.Load() == 0 {
		t.Fatal("regression setup did not intercept ordinary endpoint DNS")
	}
	denyProxy.Store(false)
	data, e := os.ReadFile("/proc/self/cgroup")
	if e != nil {
		t.Fatal(e)
	}
	group := ""
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "0::/") {
			group = strings.TrimPrefix(line, "0::/")
		}
	}
	if group != "" {
		denyProxy.Store(true)
		manager.Bindings = []Binding{{UID: uint32(os.Getuid()), Group: group, Profile: "global", Rule: firstID, Target: "wan0"}}
		apply()
		expect("203.0.113.10", "192.0.2.2:")
		queryDirect("direct.example.", "198.51.100.10")
		manager.Bindings[0].Target = "vpn"
		apply()
		expect("203.0.113.10", "10.77.0.2:")
		queryDirect("direct.example.", "198.18.44.9")
		if e = manager.Apply(context.Background(), policy, false, "", nil); e != nil {
			t.Fatal(e)
		}
		if out, e := probe("203.0.113.10"); e == nil {
			t.Fatalf("managed VPN traffic escaped after disconnect: %s", out)
		}
	} else {
		t.Log("root cgroup: per-scope packet match not exercised")
	}
	if err = manager.Reset(context.Background()); err != nil {
		t.Fatal("routing recovery:", err)
	}
	expect("203.0.113.10", "10.77.0.2:")
}
