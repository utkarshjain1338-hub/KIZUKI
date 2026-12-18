// Package cli implements KIZUKI's thin, business-logic-free command-line interface.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/utkarshjain1338-hub/KIZUKI/internal/config"
	"github.com/utkarshjain1338-hub/KIZUKI/internal/ipc"
	"github.com/utkarshjain1338-hub/KIZUKI/internal/security"
	"github.com/utkarshjain1338-hub/KIZUKI/internal/session"
)

// Exit codes matching docs/architecture/LLD.md §9.3.
const (
	ExitOK          = 0
	ExitGeneral     = 1
	ExitUsage       = 2
	ExitUnreachable = 3
	ExitPolicy      = 4
	ExitConflict    = 5
	ExitConfirmReq  = 6
)

// Run executes the CLI with the given arguments and writes output to stdout/stderr.
func Run(ctx context.Context, cfg config.Config, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("kizuki", flag.ContinueOnError)
	fs.SetOutput(stderr)
	jsonOut := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return ExitUsage
	}

	rest := fs.Args()
	if len(rest) == 0 {
		printUsage(stdout)
		return ExitUsage
	}

	client := ipc.NewClient(cfg.Paths.ControlSocketPath)
	cmd := rest[0]
	sub := rest[1:]

	switch cmd {
	case "init":
		return runInit(cfg, *jsonOut, stdout, stderr)
	case "status":
		return runGet(ctx, client, "/v1/health", *jsonOut, stdout, stderr, func(raw json.RawMessage) {
			var h ipc.HealthResponse
			_ = json.Unmarshal(raw, &h)
			_, _ = fmt.Fprintf(stdout, "kizukid: %s (uptime=%ds, db_ok=%v, ai=%s)\n", h.State, h.UptimeSec, h.DBOK, h.AIProvider)
		})
	case "stop":
		return runPost(ctx, client, "/v1/control/shutdown", nil, *jsonOut, stdout, stderr, "kizukid shutdown requested\n")
	case "pause":
		return runPost(ctx, client, "/v1/control/pause", nil, *jsonOut, stdout, stderr, "activity collection paused\n")
	case "resume":
		return runPost(ctx, client, "/v1/control/resume", nil, *jsonOut, stdout, stderr, "activity collection resumed\n")
	case "today":
		return runGet(ctx, client, "/v1/sessions/today", *jsonOut, stdout, stderr, func(raw json.RawMessage) {
			var s session.TodaySummary
			_ = json.Unmarshal(raw, &s)
			_, _ = fmt.Fprintf(stdout, "Date: %s | Active: %ds | Sessions: %d\n", s.Date, s.TotalActiveSec, len(s.Sessions))
		})
	case "session":
		return runSession(ctx, client, sub, *jsonOut, stdout, stderr)
	case "report":
		return runReport(ctx, client, sub, *jsonOut, stdout, stderr)
	case "privacy":
		return runPrivacy(ctx, client, sub, *jsonOut, stdout, stderr)
	case "export":
		if len(sub) != 1 {
			_, _ = fmt.Fprintln(stderr, "usage: kizuki export <dest_path>")
			return ExitUsage
		}
		return runPost(ctx, client, "/v1/data/export", map[string]string{"dest_path": sub[0]}, *jsonOut, stdout, stderr, fmt.Sprintf("exported to %s\n", sub[0]))
	case "delete":
		return runDelete(ctx, client, sub, *jsonOut, stdout, stderr)
	default:
		_, _ = fmt.Fprintf(stderr, "unknown command %q\n", cmd)
		printUsage(stderr)
		return ExitUsage
	}
}

func runInit(cfg config.Config, jsonOut bool, stdout, stderr io.Writer) int {
	dirs := []string{
		cfg.Paths.ConfigDir,
		cfg.Paths.DataDir,
		cfg.Paths.StateDir,
		cfg.Paths.RuntimeDir,
		cfg.Paths.VaultDir,
	}
	for _, d := range dirs {
		if err := security.EnsureSecureDir(d); err != nil {
			_, _ = fmt.Fprintf(stderr, "init failed: %v\n", err)
			return ExitGeneral
		}
	}
	if jsonOut {
		_ = json.NewEncoder(stdout).Encode(map[string]any{
			"initialized": true,
			"vault_dir":   cfg.Paths.VaultDir,
			"data_dir":    cfg.Paths.DataDir,
		})
		return ExitOK
	}
	_, _ = fmt.Fprintf(stdout, "KIZUKI initialized:\n  data:  %s\n  vault: %s\n", cfg.Paths.DataDir, cfg.Paths.VaultDir)
	return ExitOK
}

func runSession(ctx context.Context, client *ipc.Client, args []string, jsonOut bool, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(stderr, "usage: kizuki session <start|stop> [flags]")
		return ExitUsage
	}
	switch args[0] {
	case "start":
		sfs := flag.NewFlagSet("session start", flag.ContinueOnError)
		sfs.SetOutput(stderr)
		title := sfs.String("title", "", "optional session title")
		if err := sfs.Parse(args[1:]); err != nil {
			return ExitUsage
		}
		return runPost(ctx, client, "/v1/sessions/start", map[string]string{"title": *title}, jsonOut, stdout, stderr, "study session started\n")
	case "stop":
		return runPost(ctx, client, "/v1/sessions/stop", nil, jsonOut, stdout, stderr, "study session stopped\n")
	default:
		_, _ = fmt.Fprintf(stderr, "unknown session subcommand %q\n", args[0])
		return ExitUsage
	}
}

