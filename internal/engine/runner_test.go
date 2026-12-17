package engine

import (
	"errors"
	"strings"
	"syscall"
	"testing"
)

func TestTUNErrorExplainsMissingKernelModule(t *testing.T) {
	err := tunError(syscall.ENODEV)
	if !strings.Contains(err.Error(), "модуль tun") || !strings.Contains(err.Error(), "ядра") {
		t.Fatal(err)
	}
}
func TestStartupFailureIsBoundedAndRedacted(t *testing.T) {
	p := &child{done: make(chan struct{}), err: errors.New("exit status 1")}
	_, _ = p.output.Write([]byte("Failed to create TUN device: no such device\nPrivateKey = SECRET\n" + strings.Repeat("x", 16000)))
	close(p.done)
	err := p.StartupError()
	if err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Fatal(err)
	}
	if len(p.output.text()) != 8192 {
		t.Fatal("unbounded diagnostic output")
	}
}
func TestLiveChildDoesNotReportStartupFailure(t *testing.T) {
	p := &child{done: make(chan struct{})}
	if err := p.StartupError(); err != nil {
		t.Fatal(err)
	}
}
