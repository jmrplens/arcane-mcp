// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package individual

import (
	"fmt"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// OutputSchema is the output schema the individual tool of spec declares
// under policy: the action's own (toolutil.ActionSpec.OutputSchema, the
// operation's relaxed schema or the shape arcane-mcp builds), on every
// tool, in safe mode too (a preview answers IsError), as gitlab-mcp-server
// declares one on every individual tool (D59). Nil only with output
// schemas turned off (ARCANE_MCP_OUTPUT_SCHEMAS=off). An action without one
// is refused: projecting it would declare a tool whose results nothing
// describes.
func OutputSchema(spec *toolutil.ActionSpec, policy toolutil.Policy) (map[string]any, error) {
	if policy.NoOutputSchemas {
		return nil, nil //nolint:nilnil // no schema is the off switch, not an error
	}
	if spec.OutputSchema == nil {
		return nil, fmt.Errorf("individual tool %q output schema is required", actionToolName(spec))
	}
	return spec.OutputSchema, nil
}
