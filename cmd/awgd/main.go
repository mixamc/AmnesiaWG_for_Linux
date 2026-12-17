// SPDX-License-Identifier: MIT
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"awgdesktop/internal/engine"
	"awgdesktop/internal/routing"
	"awgdesktop/internal/service"
	"github.com/godbus/dbus/v5"
)

func main() {
	version := flag.Bool("version", false, "print version")
	unlock := flag.Bool("unlock", false, "disable saved kill switch and remove its firewall (stop service first)")
	resetRouting := flag.Bool("reset-routing", false, "disable saved custom routing and remove only its rules (stop service first)")
	enginePath := flag.String("engine", "/usr/lib/awgdesktop/amneziawg-go", "path to the packaged userspace engine")
	data := flag.String("data", "/var/lib/awgdesktop", "root-owned profile directory")
	runtime := flag.String("runtime", "/run/awgdesktop", "root-owned runtime directory")
	flag.Parse()
	if *version {
		fmt.Println("AmneziaWG Desktop service 1.0.0")
		return
	}
	if os.Geteuid() != 0 {
		log.Fatal("run the installed system service; the GUI must run as your ordinary user")
	}
	if !filepath.IsAbs(*enginePath) {
		log.Fatal("engine path must be absolute")
	}
	// A lock also protects network ownership if the service is launched manually.
	if err := os.MkdirAll(*runtime, 0700); err != nil {
		log.Fatal(err)
	}
	lock, err := os.OpenFile(filepath.Join(*runtime, "service.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		log.Fatal(err)
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		log.Fatal("another service instance holds the network lock")
	}
	if *unlock || *resetRouting {
		var settings service.Settings
		path := filepath.Join(*data, "settings.json")
		b, readErr := os.ReadFile(path)
		if readErr != nil && !os.IsNotExist(readErr) {
			log.Fatal(readErr)
		}
		if readErr == nil {
			if err = json.Unmarshal(b, &settings); err != nil {
				log.Fatal(err)
			}
		}
		if *unlock {
			settings.KillSwitch = false
			if err = engine.AtomicJSON(path, settings); err != nil {
				log.Fatal(err)
			}
		}
		if *resetRouting {
			if err = routing.DisableStores(*data); err != nil {
				log.Fatal(err)
			}
			manager := routing.Manager{Runner: engine.ExecRunner{EnginePath: *enginePath}, Runtime: *runtime}
			if err = manager.Reset(context.Background()); err != nil {
				log.Fatal(err)
			}
			fmt.Println("Custom routing disabled. Saved rules were preserved.")
		}
		e := &engine.Engine{Runner: engine.ExecRunner{EnginePath: *enginePath}, Runtime: *runtime}
		if err = e.ApplyFirewall(context.Background(), settings.KillSwitch, settings.Remotes); err != nil {
			log.Fatal(err)
		}
		if *unlock {
			fmt.Println("Kill switch disabled. Saved profiles were preserved.")
		}
		return
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		log.Fatal(err)
	}
	defer conn.Close()
	s := &service.Service{Conn: conn, Engine: &engine.Engine{Runner: engine.ExecRunner{EnginePath: *enginePath}, Runtime: *runtime}, Data: *data}
	s.Routing = &routing.Manager{Runner: s.Engine.Runner, Runtime: *runtime}
	if err = s.Initialize(ctx); err != nil {
		log.Fatal(err)
	}
	if err = s.Export(); err != nil {
		log.Fatal(err)
	}
	go s.Monitor(ctx)
	log.Print("AmneziaWG Desktop service is ready")
	<-ctx.Done()
	if err = s.Shutdown(); err != nil {
		log.Printf("network cleanup needs attention: %v", err)
	}
}
