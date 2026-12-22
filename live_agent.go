package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net"
	"os"

	"github.com/FRFlo/lugo/live"
	"github.com/FRFlo/lugo/live/agent"
	"github.com/FRFlo/lugo/live/features"
	"github.com/FRFlo/lugo/localization"
)

const liveAgentTokenEnv = "LUGO_LIVE_AGENT_TOKEN"

// runLiveAgent serves the Local live actions of this computer for a main Lugo
// on another one. It returns the process exit code.
func runLiveAgent(ctx context.Context, args []string, locale string, output io.Writer) int {
	flags := flag.NewFlagSet("lugo --live-agent", flag.ContinueOnError)
	flags.SetOutput(output)
	flags.Usage = func() {
		fmt.Fprintln(output, localization.Message(locale, "cli.live_agent_usage"))
		localization.PrintFlagDefaults(flags, locale)
	}
	listen := flags.String("listen", "", localization.Message(locale, "cli.live_agent_listen"))
	cert := flags.String("tls-cert", "", localization.Message(locale, "cli.live_agent_tls_cert"))
	key := flags.String("tls-key", "", localization.Message(locale, "cli.live_agent_tls_key"))
	if code := localization.ParseFlags(flags, args, locale); code >= 0 {
		return code
	}
	if flags.NArg() != 0 || *listen == "" {
		flags.Usage()
		return 2
	}
	token := os.Getenv(liveAgentTokenEnv)
	if len(token) < agent.MinTokenLength {
		fmt.Fprintf(output, localization.Message(locale, "cli.live_agent_token_short")+"\n", liveAgentTokenEnv, agent.MinTokenLength)
		return 2
	}
	options := agent.Options{Addr: *listen, Token: token, CertFile: *cert, KeyFile: *key}
	if err := options.Check(); err != nil {
		fmt.Fprintln(output, err)
		return 2
	}
	config, err := live.LoadConfig()
	if err != nil {
		fmt.Fprintln(output, err)
		return 1
	}
	if config == nil {
		fmt.Fprintf(output, localization.Message(locale, "cli.live_agent_no_config")+"\n", live.ConfigEnv)
		return 2
	}
	env, err := features.StartAgent(ctx, config)
	if err != nil {
		fmt.Fprintln(output, err)
		return 1
	}
	err = agent.Run(ctx, env, options, func(addr net.Addr) {
		fmt.Fprintf(output, localization.Message(locale, "cli.live_agent_ready")+"\n", addr)
	})
	if err != nil {
		fmt.Fprintln(output, err)
		return 1
	}
	return 0
}
