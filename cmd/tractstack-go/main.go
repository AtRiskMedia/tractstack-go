// Package main is the entry point for the tractstack-go application server.
package main

import (
	"flag"
	"log"

	"github.com/AtRiskMedia/tractstack-go/internal/application/startup"
)

func main() {
	rebuildFTS := flag.Bool("rebuild-fts", false, "rebuild the search tables of every active tenant from the saved content, then exit")
	flag.Parse()

	if *rebuildFTS {
		if err := startup.RebuildFTS(); err != nil {
			log.Fatalf("Search rebuild failed:\n%v", err)
		}
		return
	}

	if err := startup.Initialize(); err != nil {
		log.Fatalf("Application startup failed: %v", err)
	}
	log.Println("Application has shut down gracefully.")
}
