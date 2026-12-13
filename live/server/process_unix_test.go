//go:build !windows

package server

import (
	"context"
	"fmt"
	"strings"
	"syscall"
	"testing"
)

func TestProcessKillTakesTheWholeTree(t *testing.T) {
	p, c := startProcess(t, "tree")
	if err := p.power(context.Background(), "start"); err != nil {
		t.Fatal(err)
	}
	var pid int
	waitFor(t, func() bool {
		_, err := fmt.Sscanf(c.output()[strings.Index(c.output()+"child ", "child "):], "child %d", &pid)
		return err == nil && pid > 0
	})
	if err := p.power(context.Background(), "kill"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		// A killed child may linger as a zombie until init reaps it; both mean dead.
		return syscall.Kill(pid, 0) == syscall.ESRCH
	})
}
