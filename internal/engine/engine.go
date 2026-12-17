// SPDX-License-Identifier: MIT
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
	"time"

	"awgdesktop/internal/config"
)

type Journal struct {
	Link         bool     `json:"link"`
	Families     []string `json:"families"`
	DNS          string   `json:"dns"`
	PreviousMark string   `json:"previous_mark"`
	Mangle       bool     `json:"mangle"`
}
type Engine struct {
	RouteBypass      []RouteBypass
	Runner           Runner
	Runtime          string
	journal          Journal
	process          Process
	firewallDigest   [32]byte
	firewallVerified bool
}

func (e *Engine) run(ctx context.Context, name string, args []string, input string) (string, error) {
	c, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return e.Runner.Run(c, name, args, input)
}
func AtomicJSON(path string, value any) error {
	b, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".pending-")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(tmp, path); err != nil {
		return err
	}
	d, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
func (e *Engine) save() error { return AtomicJSON(filepath.Join(e.Runtime, "network.json"), e.journal) }
func (e *Engine) Recover(ctx context.Context) error {
	b, err := os.ReadFile(filepath.Join(e.Runtime, "network.json"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = json.Unmarshal(b, &e.journal); err != nil {
		return err
	}
	return e.Down(ctx)
}

// Resolve never opens DNS while a kill switch is armed. Cache entries are only
// IP literals previously resolved for the exact hostname, not arbitrary nft text.
func Resolve(ctx context.Context, c *config.Config, cache map[string]string, locked bool) ([]Remote, map[string]string, error) {
	result := make([]Remote, 0, len(c.Endpoints))
	updated := map[string]string{}
	for _, ep := range c.Endpoints {
		a, err := netip.ParseAddr(ep.Host)
		if err != nil {
			if locked {
				a, err = netip.ParseAddr(cache[ep.Host])
				if err != nil {
					return nil, nil, fmt.Errorf("endpoint %s is not cached; turn off kill switch once to resolve it", ep.Host)
				}
			} else {
				ips, lookupErr := EndpointResolver().LookupNetIP(ctx, "ip", ep.Host)
				if lookupErr != nil || len(ips) == 0 {
					return nil, nil, fmt.Errorf("cannot resolve endpoint %s", ep.Host)
				}
				a = ips[0].Unmap()
				for _, ip := range ips {
					if ip.Is4() {
						a = ip
						break
					}
				}
			}
			updated[ep.Host] = a.String()
		}
		if a.Zone() != "" {
			return nil, nil, errors.New("scoped endpoint is not supported")
		}
		result = append(result, Remote{a, ep.Port})
	}
	return result, updated, nil
}

func (e *Engine) Up(ctx context.Context, c *config.Config, remotes []Remote) (err error) {
	if checker, ok := e.Runner.(interface{ CheckTUN() error }); ok {
		if err = checker.CheckTUN(); err != nil {
			return err
		}
	}
	if e.journal.Link {
		return errors.New("network cleanup is required before connecting")
	}
	if _, err = e.run(ctx, "ip", []string{"link", "show", "dev", Interface}, ""); err == nil {
		return errors.New("awgd0 already exists; refusing to touch an unrelated interface")
	}
	families := []string{}
	for _, f := range []string{"-4", "-6"} {
		has := false
		for _, p := range c.Allowed {
			if p.Addr().Is4() == (f == "-4") {
				has = true
			}
		}
		if !has {
			continue
		}
		out, runErr := e.run(ctx, "ip", []string{f, "-j", "rule", "show"}, "")
		if runErr != nil {
			return runErr
		}
		var rules []struct {
			Priority int `json:"priority"`
		}
		if json.Unmarshal([]byte(out), &rules) != nil {
			return errors.New("cannot inspect routing rules")
		}
		for _, r := range rules {
			if r.Priority == 10321 || r.Priority == 10322 {
				return errors.New("routing priorities 10321/10322 are already in use")
			}
		}
		out, _ = e.run(ctx, "ip", []string{f, "-j", "route", "show", "table", Table}, "")
		if strings.TrimSpace(out) != "" && strings.TrimSpace(out) != "[]" {
			return errors.New("routing table 47321 is already in use")
		}
		families = append(families, f)
	}
	dnsBackend := ""
	if len(c.DNS) > 0 {
		if _, err = e.run(ctx, "resolvectl", []string{"status"}, ""); err == nil {
			link, _ := filepath.EvalSymlinks("/etc/resolv.conf")
			if link == "/run/systemd/resolve/stub-resolv.conf" || link == "/run/systemd/resolve/resolv.conf" {
				dnsBackend = "resolved"
			}
		}
		if dnsBackend == "" {
			if _, err = e.run(ctx, "resolvconf", []string{"-l"}, ""); err != nil {
				return errors.New("DNS needs active systemd-resolved with managed resolv.conf, or openresolv")
			}
			dnsBackend = "resolvconf"
		}
	}
	defer func() {
		if err != nil {
			cleanupErr := e.Down(context.Background())
			err = errors.Join(err, cleanupErr)
		}
	}()
	e.journal.Link = true
	if err = e.save(); err != nil {
		return err
	}
	e.process, err = e.Runner.Start("amneziawg-go", []string{"-f", Interface})
	if err != nil {
		return fmt.Errorf("start VPN engine: %w", err)
	}
	ready := false
	for n := 0; n < 40; n++ {
		if observer, ok := e.process.(interface{ StartupError() error }); ok {
			if startErr := observer.StartupError(); startErr != nil {
				return startErr
			}
		}
		if _, probe := e.run(ctx, "awg", []string{"show", Interface, "public-key"}, ""); probe == nil {
			ready = true
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	if !ready {
		return errors.New("engine did not create its control socket; check /dev/net/tun and engine installation")
	}
	ips := make([]netip.Addr, len(remotes))
	for i, r := range remotes {
		ips[i] = r.IP
	}
	device, err := c.WithEndpoints(ips)
	if err != nil {
		return err
	}
	if _, err = e.run(ctx, "awg", []string{"setconf", Interface, "/dev/stdin"}, device); err != nil {
		return errors.New("engine rejected the configuration; check AWG options and protocol version")
	}
	if _, err = e.run(ctx, "awg", []string{"set", Interface, "fwmark", Table}, ""); err != nil {
		return err
	}
	for _, addr := range c.Addresses {
		family := "-6"
		if addr.Addr().Is4() {
			family = "-4"
		}
		if _, err = e.run(ctx, "ip", []string{family, "address", "add", addr.String(), "dev", Interface}, ""); err != nil {
			return err
		}
	}
	if _, err = e.run(ctx, "ip", []string{"link", "set", "dev", Interface, "mtu", strconv.Itoa(c.MTU), "up"}, ""); err != nil {
		return err
	}
	mark, err := e.run(ctx, "sysctl", []string{"-n", "net.ipv4.conf.all.src_valid_mark"}, "")
	if err != nil {
		return err
	}
	e.journal.PreviousMark = strings.TrimSpace(mark)
	if err = e.save(); err != nil {
		return err
	}
	if _, err = e.run(ctx, "sysctl", []string{"-q", "-w", "net.ipv4.conf.all.src_valid_mark=1"}, ""); err != nil {
		return err
	}
	e.journal.Mangle = true
	if err = e.save(); err != nil {
		return err
	}
	if _, err = e.run(ctx, "nft", []string{"-f", "-"}, "add table inet awgdesktop_route\nadd chain inet awgdesktop_route premangle { type filter hook prerouting priority -150; }\nadd chain inet awgdesktop_route postmangle { type filter hook postrouting priority -150; }\nadd rule inet awgdesktop_route postmangle meta l4proto udp meta mark "+Table+" ct mark set meta mark\nadd rule inet awgdesktop_route premangle meta l4proto udp ct mark "+Table+" meta mark set ct mark\n"); err != nil {
		return err
	}
	for _, family := range families {
		e.journal.Families = append(e.journal.Families, family)
		if err = e.save(); err != nil {
			return err
		}
		seen := map[string]bool{}
		for _, prefix := range c.Allowed {
			if prefix.Addr().Is4() != (family == "-4") || seen[prefix.String()] {
				continue
			}
			seen[prefix.String()] = true
			if _, err = e.run(ctx, "ip", []string{family, "route", "add", prefix.String(), "dev", Interface, "table", Table}, ""); err != nil {
				return err
			}
		}
		if _, err = e.run(ctx, "ip", []string{family, "rule", "add", "priority", VPNPriority, "not", "fwmark", Table, "lookup", Table}, ""); err != nil {
			return err
		}
		if _, err = e.run(ctx, "ip", []string{family, "rule", "add", "priority", MainPriority, "lookup", "main", "suppress_prefixlength", "0"}, ""); err != nil {
			return err
		}
	}
	if dnsBackend != "" {
		e.journal.DNS = dnsBackend
		if err = e.save(); err != nil {
			return err
		}
		if dnsBackend == "resolved" {
			args := []string{"dns", Interface}
			for _, a := range c.DNS {
				args = append(args, a.String())
			}
			if _, err = e.run(ctx, "resolvectl", args, ""); err != nil {
				return err
			}
			args = []string{"domain", Interface, "~."}
			args = append(args, c.Domains...)
			if _, err = e.run(ctx, "resolvectl", args, ""); err != nil {
				return err
			}
			if _, err = e.run(ctx, "resolvectl", []string{"default-route", Interface, "yes"}, ""); err != nil {
				return err
			}
		} else {
			var input strings.Builder
			for _, a := range c.DNS {
				fmt.Fprintf(&input, "nameserver %s\n", a)
			}
			if len(c.Domains) > 0 {
				fmt.Fprintf(&input, "search %s\n", strings.Join(c.Domains, " "))
			}
			if _, err = e.run(ctx, "resolvconf", []string{"-a", Interface, "-m", "0", "-x"}, input.String()); err != nil {
				return err
			}
		}
	}
	return nil
}

// Cleanup only removes resources reserved and journaled by this instance. Kill
// switch is intentionally independent: disconnect and crashes never disable it.
func (e *Engine) Down(ctx context.Context) error {
	var errs []error
	if e.journal.DNS == "resolved" {
		if _, err := e.run(ctx, "resolvectl", []string{"revert", Interface}, ""); err != nil {
			if _, exists := e.run(ctx, "ip", []string{"link", "show", "dev", Interface}, ""); exists == nil {
				errs = append(errs, err)
			}
		}
	} else if e.journal.DNS == "resolvconf" {
		if _, err := e.run(ctx, "resolvconf", []string{"-d", Interface, "-f"}, ""); err != nil {
			errs = append(errs, err)
		}
	}
	for _, f := range e.journal.Families {
		for _, rule := range [][]string{{f, "rule", "del", "priority", MainPriority, "lookup", "main", "suppress_prefixlength", "0"}, {f, "rule", "del", "priority", VPNPriority, "not", "fwmark", Table, "lookup", Table}} {
			// Check rule listing before deletion: absence is a successful rollback.
			out, err := e.run(ctx, "ip", []string{f, "-j", "rule", "show"}, "")
			if err != nil {
				errs = append(errs, err)
				continue
			}
			var rules []struct {
				Priority     int             `json:"priority"`
				Table        any             `json:"table"`
				Fwmark       any             `json:"fwmark"`
				Inverted     json.RawMessage `json:"not"`
				Suppress     *int            `json:"suppress_prefixlen"`
				SuppressLong *int            `json:"suppress_prefixlength"`
			}
			if err = json.Unmarshal([]byte(out), &rules); err != nil {
				errs = append(errs, err)
				continue
			}
			number := func(value any) uint64 {
				switch v := value.(type) {
				case float64:
					return uint64(v)
				case string:
					n, _ := strconv.ParseUint(v, 0, 32)
					return n
				}
				return 0
			}
			for _, r := range rules {
				main := r.Table == "main" || number(r.Table) == 254
				inverted := len(r.Inverted) > 0 && string(r.Inverted) != "false"
				suppress := r.Suppress
				if suppress == nil {
					suppress = r.SuppressLong
				}
				ours := strconv.Itoa(r.Priority) == MainPriority && main && suppress != nil && *suppress == 0 && r.Fwmark == nil && !inverted
				if rule[4] == VPNPriority {
					ours = strconv.Itoa(r.Priority) == VPNPriority && number(r.Table) == 47321 && number(r.Fwmark) == 47321 && inverted
				}
				if ours && strconv.Itoa(r.Priority) == rule[4] {
					if _, err = e.run(ctx, "ip", rule, ""); err != nil {
						errs = append(errs, err)
					}
				}
			}
		}
		// An external repair may already have removed the table. `route flush`
		// returns an error for an absent FIB table, which must not wedge recovery.
		routes, inspectErr := e.run(ctx, "ip", []string{f, "-j", "route", "show", "table", "all"}, "")
		if inspectErr != nil {
			errs = append(errs, inspectErr)
		} else {
			var rows []struct {
				Table any `json:"table"`
			}
			if inspectErr = json.Unmarshal([]byte(routes), &rows); inspectErr != nil {
				errs = append(errs, inspectErr)
			} else {
				owned := false
				for _, row := range rows {
					if fmt.Sprint(row.Table) == Table {
						owned = true
					}
				}
				if owned {
					if _, err := e.run(ctx, "ip", []string{f, "route", "flush", "table", Table}, ""); err != nil {
						errs = append(errs, err)
					}
				}
			}
		}
	}
	if e.journal.Link {
		if _, err := e.run(ctx, "ip", []string{"link", "show", "dev", Interface}, ""); err == nil {
			if _, err = e.run(ctx, "ip", []string{"link", "delete", "dev", Interface}, ""); err != nil {
				errs = append(errs, err)
			}
		}
	}
	if e.process != nil {
		if err := e.process.Stop(); err != nil {
			errs = append(errs, err)
		}
		e.process = nil
	}
	if e.journal.Mangle {
		// list failure can mean the table was never created during a failed up.
		if _, err := e.run(ctx, "nft", []string{"list", "table", "inet", "awgdesktop_route"}, ""); err == nil {
			if _, err = e.run(ctx, "nft", []string{"delete", "table", "inet", "awgdesktop_route"}, ""); err != nil {
				errs = append(errs, err)
			}
		}
	}
	if e.journal.PreviousMark != "" {
		if _, err := e.run(ctx, "sysctl", []string{"-q", "-w", "net.ipv4.conf.all.src_valid_mark=" + e.journal.PreviousMark}, ""); err != nil {
			errs = append(errs, err)
		}
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	e.journal = Journal{}
	return e.save()
}

type PeerStatus struct {
	PublicKey  string `json:"public_key"`
	Endpoint   string `json:"endpoint"`
	AllowedIPs string `json:"allowed_ips"`
	Handshake  int64  `json:"handshake"`
	RX         uint64 `json:"rx"`
	TX         uint64 `json:"tx"`
}

func (e *Engine) Status(ctx context.Context) ([]PeerStatus, error) {
	out, err := e.run(ctx, "awg", []string{"show", Interface, "dump"}, "")
	if err != nil {
		return nil, err
	}
	var peers []PeerStatus
	for i, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if i == 0 {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 8 {
			continue
		}
		h, _ := strconv.ParseInt(f[4], 10, 64)
		rx, _ := strconv.ParseUint(f[5], 10, 64)
		tx, _ := strconv.ParseUint(f[6], 10, 64)
		peers = append(peers, PeerStatus{f[0], f[2], f[3], h, rx, tx})
	}
	return peers, nil
}