func runReport(ctx context.Context, client *ipc.Client, args []string, jsonOut bool, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "daily" {
		_, _ = fmt.Fprintln(stderr, "usage: kizuki report daily [--date YYYY-MM-DD]")
		return ExitUsage
	}
	rfs := flag.NewFlagSet("report daily", flag.ContinueOnError)
	rfs.SetOutput(stderr)
	dateStr := rfs.String("date", "", "UTC date YYYY-MM-DD")
	if err := rfs.Parse(args[1:]); err != nil {
		return ExitUsage
	}
	path := "/v1/reports/daily"
	if strings.TrimSpace(*dateStr) != "" {
		path += "?date=" + strings.TrimSpace(*dateStr)
	}
	return runGet(ctx, client, path, jsonOut, stdout, stderr, func(raw json.RawMessage) {
		var s session.TodaySummary
		_ = json.Unmarshal(raw, &s)
		_, _ = fmt.Fprintf(stdout, "Daily Report (%s): %d sessions, %ds active\n", s.Date, len(s.Sessions), s.TotalActiveSec)
	})
}

func runPrivacy(ctx context.Context, client *ipc.Client, args []string, jsonOut bool, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(stderr, "usage: kizuki privacy <rules|test <url>>")
		return ExitUsage
	}
	switch args[0] {
	case "rules":
		return runGet(ctx, client, "/v1/privacy/policy", jsonOut, stdout, stderr, func(raw json.RawMessage) {
			var p ipc.PolicyResponse
			_ = json.Unmarshal(raw, &p)
			_, _ = fmt.Fprintf(stdout, "Privacy mode: %s (paused=%v, allowlist=%d, excluded=%d)\n",
				p.Mode, p.Paused, len(p.AllowedDomains), len(p.ExcludedDomains))
		})
	case "test":
		if len(args) < 2 {
			_, _ = fmt.Fprintln(stderr, "usage: kizuki privacy test <url>")
			return ExitUsage
		}
		var dec security.PolicyDecision
		err := client.DoJSON(ctx, http.MethodPost, "/v1/privacy/test", map[string]any{"url": args[1]}, &dec)
		if err != nil {
			return handleIPCError(err, stderr)
		}
		if jsonOut {
			_ = json.NewEncoder(stdout).Encode(dec)
			return ExitOK
		}
		_, _ = fmt.Fprintf(stdout, "Allowed=%v Reason=%s Canonical=%s\n", dec.Allowed, dec.Reason, dec.CanonicalURI)
		return ExitOK
	default:
		return ExitUsage
	}
}

func runDelete(ctx context.Context, client *ipc.Client, args []string, jsonOut bool, stdout, stderr io.Writer) int {
	if len(args) < 1 {
		_, _ = fmt.Fprintln(stderr, "usage: kizuki delete <session|source|all> [id] --confirm")
		return ExitUsage
	}
	scope := args[0]
	targetID := ""
	rest := args[1:]
	if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		targetID = rest[0]
		rest = rest[1:]
	}
	dfs := flag.NewFlagSet("delete", flag.ContinueOnError)
	dfs.SetOutput(stderr)
	confirm := dfs.Bool("confirm", false, "confirm deletion")
	if err := dfs.Parse(rest); err != nil {
		return ExitUsage
	}
	if !*confirm {
		_, _ = fmt.Fprintln(stderr, "deletion requires --confirm")
		return ExitConfirmReq
	}
	return runPost(ctx, client, "/v1/data/delete", map[string]any{
		"scope":     scope,
		"target_id": targetID,
		"confirm":   true,
	}, jsonOut, stdout, stderr, "deleted\n")
}

func runGet(ctx context.Context, client *ipc.Client, path string, jsonOut bool, stdout, stderr io.Writer, render func(json.RawMessage)) int {
	var raw json.RawMessage
	if err := client.DoJSON(ctx, http.MethodGet, path, nil, &raw); err != nil {
		return handleIPCError(err, stderr)
	}
	if jsonOut {
		_, _ = fmt.Fprintf(stdout, "%s\n", string(raw))
		return ExitOK
	}
	render(raw)
	return ExitOK
}

func runPost(ctx context.Context, client *ipc.Client, path string, body any, jsonOut bool, stdout, stderr io.Writer, textMsg string) int {
	var raw json.RawMessage
	if err := client.DoJSON(ctx, http.MethodPost, path, body, &raw); err != nil {
		return handleIPCError(err, stderr)
	}
	if jsonOut {
		_, _ = fmt.Fprintf(stdout, "%s\n", string(raw))
		return ExitOK
	}
	_, _ = fmt.Fprint(stdout, textMsg)
	return ExitOK
}

func handleIPCError(err error, stderr io.Writer) int {
	if errors.Is(err, ipc.ErrDaemonUnreachable) {
		_, _ = fmt.Fprintf(stderr, "error: kizukid is not running (start kizukid before running this command)\n")
		return ExitUnreachable
	}
	var apiErr *ipc.APIError
	if errors.As(err, &apiErr) {
		_, _ = fmt.Fprintf(stderr, "error: %s\n", apiErr.Error())
		switch apiErr.Detail.Code {
		case "session_active", "paused":
			return ExitConflict
		case "confirmation_required":
			return ExitConfirmReq
		case "forbidden":
			return ExitPolicy
		default:
			return ExitGeneral
		}
	}
	_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
	return ExitGeneral
}

func printUsage(w io.Writer) {
	_, _ = fmt.Fprintln(w, "Usage: kizuki [--json] <init|status|stop|pause|resume|today|session|report|privacy|export|delete>")
}
