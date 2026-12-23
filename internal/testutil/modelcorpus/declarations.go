// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package modelcorpus

// promptDeclaration records why one answer literal a case's own text
// carries is not coaching: the case cannot ask for what it asks without
// that word. The prompt audit judges a literal by its spelling alone, so it
// cannot tell a case that hands its answer over from one whose request is
// the literal; the honest thing to do with the second kind is to write down
// which it is, with the reason, where the next reader can disagree.
//
// The bar for an entry: the rewrite that would remove the literal was tried
// and either changed what the case measures or produced a sentence nobody
// would send.
type promptDeclaration struct {
	Case   string
	Value  string
	Reason string
}

// declaredPromptFindings are the case-site findings the audit accepts.
var declaredPromptFindings = []promptDeclaration{
	{
		Case:  "S-02",
		Value: "displayName",
		Reason: `the case asks to change what Arcane calls a user's "display name", which is
the English name of the field in Arcane's own UI. Every rewrite ("the name shown for
the user", "how the user appears") is vaguer and could equally mean the username, which
would change the case from "find and update" into "guess which field".`,
	},
}

// covers reports whether the declaration answers a finding.
func (d promptDeclaration) covers(caseID, value string) bool {
	return d.Case == caseID && d.Value == value
}
