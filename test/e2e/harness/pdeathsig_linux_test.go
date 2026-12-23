// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build linux

package harness

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// orphanParentEnv makes TestDieWithParent_OrphanParent, run in a child
// test binary, the parent whose death is tested.
const orphanParentEnv = "ARCANE_E2E_TEST_ORPHAN_PARENT"

// TestDieWithParent_OrphanParent is not a test of its own: run with
// orphanParentEnv set, it starts a long sleep the way the harness starts
// the binary (DieWithParent), prints its PID and waits to be killed.
func TestDieWithParent_OrphanParent(t *testing.T) {
	if os.Getenv(orphanParentEnv) == "" {
		t.Skip("the parent process of TestDieWithParent_ChildDiesWithItsParent")
	}
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(sleep, "300") //nolint:noctx // killed with this process, which is the point
	DieWithParent(cmd)
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	fmt.Printf("child %d\n", cmd.Process.Pid) //nolint:forbidigo // read by the test that started this process
	time.Sleep(5 * time.Minute)
}

// DieWithParent adds the signal to the attributes a command already has.
func TestDieWithParent_KeepsTheAttributes(t *testing.T) {
	cmd := &exec.Cmd{SysProcAttr: &syscall.SysProcAttr{Setpgid: true}}
	DieWithParent(cmd)
	if !cmd.SysProcAttr.Setpgid || cmd.SysProcAttr.Pdeathsig != syscall.SIGKILL {
		t.Fatalf("attributes = %+v", cmd.SysProcAttr)
	}
}

// TestDieWithParent_ChildDiesWithItsParent kills a process that started a
// child with DieWithParent, as a killed test run is, and requires the child
// to be gone within a few seconds (or a zombie no one has reaped yet).
func TestDieWithParent_ChildDiesWithItsParent(t *testing.T) {
	if _, err := exec.LookPath("sleep"); err != nil {
		t.Skip("no sleep binary")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	parent := exec.CommandContext(ctx, exe, "-test.run=^TestDieWithParent_OrphanParent$", "-test.v")
	parent.Env = append(os.Environ(), orphanParentEnv+"=1")
	out, err := parent.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = parent.Start(); err != nil {
		t.Fatal(err)
	}
	pid := 0
	for sc := bufio.NewScanner(out); sc.Scan(); {
		if rest, ok := strings.CutPrefix(sc.Text(), "child "); ok {
			if pid, err = strconv.Atoi(rest); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	if pid == 0 {
		_ = parent.Process.Kill()
		t.Fatal("the parent printed no child PID")
	}
	if !alive(pid) {
		t.Fatalf("child %d is not running before its parent is killed", pid)
	}
	_ = parent.Process.Kill()
	_ = parent.Wait()
	deadline := time.Now().Add(10 * time.Second)
	for alive(pid) {
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("child %d outlived its killed parent", pid)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// alive reports whether pid runs: it exists and is not a zombie.
func alive(pid int) bool {
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if errors.Is(err, os.ErrNotExist) || err != nil {
		return false
	}
	// The state follows the command name in parentheses.
	s := string(stat)
	i := strings.LastIndexByte(s, ')')
	return i < 0 || i+2 >= len(s) || s[i+2] != 'Z'
}
