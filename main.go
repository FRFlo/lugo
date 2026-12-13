package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/FRFlo/lugo/localization"
	"github.com/FRFlo/lugo/lsp"
	"github.com/FRFlo/lugo/mcpserver"
)

// Version specifies the current build version of the Lugo binary.
var Version = "dev"

func parseCLI(args []string, name, locale string, output io.Writer) (string, int) {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(output)
	flags.Usage = func() {
		fmt.Fprintf(flags.Output(), localization.Message(locale, "cli.usage"), name)
		localization.PrintFlagDefaults(flags, locale)
	}
	ci := flags.String("ci", "", localization.Message(locale, "cli.ci_help"))
	if code := localization.ParseFlags(flags, args, locale); code >= 0 {
		return "", code
	}
	return *ci, -1
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "--mcp" {
		root := "."
		if len(os.Args) > 2 {
			root = os.Args[2]
		}
		if len(os.Args) > 3 {
			fmt.Fprintln(os.Stderr, localization.Message(os.Getenv("LUGO_MCP_LOCALE"), "cli.mcp_usage"))
			os.Exit(2)
		}
		if err := mcpserver.Run(root); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "--live-agent" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		code := runLiveAgent(ctx, os.Args[2:], os.Getenv("LUGO_MCP_LOCALE"), os.Stderr)
		stop()
		os.Exit(code)
	}
	ciFlag, exitCode := parseCLI(os.Args[1:], os.Args[0], os.Getenv("LUGO_MCP_LOCALE"), os.Stderr)
	if exitCode >= 0 {
		os.Exit(exitCode)
	}

	tel, err := lsp.InitTelemetry(Version)
	if err != nil {
		// We don't want to crash the LSP just because telemetry failed to init
		// Initialization errors can contain a user-configured journal path, so do
		// not expose their raw text on the process transport.
		fmt.Fprintln(os.Stderr, localization.Message(os.Getenv("LUGO_MCP_LOCALE"), "cli.telemetry_failed"))
	} else if tel != nil {
		defer tel.Close()
	}

	defer func() {
		if r := recover(); r != nil {
			lsp.CapturePanic(r, "main")
			// Persist the local envelope before re-panicking. The deferred Close
			// below also gives PostHog its configured bounded shutdown flush.
			lsp.FlushTelemetry()
			panic(r) // Re-panic to retain original behavior
		}
	}()

	server := lsp.NewServer(Version)

	if ciFlag != "" {
		// os.Exit skips defers, so CI must explicitly flush and close telemetry.
		code := server.RunCI(ciFlag)
		if tel != nil {
			_ = tel.Flush()
			tel.Close()
		}
		os.Exit(code)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		<-ctx.Done()

		_ = os.Stdin.Close()
	}()

	err = server.Start()
	if err != nil {
		panic(err)
	}
}
