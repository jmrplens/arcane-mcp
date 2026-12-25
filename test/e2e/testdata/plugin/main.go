// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Command plugin is the Arcane plugin the live plugin scenarios install
// (test/e2e/suite/plugin_v350_test.go builds and packages it). It is this
// project's own code with the standard library only, and it does nothing but
// answer and keep a journal: one line per start, command and hook, in the
// file "journal" of the directory Arcane runs it in (data/plugins/<id>). The
// journal says what really ran, whatever a call answered.
//
// Arcane and a plugin exchange one JSON object per line over stdin and
// stdout (types/plugin/protocol.go at v3.5.0): "start" is answered with
// "ready", and "invoke" with "result" under the same id.
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// maxLine is the longest line Arcane sends (types/plugin/protocol.go).
const maxLine = 8 << 20

type invocation struct {
	Params map[string]any `json:"params"`
	Hook   string         `json:"hook"`
	Method string         `json:"method"`
}

type message struct {
	Data   map[string]any `json:"data"`
	Invoke *invocation    `json:"invoke,omitempty"`
	Kind   string         `json:"kind"`
	ID     uint64         `json:"id"`
}

func main() {
	if err := serve(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "test plugin:", err)
		os.Exit(1)
	}
}

func serve(in io.Reader, out io.Writer) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(nil, maxLine)
	enc := json.NewEncoder(out)
	for scanner.Scan() {
		var msg message
		if err := json.Unmarshal(scanner.Bytes(), &msg); err != nil {
			return fmt.Errorf("read a message: %w", err)
		}
		reply := message{Kind: "ready"}
		switch {
		case msg.Kind == "start":
			if err := record("start"); err != nil {
				return err
			}
		case msg.Kind == "invoke" && msg.Invoke != nil:
			reply = message{Kind: "result", ID: msg.ID, Data: answer(*msg.Invoke)}
		default:
			continue
		}
		if err := enc.Encode(reply); err != nil {
			return fmt.Errorf("answer: %w", err)
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read stdin: %w", err)
	}
	return nil
}

// answer records the invocation and returns its result: journal reads the
// journal, check fails, any other command echoes its parameters.
func answer(call invocation) map[string]any {
	line := "command " + call.Method
	if call.Hook != "" {
		line = "hook " + call.Hook
	}
	if call.Method == "journal" {
		data, err := os.ReadFile("journal")
		if err != nil {
			return map[string]any{"error": err.Error()}
		}
		return map[string]any{"lines": strings.Fields(strings.ReplaceAll(strings.TrimSpace(string(data)), " ", ":"))}
	}
	if err := record(line); err != nil {
		return map[string]any{"error": err.Error()}
	}
	if call.Method == "check" {
		return map[string]any{"error": "the test plugin's check never works"}
	}
	if call.Hook != "" {
		return map[string]any{}
	}
	return map[string]any{"method": call.Method, "params": call.Params}
}

func record(line string) error {
	f, err := os.OpenFile("journal", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("open the journal: %w", err)
	}
	_, err = fmt.Fprintln(f, line)
	if err = errors.Join(err, f.Close()); err != nil {
		return fmt.Errorf("write the journal: %w", err)
	}
	return nil
}
