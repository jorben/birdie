package birdied

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/jorben/birdie/internal/daemon/config"
	"github.com/jorben/birdie/internal/daemon/control"
	"github.com/jorben/birdie/pkg/api"
)

const pluginsUsage = `Usage:
  birdied plugins list                       [--json]
  birdied plugins confirm <module>@<version> [--json]

These ask the running birdied through its control socket; it must be running.
A plugin built into birdied serves nothing until its owner confirms its module
(the desktop app, this command, or BIRDIE_TRUSTED_PLUGINS="module@version ...").
A plugin runs inside birdied with all of birdied's rights: it can read every
request, reply and stored credential. Confirm only plugins you trust.
`

func runPlugins(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprint(stderr, pluginsUsage)
		if len(args) == 0 {
			return exitUsage
		}
		return 0
	}
	sub, args := args[0], args[1:]
	var cfg config.Config
	fs := flag.NewFlagSet("birdied plugins "+sub, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, pluginsUsage); fs.PrintDefaults() }
	cfg.BindClient(fs, os.Getenv)
	asJSON := fs.Bool("json", false, "print JSON")
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if err := cfg.Finish(); err != nil {
		fmt.Fprintln(stderr, "birdied:", err)
		return exitUsage
	}
	c := control.NewClient(cfg.ControlSocket)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	switch sub {
	case "list":
		if len(pos) != 0 {
			fmt.Fprint(stderr, pluginsUsage)
			return exitUsage
		}
		var out []api.Plugin
		if err := c.Do(ctx, http.MethodGet, "/plugins", nil, &out); err != nil {
			return reportControlError(stderr, err)
		}
		printPlugins(stdout, out, *asJSON)
		return 0
	case "confirm":
		if len(pos) != 1 {
			fmt.Fprint(stderr, pluginsUsage)
			return exitUsage
		}
		mod, ver, ok := strings.Cut(pos[0], "@")
		if !ok || mod == "" || ver == "" {
			fmt.Fprintf(stderr, "birdied plugins confirm: %q is not <module>@<version>; see `birdied plugins list`\n", pos[0])
			return exitUsage
		}
		var all []api.Plugin
		if err := c.Do(ctx, http.MethodGet, "/plugins", nil, &all); err != nil {
			return reportControlError(stderr, err)
		}
		var ids []string
		for _, p := range all {
			if p.Module == mod {
				ids = append(ids, p.ID)
			}
		}
		if len(ids) == 0 {
			fmt.Fprintf(stderr, "birdied: no plugin of module %s is built into the running birdied; see `birdied plugins list`\n", mod)
			return 1
		}
		var confirmed []api.Plugin
		for _, id := range ids {
			var p api.Plugin
			if err := c.Do(ctx, http.MethodPut, "/plugins/"+url.PathEscape(id), api.PluginUpdate{Confirm: &api.PluginConfirm{Module: mod, Version: ver}}, &p); err != nil {
				return reportControlError(stderr, err)
			}
			confirmed = append(confirmed, p)
		}
		if *asJSON {
			printJSON(stdout, confirmed)
		} else {
			for _, p := range confirmed {
				fmt.Fprintf(stdout, "confirmed plugin %s (%s@%s): %s\n", p.ID, p.Module, p.Version, p.Status)
			}
		}
		return 0
	}
	fmt.Fprintf(stderr, "birdied plugins: unknown command %q\n\n%s", sub, pluginsUsage)
	return exitUsage
}

func printPlugins(w io.Writer, ps []api.Plugin, asJSON bool) {
	if asJSON {
		printJSON(w, ps)
		return
	}
	if len(ps) == 0 {
		fmt.Fprintln(w, "no plugins are built into this birdied")
		return
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tMODULE\tVERSION\tSTATUS\tCONFIRMED BY\tACCOUNTS")
	for _, p := range ps {
		by := p.ConfirmedBy
		if by == "" {
			by = "-"
		}
		status := p.Status
		if p.PreviousVersion != "" {
			status += " (was " + p.PreviousVersion + ")"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%d\n", p.ID, p.Module, p.Version, status, by, p.Accounts)
	}
	tw.Flush()
}
