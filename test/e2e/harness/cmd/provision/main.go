// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Command provision prepares the e2e estate started by test/e2e/scripts/up.sh.
//
// It runs in two passes because the agents' tokens are minted by the manager:
//
//	provision register   wait for the managers, log in, create an API key on
//	                     each, register the agent environments on manager a,
//	                     and write the estate file plus the agent env file
//	                     (the enrollment tokens docker compose starts the
//	                     agents with).
//	provision await      once the agents run: wait until every environment
//	                     is online and answers a container listing.
//
// Defaults match docker-compose.yml; every flag can be overridden.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/jmrplens/arcane-mcp/v3/test/e2e/estate"
)

func main() {
	if err := run(context.Background(), os.Args[1:], os.Stderr); err != nil {
		log.SetFlags(0)
		log.Fatalf("provision: %v", err)
	}
}

type options struct {
	estatePath    string
	agentEnvPath  string
	managerA      string
	managerB      string
	username      string
	password      string
	timeout       time.Duration
	trivyInsecure bool
}

func envOr(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func parseArgs(args []string, stderr io.Writer) (string, options, error) {
	if len(args) == 0 || (args[0] != "register" && args[0] != "await") {
		return "", options{}, errors.New("usage: provision register|await [flags]")
	}
	cmd := args[0]
	fs := flag.NewFlagSet("provision "+cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	var o options
	fs.StringVar(&o.estatePath, "estate", estate.DefaultPath("."), "estate file to write (register) or read (await); env "+estate.EnvVar)
	fs.StringVar(&o.agentEnvPath, "agent-env", envOr("ARCANE_E2E_AGENT_ENV", ".edge.env"), "agent token env file for docker compose --env-file")
	fs.StringVar(&o.managerA, "manager-a", "http://127.0.0.1:"+envOr("E2E_ARCANE_A_PORT", "13552"), "base URL of manager a")
	fs.StringVar(&o.managerB, "manager-b", "http://127.0.0.1:"+envOr("E2E_ARCANE_B_PORT", "13553"), "base URL of manager b (empty to skip)")
	fs.StringVar(&o.username, "username", estate.DefaultAdminUsername, "administrator username")
	fs.StringVar(&o.password, "password", estate.DefaultAdminPassword, "administrator password")
	fs.DurationVar(&o.timeout, "timeout", 3*time.Minute, "overall deadline")
	fs.BoolVar(&o.trivyInsecure, "trivy-insecure", os.Getenv("E2E_TRIVY_INSECURE") == "true", "await: let Trivy skip TLS verification (TLS-intercepting networks only); env E2E_TRIVY_INSECURE=true")
	if err := fs.Parse(args[1:]); err != nil {
		return "", options{}, fmt.Errorf("provision %s: %w", cmd, err)
	}
	if fs.NArg() != 0 {
		return "", options{}, fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	if o.managerA == "" {
		return "", options{}, errors.New("-manager-a is required")
	}
	return cmd, o, nil
}

func run(ctx context.Context, args []string, stderr io.Writer) error {
	cmd, o, err := parseArgs(args, stderr)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, o.timeout)
	defer cancel()

	logger := log.New(stderr, "provision: ", 0)
	httpClient := &http.Client{Timeout: 30 * time.Second}
	start := time.Now()

	switch cmd {
	case "register":
		return register(ctx, o, httpClient, logger, start)
	case "await":
		return await(ctx, o, httpClient, logger, start)
	}
	return nil
}

// register registers the estate's environments and writes the agent env
// file and the estate file.
func register(ctx context.Context, o options, httpClient *http.Client, logger *log.Logger, start time.Time) error {
	targets := []estate.ManagerTarget{{Name: estate.ManagerA, BaseURL: o.managerA, Legs: estate.DefaultAgentLegs}}
	if o.managerB != "" {
		targets = append(targets, estate.ManagerTarget{Name: estate.ManagerB, BaseURL: o.managerB})
	}
	built, tokens, err := estate.Register(ctx, estate.RegisterOptions{ // #nosec G101 -- credentials come from flags, defaulting to the estate's seeded admin (ARCANE_DEFAULT_ADMIN_PASSWORD in docker-compose.yml).
		Managers:   targets,
		Username:   o.username,
		Password:   o.password,
		APIKeyName: "arcane-mcp-e2e",
		HTTP:       httpClient,
		Logf:       logger.Printf,
	})
	if err != nil {
		return fmt.Errorf("register: %w", err)
	}
	if err = estate.WriteAgentEnv(o.agentEnvPath, tokens); err != nil {
		return fmt.Errorf("write agent env file: %w", err)
	}
	if err = built.Save(o.estatePath); err != nil {
		return fmt.Errorf("write estate: %w", err)
	}
	logger.Printf("registered in %s; wrote %s and %s", time.Since(start).Round(time.Millisecond), o.estatePath, o.agentEnvPath)
	return nil
}

// await waits until every environment of the saved estate is online.
func await(ctx context.Context, o options, httpClient *http.Client, logger *log.Logger, start time.Time) error {
	saved, err := estate.Load(o.estatePath)
	if err != nil {
		return fmt.Errorf("await: %w", err)
	}
	if err = estate.Await(ctx, saved, estate.AwaitOptions{
		HTTP:     httpClient,
		Logf:     logger.Printf,
		Settings: estate.Settings(o.trivyInsecure),
	}); err != nil {
		return fmt.Errorf("await: %w", err)
	}
	logger.Printf("every environment online after %s", time.Since(start).Round(time.Millisecond))
	return nil
}
