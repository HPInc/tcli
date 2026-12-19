// Copyright (c) 2025-2026 HP Development Company, L.P.
// SPDX-License-Identifier: MIT

// petstore_local starts the in-memory Petstore used by the integration tests.
package main

import (
	"flag"
	"fmt"
	"os"
	"os/signal"

	"github.com/hpinc/tcli/internal/petstoretest"
)

func main() {
	indexDelay := flag.Duration("index_delay", 0,
		"how long after addPet a pet appears in findByStatus, e.g. 8s")
	flag.Parse()
	server := petstoretest.NewServerWithIndexDelay(*indexDelay)
	defer server.Close()
	fmt.Printf("Petstore listening at %s/v2\n", server.URL)
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	<-stop
}
