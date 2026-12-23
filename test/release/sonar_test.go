// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package release

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// makeRecipe returns the commands of a Makefile target's recipe, without the
// leading tab or the @ that silences make's echo.
func makeRecipe(t *testing.T, target string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	in := false
	for line := range strings.SplitSeq(string(b), "\n") {
		switch {
		case strings.HasPrefix(line, target+":"):
			in = true
		case in && strings.HasPrefix(line, "\t"):
			out = append(out, strings.TrimPrefix(strings.TrimPrefix(line, "\t"), "@"))
		case in:
			return out
		}
	}
	return out
}

// TestSonarWorkflow_CoverageIsMakeCover holds sonar.yml's written-out
// coverage step to the Makefile's cover recipe: the job holds SONAR_TOKEN,
// so cmd/audit_workflow_pins refuses make there (D44), and a copy nothing
// checked would let Sonar measure something make cover no longer does.
func TestSonarWorkflow_CoverageIsMakeCover(t *testing.T) {
	recipe := makeRecipe(t, "cover")
	if len(recipe) == 0 {
		t.Fatal("the Makefile has no cover recipe")
	}
	var wf workflow
	load(t, ".github/workflows/sonar.yml", &wf)
	var found bool
	for _, job := range wf.Jobs {
		for _, s := range job.Steps {
			if s.Name != "Coverage (as make cover)" {
				continue
			}
			found = true
			got := strings.Split(strings.TrimRight(s.Run, "\n"), "\n")
			if !slices.Equal(got, recipe) {
				t.Errorf("sonar.yml's coverage step runs\n%q\nbut make cover runs\n%q", got, recipe)
			}
		}
	}
	if !found {
		t.Error(`sonar.yml has no "Coverage (as make cover)" step`)
	}
}

func TestMakeRecipe_StopsAtTheNextTarget(t *testing.T) {
	if got := makeRecipe(t, "cover"); len(got) != 2 || !strings.HasPrefix(got[0], "go test ./...") {
		t.Errorf("cover recipe %q", got)
	}
	if got := makeRecipe(t, "no-such-target"); got != nil {
		t.Errorf("a missing target gave %q", got)
	}
}
