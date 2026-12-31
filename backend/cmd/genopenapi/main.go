package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/payhex/payhex/backend/internal/httpapi"
)

func main() {
	spec := flag.String("spec", "public", "which OpenAPI spec to emit: public or admin")
	outPath := flag.String("out", "", "output JSON file path (required)")
	flag.Parse()

	if *outPath == "" {
		fmt.Fprintln(os.Stderr, "error: -out path is required")
		os.Exit(1)
	}

	var doc any
	switch *spec {
	case "public":
		_, hapi := httpapi.NewPublicRouter(httpapi.Dependencies{})
		doc = hapi.OpenAPI()
	case "admin":
		_, hapi := httpapi.NewAdminRouter(httpapi.Dependencies{})
		doc = hapi.OpenAPI()
	default:
		fmt.Fprintf(os.Stderr, "unknown -spec %q (expected public or admin)\n", *spec)
		os.Exit(1)
	}

	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		fmt.Fprintf(os.Stderr, "marshal openapi: %v\n", err)
		os.Exit(1)
	}
	if err := os.MkdirAll(filepath.Dir(*outPath), 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "mkdir: %v\n", err)
		os.Exit(1)
	}
	if err := os.WriteFile(*outPath, append(b, '\n'), 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "write %s: %v\n", *outPath, err)
		os.Exit(1)
	}
}
