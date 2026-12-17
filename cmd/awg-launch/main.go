// SPDX-License-Identifier: MIT
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"awgdesktop/internal/routing"
	"github.com/godbus/dbus/v5"
)

type property struct {
	Name  string
	Value dbus.Variant
}
type extraUnit struct {
	Name       string
	Properties []property
}
type application struct {
	VPNDNS  []netip.Addr `json:"vpn_dns,omitempty"`
	Rule    routing.Rule `json:"rule"`
	Profile string       `json:"profile"`
	Enabled bool         `json:"enabled"`
}

func applicationEnvironment(input []string) []string {
	values := map[string]string{}
	for _, entry := range input {
		key, value, ok := strings.Cut(entry, "=")
		if ok {
			values[key] = value
		}
	}
	appDir := values["APPDIR"]
	if appDir != "" {
		for _, key := range []string{"PATH", "LD_LIBRARY_PATH", "QT_PLUGIN_PATH", "QT_QPA_PLATFORM_PLUGIN_PATH", "QT_IMAGEIO_PLUGIN_PATH", "QML2_IMPORT_PATH", "QML_IMPORT_PATH", "XDG_DATA_DIRS", "GIO_MODULE_DIR"} {
			value, ok := values[key]
			if !ok {
				continue
			}
			kept := []string{}
			for _, part := range strings.Split(value, ":") {
				if part != appDir && !strings.HasPrefix(part, appDir+"/") {
					kept = append(kept, part)
				}
			}
			if len(kept) == 0 {
				delete(values, key)
			} else {
				values[key] = strings.Join(kept, ":")
			}
		}
	}
	for _, key := range []string{"APPDIR", "APPIMAGE", "ARGV0", "APPIMAGE_EXTRACT_AND_RUN"} {
		delete(values, key)
	}
	if values["AWGDESKTOP_QPA_AUTOMATIC"] == "1" {
		delete(values, "QT_QPA_PLATFORM")
		delete(values, "AWGDESKTOP_QPA_AUTOMATIC")
	}
	output := make([]string, 0, len(values))
	for key, value := range values {
		output = append(output, key+"="+value)
	}
	return output
}

