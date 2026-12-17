// SPDX-License-Identifier: MIT
package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

type Process interface{ Stop() error }
type Runner interface {
	Run(context.Context, string, []string, string) (string, error)
	Start(string, []string) (Process, error)
}
type ExecRunner struct{ EnginePath string }

func (r ExecRunner) CheckTUN() error {
	f, err := os.OpenFile("/dev/net/tun", os.O_RDWR, 0)
	if err != nil {
		return tunError(err)
	}
	return f.Close()
}
func tunError(err error) error {
	switch {
	case errors.Is(err, syscall.ENODEV), errors.Is(err, syscall.ENXIO):
		return errors.New("TUN недоступен: модуль tun не загружен для работающего ядра. После обновления ядра Arch перезагрузите компьютер или загрузите модуль именно для текущей версии ядра")
	case errors.Is(err, os.ErrNotExist):
		return errors.New("нет /dev/net/tun: установите или включите поддержку TUN в системе")
	case errors.Is(err, os.ErrPermission):
		return errors.New("нет доступа к /dev/net/tun: проверьте права системной службы и ограничения контейнера")
	default:
		return fmt.Errorf("не удалось открыть /dev/net/tun: %w", err)
	}
}

// SystemToolPath resolves a fixed tool name without consulting the user’s PATH.
func SystemToolPath(name string) string {
	for _, d := range []string{"/usr/bin/", "/usr/sbin/", "/bin/", "/sbin/"} {
		p := d + name
		if s, err := os.Stat(p); err == nil && !s.IsDir() && s.Mode()&0111 != 0 {
			return p
		}
	}
	return "/usr/bin/" + name
}
func command(ctx context.Context, name string, args []string, input string) *exec.Cmd {
	c := exec.CommandContext(ctx, SystemToolPath(name), args...)
	c.Env = []string{"PATH=/usr/bin:/usr/sbin:/bin:/sbin", "LC_ALL=C", "LANG=C"}
	c.Stdin = strings.NewReader(input)
	return c
}
func (r ExecRunner) Run(ctx context.Context, name string, args []string, input string) (string, error) {
	c := command(ctx, name, args, input)
	if name == "awg" && r.EnginePath != "" {
		c.Path = filepath.Join(filepath.Dir(r.EnginePath), "awg")
		c.Args[0] = c.Path
	}
	b, err := c.Output()
	// Do not return stderr: setconf errors can echo private keys and signatures.
	if err != nil {
		return "", fmt.Errorf("%s: %w", name, err)
	}
	return string(b), nil
}

type child struct {
	cmd    *exec.Cmd
	done   chan struct{}
	err    error
	output boundedOutput
}

// Store at most 8 KiB for classifying startup failures. Raw engine output is
// never returned to D-Bus or written to the journal because it may contain keys.
type boundedOutput struct {
	mu   sync.Mutex
	data []byte
}

func (b *boundedOutput) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(p)
	remaining := 8192 - len(b.data)
	if remaining > 0 {
		if remaining > len(p) {
			remaining = len(p)
		}
		b.data = append(b.data, p[:remaining]...)
	}
	return n, nil
}
func (b *boundedOutput) text() string { b.mu.Lock(); defer b.mu.Unlock(); return string(b.data) }
func (p *child) StartupError() error {
	select {
	case <-p.done:
		message := strings.ToLower(p.output.text())
		switch {
		case strings.Contains(message, "failed to create tun device"):
			if strings.Contains(message, "no such device") {
				return tunError(syscall.ENODEV)
			}
			return errors.New("движок не смог создать TUN-интерфейс: проверьте поддержку TUN и CAP_NET_ADMIN у службы")
		case strings.Contains(message, "uapi listen error"):
			return errors.New("движок не смог открыть управляющий сокет: проверьте /run/amneziawg и отсутствие другого процесса с тем же интерфейсом")
		default:
			if p.err != nil {
				return fmt.Errorf("движок завершился до готовности: %w", p.err)
			}
			return errors.New("движок завершился до готовности")
		}
	default:
		return nil
	}
}

func (p *child) Stop() error {
	select {
	case <-p.done:
		return nil
	default:
	}
	_ = p.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-p.done:
		return nil
	case <-time.After(2 * time.Second):
	}
	_ = p.cmd.Process.Kill()
	<-p.done
	return nil
}
func (r ExecRunner) Start(name string, args []string) (Process, error) {
	if name != "amneziawg-go" {
		return nil, fmt.Errorf("unsupported child process")
	}
	c := exec.Command(r.EnginePath, args...)
	c.Env = []string{"PATH=/usr/bin:/usr/sbin:/bin:/sbin", "LOG_LEVEL=error", "WG_PROCESS_FOREGROUND=1"}
	p := &child{cmd: c, done: make(chan struct{})}
	c.Stdout, c.Stderr = &p.output, &p.output
	// Pdeathsig is tied to the calling OS thread, which the Go runtime may
	// retire while the daemon is alive. systemd's control group owns child cleanup.
	if err := c.Start(); err != nil {
		return nil, err
	}
	go func() { p.err = c.Wait(); close(p.done) }()
	return p, nil
}
