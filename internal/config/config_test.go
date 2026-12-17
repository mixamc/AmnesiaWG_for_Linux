package config

import (
	"net/netip"
	"strings"
	"testing"
)

const sample = `[Interface]
PrivateKey = AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=
Address = 10.77.0.2/32, fd00:77::2/128
DNS = 1.1.1.1, 2606:4700:4700::1111, vpn.example
MTU = 1380
Jc = 4
S1 = 32
H1 = 123-456
RandomTrailers = true
[Peer]
PublicKey = AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE=
Endpoint = vpn.example:51820
AllowedIPs = 0.0.0.0/0, ::/0
PersistentKeepalive = 25
`

func TestParseAndResolvePreservesAWG(t *testing.T) {
	c, err := Parse(sample)
	if err != nil {
		t.Fatal(err)
	}
	if c.MTU != 1380 || len(c.Addresses) != 2 || len(c.DNS) != 2 || len(c.Domains) != 1 || len(c.Allowed) != 2 {
		t.Fatalf("bad parse: %+v", c)
	}
	for _, setting := range []string{"Jc = 4", "H1 = 123-456", "RandomTrailers = true"} {
		if !strings.Contains(c.Device, setting) {
			t.Fatal("AWG setting was lost")
		}
	}
	for _, key := range []string{"Address =", "DNS =", "MTU ="} {
		if strings.Contains(c.Device, key) {
			t.Fatalf("userspace setting not stripped: %s", key)
		}
	}
	out, err := c.WithEndpoints([]netip.Addr{netip.MustParseAddr("2001:db8::1")})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Endpoint = [2001:db8::1]:51820") {
		t.Fatal(out)
	}
}
func TestRejectDangerousAndMalformedProfiles(t *testing.T) {
	tests := map[string]string{
		"hook":                strings.Replace(sample, "Jc = 4", "PreUp = touch /tmp/pwn", 1),
		"mixed case hook":     strings.Replace(sample, "Jc = 4", "pOsTuP = anything", 1),
		"route override":      strings.Replace(sample, "Jc = 4", "Table = 123", 1),
		"mark override":       strings.Replace(sample, "Jc = 4", "FwMark = 0", 1),
		"bad endpoint":        strings.Replace(sample, "vpn.example:51820", "vpn.example:0", 1),
		"nft injection":       strings.Replace(sample, "vpn.example:51820", "x;drop:51820", 1),
		"bad key":             strings.Replace(sample, "AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE=", "secret", 1),
		"duplicate interface": sample + "[Interface]\nPrivateKey = x\n",
		"missing address":     strings.Replace(sample, "Address = 10.77.0.2/32, fd00:77::2/128\n", "", 1),
		"wrong section":       "[Peer]\n" + sample,
		"duplicate endpoint":  sample + "Endpoint = 1.2.3.4:5\n",
		"NUL":                 sample + "\x00",
		"huge":                strings.Repeat("a", MaxSize+1),
	}
	for name, text := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := Parse(text); err == nil {
				t.Fatal("accepted unsafe/malformed config")
			}
		})
	}
}
func FuzzParse(f *testing.F) {
	f.Add(sample)
	f.Add("[Interface]\n")
	f.Fuzz(func(t *testing.T, text string) { _, _ = Parse(text) })
}
