// SPDX-License-Identifier: MIT
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"awgdesktop/internal/engine"
	"golang.org/x/sys/unix"
)

func directDevice(target string) (string, error) {
	if target != "auto" {
		return target, nil
	}
	for _, family := range []string{"-4", "-6"} {
		data, err := exec.Command(engine.SystemToolPath("ip"), family, "-j", "route", "show", "table", "main").Output()
		if err != nil {
			continue
		}
		var routes []struct {
			Destination string `json:"dst"`
			Device      string `json:"dev"`
		}
		if json.Unmarshal(data, &routes) != nil {
			continue
		}
		for _, route := range routes {
			if route.Destination == "default" && route.Device != "awgd0" && route.Device != "lo" {
				return route.Device, nil
			}
		}
	}
	return "", errors.New("нет обычного выходного интерфейса")
}

type dnsLaunch struct {
	Executable             string
	Arguments, Environment []string
	Resolver               string
	NSS                    string
}

// Only the application and its children see these bind mounts. The host's
// resolv.conf, networking and VPN service are never written or restarted.
func runWithDNS(path string, args, environment []string, servers []netip.Addr) error {
	directory, err := os.MkdirTemp("", "awgdesktop-dns-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(directory)
	resolver := filepath.Join(directory, "resolv.conf")
	var text strings.Builder
	for _, server := range servers {
		fmt.Fprintf(&text, "nameserver %s\n", server)
	}
	text.WriteString("options timeout:2 attempts:2\n")
	if err = os.WriteFile(resolver, []byte(text.String()), 0600); err != nil {
		return err
	}
	// NSS must consult this resolver, rather than delegate to the host's resolved
	// daemon with its VPN DNS. All other NSS databases retain their configuration.
	nss := ""
	if data, e := os.ReadFile("/etc/nsswitch.conf"); e == nil {
		lines := strings.Split(string(data), "\n")
		found := false
		for i, line := range lines {
			if strings.HasPrefix(strings.TrimSpace(line), "hosts:") {
				lines[i] = "hosts: files dns"
				found = true
			}
		}
		if !found {
			lines = append(lines, "hosts: files dns")
		}
		nss = filepath.Join(directory, "nsswitch.conf")
		if err = os.WriteFile(nss, []byte(strings.Join(lines, "\n")), 0600); err != nil {
			return err
		}
	}
	config, err := os.CreateTemp(directory, "launch-")
	if err != nil {
		return err
	}
	defer config.Close()
	if err = json.NewEncoder(config).Encode(dnsLaunch{path, args, environment, resolver, nss}); err != nil {
		return err
	}
	if _, err = config.Seek(0, 0); err != nil {
		return err
	}
	own, err := os.Executable()
	if err != nil {
		return err
	}
	child := exec.Command(own, "--dns-exec")
	child.ExtraFiles = []*os.File{config}
	child.Env = environment
	child.Stdin = os.Stdin
	child.Stdout = os.Stdout
	child.Stderr = os.Stderr
	child.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS, UidMappings: []syscall.SysProcIDMap{{ContainerID: os.Getuid(), HostID: os.Getuid(), Size: 1}}, GidMappings: []syscall.SysProcIDMap{{ContainerID: os.Getgid(), HostID: os.Getgid(), Size: 1}}, GidMappingsEnableSetgroups: false, AmbientCaps: []uintptr{unix.CAP_SYS_ADMIN}}
	if err = child.Start(); err != nil {
		return fmt.Errorf("не удалось создать DNS-контекст: %w; нужны разрешённые user namespaces", err)
	}
	if err = child.Wait(); err != nil {
		return fmt.Errorf("приложение в DNS-контексте завершилось с ошибкой: %w", err)
	}
	return nil
}
func dnsExec() error {
	if os.Geteuid() == 0 {
		return errors.New("DNS-контекст должен работать обычным пользователем")
	}
	config := os.NewFile(3, "launch")
	if config == nil {
		return errors.New("нет параметров DNS-контекста")
	}
	var launch dnsLaunch
	err := json.NewDecoder(io.LimitReader(config, 2<<20)).Decode(&launch)
	config.Close()
	if err != nil {
		return err
	}
	// Make all inherited mounts private BEFORE adding a bind mount.
	if err = unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		return fmt.Errorf("не удалось изолировать файловую систему DNS: %w", err)
	}
	for _, pair := range [][2]string{{launch.Resolver, "/etc/resolv.conf"}, {launch.NSS, "/etc/nsswitch.conf"}} {
		if pair[0] == "" {
			continue
		}
		if err = unix.Mount(pair[0], pair[1], "", unix.MS_BIND, ""); err != nil {
			return fmt.Errorf("не удалось настроить отдельный DNS приложения: %w", err)
		}
		if err = unix.Mount("", pair[1], "", unix.MS_BIND|unix.MS_REMOUNT|unix.MS_RDONLY|unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOEXEC, ""); err != nil {
			return err
		}
	}
	if err = unix.Prctl(unix.PR_CAP_AMBIENT, unix.PR_CAP_AMBIENT_CLEAR_ALL, 0, 0, 0); err != nil {
		return err
	}
	caps := [2]unix.CapUserData{}
	if err = unix.Capset(&unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}, &caps[0]); err != nil {
		return err
	}
	if err = unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return err
	}
	return syscall.Exec(launch.Executable, launch.Arguments, launch.Environment)
}
