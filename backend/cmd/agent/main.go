package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"luminavault/backend/internal/agent"
)

type stringSlice []string

func (s *stringSlice) String() string     { return strings.Join(*s, ",") }
func (s *stringSlice) Set(v string) error { *s = append(*s, v); return nil }

func parseMounts(raw []string) map[string]string {
	out := make(map[string]string)
	for _, item := range raw {
		if k, v, ok := strings.Cut(item, "="); ok {
			out[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return out
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: halideark-agent <push|daemon> [flags] [path]")
		os.Exit(2)
	}
	sub := os.Args[1]
	fs := flag.NewFlagSet(sub, flag.ExitOnError)

	server := fs.String("server", os.Getenv("HALIDEARK_SERVER"), "HalideArk server base URL (e.g. http://127.0.0.1:8080)")
	token := fs.String("token", os.Getenv("HALIDEARK_AGENT_TOKEN"), "Agent machine token")
	tokenFile := fs.String("token-file", os.Getenv("HALIDEARK_AGENT_TOKEN_FILE"), "Path to file containing the agent machine token")
	name := fs.String("name", os.Getenv("HALIDEARK_AGENT_NAME"), "Agent node name")
	stateFile := fs.String("state-file", "./halideark-agent-state.json", "Persistent resumable checkpoint file")
	uploadSource := fs.String("source", "", "upload_source label stored on ingested assets")
	flatten := fs.Bool("flatten-camera-dirs", true, "Strip empty camera directories (DCIM/100MEDIA/CLIP)")
	isPublic := fs.Bool("public", false, "Mark ingested assets public")
	compute := fs.String("compute", "local", "Derivative compute mode: local or defer")
	settle := fs.Int("settle-seconds", 0, "Skip files modified within this many seconds")
	endpoints := fs.String("endpoints", "", "Optional comma-separated endpoint IDs or names")
	watchDir := fs.String("watch-dir", "", "Directory to watch in daemon mode")
	poll := fs.Duration("poll-interval", 10*time.Second, "Polling interval for daemon mode")
	computeWorker := fs.Bool("compute-worker", true, "Claim pending offloaded derivative tasks in daemon mode")
	var mounts stringSlice
	fs.Var(&mounts, "local-mount", "Remap local endpoint root as <id-or-name>=<path> (repeatable)")

	if err := fs.Parse(os.Args[2:]); err != nil {
		os.Exit(2)
	}
	resolvedToken := strings.TrimSpace(*token)
	if resolvedToken == "" && strings.TrimSpace(*tokenFile) != "" {
		raw, rerr := os.ReadFile(strings.TrimSpace(*tokenFile))
		if rerr != nil {
			slog.Error("failed to read --token-file", "path", *tokenFile, "err", rerr)
			os.Exit(1)
		}
		resolvedToken = strings.TrimSpace(string(raw))
	}
	if strings.TrimSpace(*server) == "" || resolvedToken == "" {
		fmt.Fprintln(os.Stderr, "--server and (--token or --token-file) are required (or set HALIDEARK_SERVER and HALIDEARK_AGENT_TOKEN)")
		os.Exit(2)
	}

	var epFilter []string
	if strings.TrimSpace(*endpoints) != "" {
		for _, p := range strings.Split(*endpoints, ",") {
			if p = strings.TrimSpace(p); p != "" {
				epFilter = append(epFilter, p)
			}
		}
	}

	runner, err := agent.NewRunner(agent.Options{
		ServerURL:         *server,
		Token:             resolvedToken,
		AgentName:         *name,
		StateFile:         *stateFile,
		LocalMounts:       parseMounts(mounts),
		UploadSource:      *uploadSource,
		FlattenCameraDirs: *flatten,
		IsPublic:          *isPublic,
		ComputeMode:       *compute,
		EndpointFilter:    epFilter,
		SettleSeconds:     *settle,
		PollInterval:      *poll,
		WatchDir:          *watchDir,
		ComputeWorker:     *computeWorker,
	})
	if err != nil {
		slog.Error("failed to initialize agent", "err", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	switch sub {
	case "push":
		if fs.NArg() < 1 {
			fmt.Fprintln(os.Stderr, "usage: halideark-agent push [flags] <directory-or-file>")
			os.Exit(2)
		}
		sum, err := runner.Push(ctx, fs.Arg(0))
		if err != nil {
			slog.Error("agent push failed", "err", err)
			os.Exit(1)
		}
		slog.Info("agent push completed",
			"discovered", sum.Discovered,
			"skipped", sum.Skipped,
			"uploaded", sum.Uploaded,
			"live_pairs", sum.LivePairs,
			"failed", sum.Failed,
		)
	case "daemon":
		if err := runner.RunDaemon(ctx); err != nil {
			slog.Error("agent daemon exited with error", "err", err)
			os.Exit(1)
		}
	default:
		fmt.Fprintf(os.Stderr, "unknown subcommand %q; expected push or daemon\n", sub)
		os.Exit(2)
	}
}
