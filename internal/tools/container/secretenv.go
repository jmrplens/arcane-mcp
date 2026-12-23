// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package container

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/jmrplens/arcane-mcp/v3/internal/toolutil"
)

// getInput is the input of container.get: its operation's parameters and
// includeSecretValues, an argument of this server that is never sent.
type getInput struct {
	EnvironmentID       string `json:"environmentId,omitempty" jsonschema:"Environment ID. Optional: defaults to the server's configured environment (ARCANE_ENVIRONMENT_ID, \"0\" is Arcane's local Docker environment)."`
	ContainerID         string `json:"containerId" jsonschema:"Container ID"`
	IncludeSecretValues bool   `json:"includeSecretValues,omitempty" jsonschema:"Return the values hidden in config.env."`
}

func getSchema() map[string]any {
	s := toolutil.SchemaFor[getInput]()
	s["additionalProperties"] = false
	return s
}

// withoutSecretEnv runs an action that answers a container's details
// (container.get, container.edit and container.redeploy) and hides the
// values of config.env that Arcane marks as secret, unless the call passes
// includeSecretValues, which only container.get accepts.
func withoutSecretEnv(ctx context.Context, deps *toolutil.Deps, spec *toolutil.ActionSpec, args map[string]any) (*toolutil.Result, error) {
	res, err := toolutil.ExecuteREST(ctx, deps, spec, args)
	if err != nil {
		return nil, err
	}
	if args["includeSecretValues"] != true {
		hideSecretEnv(res.Data)
	}
	return res, nil
}

// hideSecretEnv replaces the values of every config.env entry whose key
// secretEnvKeys names, in the details and in each environment's own answer
// (environments[].data), and says in secretEnvNote how many. Without the
// list, as before Arcane v3.4.1, it changes nothing: an answer cannot tell
// "none is secret" from "this Arcane does not say".
func hideSecretEnv(data map[string]any) {
	n := hideMarked(data)
	environments, _ := data["environments"].([]any)
	for _, e := range environments {
		environment, _ := e.(map[string]any)
		details, _ := environment["data"].(map[string]any)
		n += hideMarked(details)
	}
	if n > 0 {
		data[toolutil.SecretEnvNote] = fmt.Sprintf("Values hidden in config.env: %d, of variables that secretEnvKeys names. To read them, call container.get with includeSecretValues true. Nothing else is hidden: the command, the healthcheck and its output, and the labels are as Arcane sent them, even where they repeat one.", n)
	}
}

// hideMarked hides one container's marked values in place and returns how
// many. The key is cut at the first "=", as Arcane does to build the list
// (pkg/projects/runtime_env.go RuntimeGlobalEnvKeys, v3.4.2). An entry
// without a value has nothing to hide and stays.
func hideMarked(details map[string]any) int {
	keys, _ := details["secretEnvKeys"].([]any)
	config, _ := details["config"].(map[string]any)
	env, _ := config["env"].([]any)
	n := 0
	for i, item := range env {
		entry, _ := item.(string)
		key, value, _ := strings.Cut(entry, "=")
		if value == "" || !slices.Contains(keys, any(key)) {
			continue
		}
		env[i] = key + "=" + toolutil.HiddenSecretValue
		n++
	}
	return n
}
