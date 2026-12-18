// Command kizuki is the CLI entrypoint for KIZUKI.
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/utkarshjain1338-hub/KIZUKI/internal/cli"
	"github.com/utkarshjain1338-hub/KIZUKI/internal/config"
)

func main() {
	cfg, err := config.LoadDefault(config.Overrides{})
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", err)
		os.Exit(cli.ExitUsage)
	}
	code := cli.Run(context.Background(), cfg, os.Args[1:], os.Stdout, os.Stderr)
	os.Exit(code)
}
