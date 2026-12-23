// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

package suite

import (
	"strings"
	"time"
)

// The job scenarios are TestJob_V3 in job_v3_test.go. The helpers below are
// shared with the backup and registry scenarios.

// platformRunTerminal waits for a job run to finish and returns it.
func platformRunTerminal(t *T, envID, jobID, runID string) map[string]any {
	t.Helper()
	var run map[string]any
	t.Eventually(90*time.Second, "job run "+jobID+"/"+runID+" to finish", func() bool {
		run = t.Must("job.get_run", map[string]any{"environmentId": envID, "jobId": jobID, "runId": runID})
		switch Str(run, "status") {
		case "succeeded", "failed", "skipped", "canceled", "partial":
			return true
		}
		return false
	})
	return run
}

// platformUUID derives a stable, valid UUID (v4 layout) from a label.
func platformUUID(label string) string {
	var h [16]byte
	for i, c := range []byte(label + "-" + runID) {
		h[i%16] = h[i%16]*31 + c
	}
	h[6] = h[6]&0x0f | 0x40
	h[8] = h[8]&0x3f | 0x80
	const hex = "0123456789abcdef"
	var b strings.Builder
	for i, x := range h {
		if i == 4 || i == 6 || i == 8 || i == 10 {
			b.WriteByte('-')
		}
		b.WriteByte(hex[x>>4])
		b.WriteByte(hex[x&0xf])
	}
	return b.String()
}
