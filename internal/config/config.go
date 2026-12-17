// SPDX-License-Identifier: MIT
package config

import (
	"bufio"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
)

const MaxSize = 128 * 1024

type Endpoint struct {
	Host string
	Port uint16
}
type Config struct {
	Device    string
	Addresses []netip.Prefix
	DNS       []netip.Addr
	Domains   []string
	Allowed   []netip.Prefix
	Endpoints []Endpoint
	MTU       int
}

// Parse preserves engine settings, including new AWG fields, but never executes
// imported shell hooks. Unknown engine options are checked by awg setconf.
func Parse(text string) (*Config, error) {
	if len(text) > MaxSize || strings.ContainsRune(text, 0) {
		return nil, errors.New("configuration is too large or contains NUL")
	}
	c := &Config{MTU: 1420}
	section := ""
	var out strings.Builder
	interfaces, peers := 0, 0
	privateKey, publicKey := false, false
	seen := map[string]bool{}
	s := bufio.NewScanner(strings.NewReader(text))
	s.Buffer(make([]byte, 4096), MaxSize)
	for s.Scan() {
		line := strings.TrimSpace(strings.SplitN(s.Text(), "#", 2)[0])
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") {
			if section == "peer" && !publicKey {
				return nil, errors.New("peer needs PublicKey")
			}
			switch strings.ToLower(line) {
			case "[interface]":
				interfaces++
				if interfaces != 1 || peers != 0 {
					return nil, errors.New("exactly one [Interface] must appear first")
				}
				section = "interface"
			case "[peer]":
				if interfaces != 1 {
					return nil, errors.New("[Interface] must appear first")
				}
				peers++
				section = "peer"
				publicKey = false
			default:
				return nil, fmt.Errorf("unsupported section %q", line)
			}
			seen = map[string]bool{}
			out.WriteString(line + "\n")
			continue
		}
		kv := strings.SplitN(line, "=", 2)
		if section == "" || len(kv) != 2 {
			return nil, errors.New("expected a section and Key = Value")
		}
		key, value := strings.ToLower(strings.TrimSpace(kv[0])), strings.TrimSpace(kv[1])
		if key == "" || value == "" {
			return nil, errors.New("empty key or value")
		}
		for _, r := range key {
			if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') {
				return nil, errors.New("invalid setting name")
			}
		}
		if seen[key] {
			return nil, fmt.Errorf("duplicate setting %s", key)
		}
		seen[key] = true
		switch key {
		case "preup", "postup", "predown", "postdown":
			return nil, errors.New("shell hooks are not supported; configure DNS and routes in the profile")
		case "saveconfig", "table", "fwmark":
			return nil, fmt.Errorf("%s is managed by the application; remove it from the profile", key)
		}
		if section == "interface" {
			switch key {
			case "privatekey":
				if !validKey(value) {
					return nil, errors.New("invalid PrivateKey")
				}
				privateKey = true
			case "address":
				for _, v := range split(value) {
					p, err := netip.ParsePrefix(v)
					if err != nil {
						return nil, fmt.Errorf("invalid Address %q (CIDR required)", v)
					}
					c.Addresses = append(c.Addresses, p)
				}
				continue
			case "dns":
				for _, v := range split(value) {
					if a, err := netip.ParseAddr(v); err == nil && a.Zone() == "" {
						c.DNS = append(c.DNS, a)
					} else {
						if !validDomain(v) {
							return nil, errors.New("invalid DNS address or search domain")
						}
						c.Domains = append(c.Domains, v)
					}
				}
				continue
			case "mtu":
				n, err := strconv.Atoi(value)
				if err != nil || n < 1280 || n > 9000 {
					return nil, errors.New("MTU must be between 1280 and 9000")
				}
				c.MTU = n
				continue
			}
		} else {
			switch key {
			case "publickey":
				if !validKey(value) {
					return nil, errors.New("invalid PublicKey")
				}
				publicKey = true
			case "presharedkey":
				if !validKey(value) {
					return nil, errors.New("invalid PresharedKey")
				}
			case "allowedips":
				for _, v := range split(value) {
					p, err := netip.ParsePrefix(v)
					if err != nil {
						return nil, fmt.Errorf("invalid AllowedIPs %q", v)
					}
					c.Allowed = append(c.Allowed, p.Masked())
				}
			case "endpoint":
				host, port, err := net.SplitHostPort(value)
				if err != nil || host == "" {
					return nil, errors.New("invalid Endpoint; use host:port or [IPv6]:port")
				}
				n, err := strconv.ParseUint(port, 10, 16)
				if err != nil || n == 0 {
					return nil, errors.New("invalid endpoint port")
				}
				if a, err := netip.ParseAddr(host); err == nil {
					if a.Zone() != "" {
						return nil, errors.New("scoped endpoints are not supported")
					}
				} else if !validDomain(host) {
					return nil, errors.New("invalid endpoint host")
				}
				c.Endpoints = append(c.Endpoints, Endpoint{host, uint16(n)})
			}
		}
		out.WriteString(line + "\n")
	}
	if err := s.Err(); err != nil {
		return nil, err
	}
	if interfaces != 1 || !privateKey || peers == 0 || !publicKey || len(c.Addresses) == 0 || len(c.Allowed) == 0 || len(c.Endpoints) == 0 {
		return nil, errors.New("profile needs PrivateKey, Address and a peer with PublicKey, Endpoint and AllowedIPs")
	}
	if len(c.Endpoints) != peers {
		return nil, errors.New("each client peer must have an Endpoint")
	}
	c.Device = out.String()
	return c, nil
}

func split(v string) []string {
	a := strings.Split(v, ",")
	for i := range a {
		a[i] = strings.TrimSpace(a[i])
	}
	return a
}
func validKey(v string) bool {
	b, err := base64.StdEncoding.DecodeString(v)
	return err == nil && len(b) == 32
}
func validDomain(v string) bool {
	if len(v) == 0 || len(v) > 253 {
		return false
	}
	v = strings.TrimSuffix(v, ".")
	for _, label := range strings.Split(v, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-') {
				return false
			}
		}
	}
	return true
}

// WithEndpoints replaces hostnames with pre-resolved IPs. Resolution happens
// before arming the firewall; no endpoint DNS exception is left in the firewall.
func (c *Config) WithEndpoints(addresses []netip.Addr) (string, error) {
	if len(addresses) != len(c.Endpoints) {
		return "", errors.New("endpoint resolution count mismatch")
	}
	i := 0
	lines := strings.Split(c.Device, "\n")
	for n, line := range lines {
		kv := strings.SplitN(line, "=", 2)
		if len(kv) == 2 && strings.EqualFold(strings.TrimSpace(kv[0]), "endpoint") {
			lines[n] = "Endpoint = " + net.JoinHostPort(addresses[i].String(), strconv.Itoa(int(c.Endpoints[i].Port)))
			i++
		}
	}
	return strings.Join(lines, "\n"), nil
}
