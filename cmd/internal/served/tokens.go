// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package served

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// modelTool is a tool definition as a client passes it to a model.
type modelTool struct {
	Name         string `json:"name"`
	Description  string `json:"description"`
	InputSchema  any    `json:"input_schema"`
	OutputSchema any    `json:"output_schema,omitempty"`
}

// ModelDefinitions is tools as JSON the way a client passes them to a
// model: name, description, input schema and output schema (the shape of
// Anthropic's and OpenAI's tool definitions, with the output schema MCP
// adds). Titles, annotations and icons are display data and are left out.
func ModelDefinitions(tools []*mcp.Tool) ([]byte, error) {
	model := make([]modelTool, 0, len(tools))
	for _, t := range tools {
		model = append(model, modelTool{Name: t.Name, Description: t.Description, InputSchema: t.InputSchema, OutputSchema: t.OutputSchema})
	}
	data, err := json.Marshal(model)
	if err != nil {
		return nil, fmt.Errorf("encode the tool definitions: %w", err)
	}
	return data, nil
}

// piece is one pre-tokenization piece, the way BPE tokenizers split text
// before merging: a run of ASCII letters, of digits, of other non-space
// characters (each with the space before it), or of whitespace.
var piece = regexp.MustCompile(` ?[A-Za-z]+| ?\d+|\s+| ?[^\sA-Za-z0-9]+`)

// tokenScale corrects the piece count to tokens.
const tokenScale = 0.893

// EstimateTokens approximates how many tokens a model's tokenizer makes of
// s, without a tokenizer: every piece costs ceil(letters/8), ceil(digits/3),
// ceil(symbols/4) or one per whitespace run, and the sum is scaled by
// tokenScale. It was calibrated on 2026-10-20 against tiktoken's cl100k_base
// and o200k_base (the mean of the two) on the three surfaces' model payloads
// and twelve English and Spanish site pages: within 2% on the payloads and
// 7% on the pages. Claude's tokenizer is not public; its counts for English
// and JSON are of the same order.
func EstimateTokens(s string) int {
	n := 0
	for _, p := range piece.FindAllString(s, -1) {
		word := strings.TrimPrefix(p, " ")
		switch {
		case word == "" || strings.TrimSpace(word) == "":
			n++
		case isLetter(word[0]):
			n += ceilDiv(len(word), 8)
		case word[0] >= '0' && word[0] <= '9':
			n += ceilDiv(len(word), 3)
		default:
			n += ceilDiv(len(word), 4)
		}
	}
	return int(math.Round(float64(n) * tokenScale))
}

func isLetter(b byte) bool { return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' }

func ceilDiv(a, b int) int { return (a + b - 1) / b }
