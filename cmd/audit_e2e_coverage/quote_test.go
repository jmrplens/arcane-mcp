// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"encoding/json"
	"testing"
)

// quote writes the record's strings as JSON, whatever a reason holds: a
// control character is escaped the JSON way (Go's quoting would write \x01,
// which no JSON reader accepts), and the value reads back unchanged.
func TestQuote_IsJSON(t *testing.T) {
	tests := []struct{ in, want string }{
		{"plain", `"plain"`},
		{"tab\there", `"tab\there"`},
		{"ctrl\x01", `"ctrl\u0001"`},
		// JSON's HTML escapes of < and &, the backslash spelled apart.
		{"a<b&c", `"a` + `\` + `u003cb` + `\` + `u0026c"`},
		{`quote " and \`, `"quote \" and \\"`},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got := quote(tt.in)
			if got != tt.want {
				t.Fatalf("quote(%q) = %s, want %s", tt.in, got, tt.want)
			}
			var back string
			if err := json.Unmarshal([]byte(got), &back); err != nil || back != tt.in {
				t.Fatalf("%s reads back as %q, %v", got, back, err)
			}
		})
	}
}
