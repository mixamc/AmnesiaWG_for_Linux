package engine

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestRealRuleRecovery(t *testing.T) {
	if os.Getenv("AWGDESKTOP_ISOLATED_NETNS") != "yes" {
		t.Skip("requires an isolated network namespace")
	}
	ip := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("ip", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("ip %v: %s %v", args, out, err)
		}
		return string(out)
	}
	ip("-4", "rule", "add", "priority", MainPriority, "lookup", "main", "suppress_prefixlength", "0")
	ip("-4", "rule", "add", "priority", VPNPriority, "not", "fwmark", Table, "lookup", Table)
	// The colliding priority belongs to another VPN and must survive cleanup.
	ip("-4", "rule", "add", "priority", MainPriority, "not", "fwmark", "51820", "lookup", "51820")
	e := &Engine{Runner: ExecRunner{}, Runtime: t.TempDir()}
	e.journal.Families = []string{"-4"}
	if err := e.Down(context.Background()); err != nil {
		t.Fatal(err)
	}
	rules := ip("-4", "rule", "show")
	if strings.Contains(rules, "47321") || !strings.Contains(rules, "51820") {
		t.Fatal("wrong rules removed", rules)
	}
	if err := e.Down(context.Background()); err != nil {
		t.Fatal("repeat recovery", err)
	}
	// A stale journal after manual repair must accept that only foreign rules remain.
	e.journal.Families = []string{"-4"}
	if err := e.Down(context.Background()); err != nil {
		t.Fatal("foreign priority prevents recovery", err)
	}
}
