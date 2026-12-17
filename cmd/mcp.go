package cmd

import (
	"context"
	"flag"
	"fmt"

	"github.com/nlink-jp/mcptool/serve"

	"github.com/nlink-jp/active-lens/core/platform"
	"github.com/nlink-jp/active-lens/internal/mcpserver"
)

// runMCP serves the record to an agent over stdio (ADR-0006) until the client
// closes the input. It takes no flags: it reads the config and the record every
// other command uses.
func runMCP(args []string, version string) error {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("mcp takes no arguments, got %q", fs.Arg(0))
	}
	dataDir, err := platform.DataDir()
	if err != nil {
		return err
	}
	cfgPath, err := platform.ConfigFilePath()
	if err != nil {
		return err
	}
	s, err := mcpserver.New(cfgPath, dataDir, version)
	if err != nil {
		return err
	}
	return serve.Run(context.Background(), s, serve.Options{})
}
