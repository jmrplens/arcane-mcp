// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Command pluginregistry serves a directory over HTTPS: the plugin registry
// of the live plugin scenarios (test/e2e/suite/plugin_v350_test.go), whose
// index.json lists only this project's own test plugin. Arcane reads plugin
// registries over HTTPS alone, and the suite uses no registry of the
// internet.
//
// usage: pluginregistry <directory> <certificate.pem> <key.pem>
package main

import (
	"log"
	"net/http"
	"os"
	"time"
)

func main() {
	if len(os.Args) != 4 {
		log.Fatal("usage: pluginregistry <directory> <certificate.pem> <key.pem>")
	}
	server := &http.Server{
		Addr:              ":443",
		Handler:           http.FileServer(http.Dir(os.Args[1])),
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Fatal(server.ListenAndServeTLS(os.Args[2], os.Args[3]))
}