func existingApplication(path string) bool {
	executable, err := os.Stat(path)
	if err != nil {
		return false
	}
	entries, _ := os.ReadDir("/proc")
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		candidate, err := os.Stat(filepath.Join("/proc", entry.Name(), "exe"))
		if err == nil && os.SameFile(executable, candidate) {
			return true
		}
	}
	return false
}
func isAppImage(path string) bool {
	if strings.HasSuffix(strings.ToLower(path), ".appimage") {
		return true
	}
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	header := make([]byte, 11)
	n, _ := file.Read(header)
	return n == 11 && string(header[:4]) == "\x7fELF" && string(header[8:11]) == "AI\x02"
}
func start(profile, id string) error {
	if os.Geteuid() == 0 {
		return errors.New("приложение должно запускаться обычным пользователем")
	}
	system, err := dbus.ConnectSystemBus()
	if err != nil {
		return errors.New("системная служба AmneziaWG недоступна")
	}
	defer system.Close()
	object := system.Object("org.amneziawg.Desktop1", "/org/amneziawg/Desktop1")
	var document string
	if err = object.Call("org.amneziawg.Desktop1.GetApplicationRule", 0, profile, id).Store(&document); err != nil {
		return err
	}
	var app application
	if err = json.Unmarshal([]byte(document), &app); err != nil {
		return err
	}
	if !app.Enabled {
		return errors.New("включите маршрутизацию и правило приложения в AmneziaWG")
	}
	executable, err := filepath.EvalSymlinks(app.Rule.Value)
	if err != nil {
		return err
	}
	info, err := os.Stat(executable)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&0111 == 0 {
		return errors.New("исполняемый файл недоступен")
	}
	switch filepath.Base(executable) {
	case "flatpak", "snap", "gtk-launch", "xdg-open", "sh", "bash", "zsh", "env":
		return errors.New("выберите исполняемый файл самой программы; запуск через системные службы и оболочки пока не поддерживается")
	}
	if existingApplication(executable) {
		return errors.New("приложение уже запущено: полностью закройте его, включая фоновые процессы, затем используйте управляемый ярлык")
	}
	servers := app.VPNDNS
	if app.Rule.Target != "vpn" {
		device, err := directDevice(app.Rule.Target)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		servers, err = routing.InterfaceDNS(ctx, system, device)
		cancel()
		if err != nil {
			return err
		}
	}
	session, err := dbus.ConnectSessionBus()
	if err != nil {
		return errors.New("не удалось подключиться к пользовательской службе systemd")
	}
	defer session.Close()
	random := make([]byte, 16)
	if _, err = rand.Read(random); err != nil {
		return err
	}
	unit := "app-awgdesktop-" + hex.EncodeToString(random) + ".scope"
	properties := []property{{"PIDs", dbus.MakeVariant([]uint32{uint32(os.Getpid())})}, {"Description", dbus.MakeVariant("AmneziaWG managed application")}, {"CollectMode", dbus.MakeVariant("inactive-or-failed")}}
	if call := session.Object("org.freedesktop.systemd1", "/org/freedesktop/systemd1").Call("org.freedesktop.systemd1.Manager.StartTransientUnit", 0, unit, "fail", properties, []extraUnit{}); call.Err != nil {
		return fmt.Errorf("не удалось создать группу приложения: %w", call.Err)
	}
	ready := false
	for n := 0; n < 40; n++ {
		group, e := routing.GroupPath(uint32(os.Getpid()))
		if e == nil && strings.HasSuffix(group, unit) {
			ready = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !ready {
		return errors.New("systemd не подготовил управляемую группу приложения")
	}
	if call := object.Call("org.amneziawg.Desktop1.PrepareApplication", 0, profile, id); call.Err != nil {
		return call.Err
	}
	// Nothing has executed the user program or opened its Internet sockets yet.
	// exec preserves the prepared cgroup and all child processes inherit it.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if _, _, errno := syscall.Syscall(syscall.SYS_PRCTL, 38, 1, 0); errno != 0 {
		return fmt.Errorf("не удалось запретить повышение привилегий: %w", errno)
	}
	environment := applicationEnvironment(os.Environ())
	if isAppImage(executable) {
		environment = append(environment, "APPIMAGE_EXTRACT_AND_RUN=1")
	}
	arguments := append([]string{app.Rule.Value}, app.Rule.Arguments...)
	if len(servers) > 0 {
		return runWithDNS(executable, arguments, environment, servers)
	}
	return syscall.Exec(executable, arguments, environment)
}
func main() {
	if len(os.Args) == 2 && os.Args[1] == "--dns-exec" {
		if err := dnsExec(); err != nil {
			fmt.Fprintln(os.Stderr, "AmneziaWG: "+err.Error())
			os.Exit(1)
		}
		return
	}
	version := flag.Bool("version", false, "print launcher version")
	profile := flag.String("profile", "global", "routing profile")
	id := flag.String("rule", "", "saved application rule")
	flag.Parse()
	if *version {
		fmt.Println("AmneziaWG Desktop launcher 1.0.0")
		return
	}
	if err := start(*profile, *id); err != nil {
		fmt.Fprintln(os.Stderr, "AmneziaWG: "+err.Error())
		if conn, e := dbus.ConnectSessionBus(); e == nil {
			_ = conn.Object("org.freedesktop.Notifications", "/org/freedesktop/Notifications").Call("org.freedesktop.Notifications.Notify", 0, "AmneziaWG Desktop", uint32(0), "network-vpn", "Не удалось запустить приложение", html.EscapeString(err.Error()), []string{}, map[string]dbus.Variant{}, int32(10000))
			conn.Close()
		}
		os.Exit(1)
	}
}
