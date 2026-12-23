// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import "testing"

// getAction offers <domain>.<prefix>get only for an action <prefix>list.
// An action that does not end in list gets no prefix candidate, even when
// its related actions name <domain>.<action>get; otherwise only
// <domain>.get counts.
func TestGetAction_OnlyListActionsTakeThePrefix(t *testing.T) {
	tests := []struct {
		name string
		spec ActionSpec
		want string
	}{
		{
			name: "prefixed list takes prefixed get",
			spec: ActionSpec{ID: "image.build_list", Domain: "image", Action: "build_list", RelatedActions: []string{"image.build_get", "image.get"}},
			want: "image.build_get",
		},
		{
			name: "plain list takes domain get",
			spec: ActionSpec{ID: "x.list", Domain: "x", Action: "list", RelatedActions: []string{"x.get"}},
			want: "x.get",
		},
		{
			name: "non list action gets no prefixed candidate",
			spec: ActionSpec{ID: "x.history", Domain: "x", Action: "history", RelatedActions: []string{"x.historyget"}},
			want: "",
		},
		{
			name: "non list action falls back to domain get",
			spec: ActionSpec{ID: "x.history", Domain: "x", Action: "history", RelatedActions: []string{"x.historyget", "x.get"}},
			want: "x.get",
		},
		{
			name: "get is not its own get",
			spec: ActionSpec{ID: "x.get", Domain: "x", Action: "get", RelatedActions: []string{"x.get"}},
			want: "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := getAction(&tt.spec); got != tt.want {
				t.Fatalf("getAction(%s) = %q, want %q", tt.spec.ID, got, tt.want)
			}
		})
	}
}
