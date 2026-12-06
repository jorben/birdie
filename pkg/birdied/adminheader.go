package birdied

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"text/tabwriter"
	"time"

	"github.com/jorben/birdie/internal/daemon/config"
	"github.com/jorben/birdie/internal/daemon/control"
	"github.com/jorben/birdie/pkg/api"
)

const adminHeaderUsage = `Usage:
  birdied admin-header list                         [--json]
  birdied admin-header add <name> [--header <Name>] [--json]
  birdied admin-header rotate <name>                [--json]
  birdied admin-header remove <name> [--revoke-keys] [--json]

These ask the running birdied through its control socket; it must be running.
add and rotate print the new value once, as one line "Name: value".
`

func runAdminHeader(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprint(stderr, adminHeaderUsage)
		if len(args) == 0 {
			return exitUsage
		}
		return 0
	}
	sub, args := args[0], args[1:]
	var cfg config.Config
	fs := flag.NewFlagSet("birdied admin-header "+sub, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, adminHeaderUsage); fs.PrintDefaults() }
	cfg.BindClient(fs, os.Getenv)
	asJSON := fs.Bool("json", false, "print JSON")
	header := fs.String("header", "", "header name for a new group (default "+config.DefaultAdminHeader+")")
	revoke := fs.Bool("revoke-keys", false, "remove: also revoke every API key this group issued")
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if err := cfg.Finish(); err != nil {
		fmt.Fprintln(stderr, "birdied:", err)
		return exitUsage
	}
	wantArgs := 1
	if sub == "list" {
		wantArgs = 0
	}
	if len(pos) != wantArgs || (sub != "add" && *header != "") || (sub != "remove" && *revoke) {
		fmt.Fprint(stderr, adminHeaderUsage)
		return exitUsage
	}
	c := control.NewClient(cfg.ControlSocket)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var err error
	switch sub {
	case "list":
		var out []api.AdminHeader
		if err = c.Do(ctx, http.MethodGet, "/admin-headers", nil, &out); err == nil {
			printHeaders(stdout, out, *asJSON)
		}
	case "add":
		var out api.AdminHeaderSecret
		if err = c.Do(ctx, http.MethodPost, "/admin-headers", api.AdminHeaderCreate{Name: pos[0], Header: *header}, &out); err == nil {
			printSecret(stdout, out, *asJSON)
		}
	case "rotate":
		var out api.AdminHeaderSecret
		if err = c.Do(ctx, http.MethodPost, "/admin-headers/"+url.PathEscape(pos[0])+"/rotate", nil, &out); err == nil {
			printSecret(stdout, out, *asJSON)
		}
	case "remove":
		var out api.AdminHeaderRemoved
		p := "/admin-headers/" + url.PathEscape(pos[0])
		if *revoke {
			p += "?revokeKeys=true"
		}
		if err = c.Do(ctx, http.MethodDelete, p, nil, &out); err == nil {
			printRemoved(stdout, out, *asJSON)
		}
	default:
		fmt.Fprintf(stderr, "birdied admin-header: unknown command %q\n\n%s", sub, adminHeaderUsage)
		return exitUsage
	}
	return reportControlError(stderr, err)
}

// reportControlError 打印经控制 socket 的错误，返回退出码。
func reportControlError(stderr io.Writer, err error) int {
	if err == nil {
		return 0
	}
	var ce *control.Error
	if errors.As(err, &ce) {
		fmt.Fprintf(stderr, "birdied: %s (%s)\n", ce.Message, ce.Code)
	} else {
		fmt.Fprintln(stderr, "birdied:", err)
	}
	return control.ExitCode(err)
}

func printJSON(w io.Writer, v any) {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func printHeaders(w io.Writer, hs []api.AdminHeader, asJSON bool) {
	if asJSON {
		printJSON(w, hs)
		return
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tNAME\tHEADER\tCREATED")
	for _, h := range hs {
		created := "-"
		if !h.CreatedAt.IsZero() {
			created = h.CreatedAt.Local().Format(time.DateTime)
		}
		name := h.Name
		if h.Env {
			name += " (from --admin-header)"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", h.ID, name, h.Header, created)
	}
	tw.Flush()
}

// printSecret 输出固定格式的一行 `Name: value`，方便桌面端（M2）和脚本解析。
func printSecret(w io.Writer, s api.AdminHeaderSecret, asJSON bool) {
	if asJSON {
		printJSON(w, s)
		return
	}
	fmt.Fprintf(w, "%s: %s\n", s.Header, s.Value)
}

func printRemoved(w io.Writer, r api.AdminHeaderRemoved, asJSON bool) {
	if asJSON {
		printJSON(w, r)
		return
	}
	fmt.Fprintf(w, "removed admin header group %q (%s)\n", r.AdminHeader.Name, r.AdminHeader.ID)
	for _, k := range r.RevokedKeys {
		fmt.Fprintf(w, "revoked API key %s (%s…)\n", k.Name, k.Prefix)
	}
}
