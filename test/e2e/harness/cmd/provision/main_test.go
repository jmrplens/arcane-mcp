// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"io"
	"strings"
	"testing"
	"time"
)

func TestParseArgs(t *testing.T) {
	t.Setenv("E2E_ARCANE_A_PORT", "")
	t.Setenv("E2E_ARCANE_B_PORT", "23553")
	t.Setenv("E2E_TRIVY_INSECURE", "true")
	cmd, o, err := parseArgs([]string{"register", "-estate", "/tmp/e.json", "-timeout", "10s"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if cmd != "register" || o.estatePath != "/tmp/e.json" || o.timeout != 10*time.Second {
		t.Errorf("parsed %q %+v", cmd, o)
	}
	if o.managerA != "http://127.0.0.1:13552" || o.managerB != "http://127.0.0.1:23553" {
		t.Errorf("manager URLs = %q, %q", o.managerA, o.managerB)
	}
	if !o.trivyInsecure {
		t.Error("E2E_TRIVY_INSECURE=true not honored")
	}
}

func TestParseArgsRejects(t *testing.T) {
	for _, args := range [][]string{nil, {"provision"}, {"await", "extra"}, {"register", "-manager-a", ""}, {"await", "-nope"}} {
		if _, _, err := parseArgs(args, io.Discard); err == nil {
			t.Errorf("parseArgs(%v) should fail", args)
		}
	}
	_, _, err := parseArgs(nil, io.Discard)
	if !strings.Contains(err.Error(), "usage") {
		t.Errorf("error = %v, want usage", err)
	}
}
