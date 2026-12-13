package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/uDa4a100/claude-cage/internal/cage"
	"github.com/uDa4a100/claude-cage/internal/chatlog"
	"github.com/uDa4a100/claude-cage/internal/config"
	"github.com/uDa4a100/claude-cage/internal/netcheck"
	"github.com/uDa4a100/claude-cage/internal/proc"
	"github.com/uDa4a100/claude-cage/internal/regions"
	"github.com/uDa4a100/claude-cage/internal/state"
	"github.com/uDa4a100/claude-cage/internal/vpn"
)

const version = "0.1.0"

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	cmd := os.Args[1]
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	cfgPath := fs.String("config", defaultConfigPath(), "path to config.json")

	var switchID string
	if cmd == "switch" {
		args := os.Args[2:]
		for i := 0; i < len(args); i++ {
			a := args[i]
			switch {
			case a == "-config" || a == "--config":
				if i+1 < len(args) {
					*cfgPath = args[i+1]
					i++
				}
			case strings.HasPrefix(a, "-config=") || strings.HasPrefix(a, "--config="):
				*cfgPath = strings.TrimPrefix(strings.TrimPrefix(a, "--config="), "-config=")
			default:
				if switchID == "" {
					switchID = a
				}
			}
		}
	} else {
		_ = fs.Parse(os.Args[2:])
	}

	if cmd == "version" {
		fmt.Println("claude-cage", version)
		return
	}
	if cmd == "help" || cmd == "-h" || cmd == "--help" {
		usage()
		return
	}

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		fatalf("%v", err)
	}

	switch cmd {
	case "run":
		runCmd(cfg)
	case "clocks":
		clocksCmd(cfg)
	case "status":
		statusCmd(cfg)
	case "preview":
		previewCmd(cfg)
	case "doctor":
		doctorCmd(cfg)
	case "switch":
		if switchID == "" {
			fatalf("usage: claude-cage switch [-config path] <region-id>")
		}
		switchCmd(cfg, switchID)
	default:
		usage()
		os.Exit(2)
	}
}

func defaultConfigPath() string {
	if v := os.Getenv("CAGE_CONFIG"); v != "" {
		return v
	}
	return "config.json"
}

func usage() {
	fmt.Fprint(os.Stderr, `claude-cage — opencode region/quota cage

usage:
  claude-cage run     [-config path]        supervise opencode, rotate region on limit
  claude-cage clocks  [-config path]        show region clocks and next resets
  claude-cage status  [-config path]        print saved state
  claude-cage doctor  [-config path]        check config, vpn, chat log, quota, port
  claude-cage preview [-config path]        print resume prompt built from chat log
  claude-cage switch  <region-id>           stop opencode, switch region, verify country
  claude-cage version                       print version
`)
}

func newLogger(cfg *config.Config) *log.Logger {
	writers := []io.Writer{os.Stderr}
	if err := os.MkdirAll(cfg.StateDir, 0o755); err == nil {
		if f, err := os.OpenFile(filepath.Join(cfg.StateDir, "cage.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			writers = append(writers, f)
		}
	}
	return log.New(io.MultiWriter(writers...), "", log.LstdFlags|log.Lmicroseconds)
}

func runCmd(cfg *config.Config) {
	logger := newLogger(cfg)
	st, err := state.Open(cfg.StateDir)
	if err != nil {
		fatalf("%v", err)
	}
	release, err := st.AcquirePIDLock()
	if err != nil {
		fatalf("%v", err)
	}
	defer release()

	c, err := cage.New(cfg, logger)
	if err != nil {
		fatalf("%v", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := c.Run(ctx); err != nil {
		fatalf("%v", err)
	}
}

func clocksCmd(cfg *config.Config) {
	now := time.Now()
	cur := ""
	if st, err := state.Open(cfg.StateDir); err == nil {
		cur = st.Get().CurrentRegion
	}
	fmt.Printf("now: %s (UTC)\n\n", now.UTC().Format("2006-01-02 15:04"))
	for _, r := range cfg.OrderedRotation() {
		info, err := regions.Describe(r, now)
		if err != nil {
			fmt.Printf("%-6s ERROR %v\n", r.ID, err)
			continue
		}
		mark := " "
		if r.ID == cur {
			mark = "*"
		}
		fmt.Printf("%s %s\n", mark, info.String())
	}
	if best, at, err := regions.EarliestReset(now, cfg.OrderedRotation()); err == nil {
		fmt.Printf("\nearliest reset: %s at %s (in %s)\n",
			best.ID, at.Format("2006-01-02 15:04 MST"), time.Until(at).Round(time.Minute))
	}
}

func statusCmd(cfg *config.Config) {
	st, err := state.Open(cfg.StateDir)
	if err != nil {
		fatalf("%v", err)
	}
	raw, _ := json.MarshalIndent(st.Get(), "", "  ")
	fmt.Println(string(raw))
	fmt.Println("journal:", st.JournalPath())
	if p := st.Get().Pid; p > 0 {
		fmt.Printf("pid %d alive: %v\n", p, proc.Alive(p))
	}
}

func previewCmd(cfg *config.Config) {
	entries, err := chatlog.Tail(cfg.ChatLog.Path, cfg.ChatLog.MaxBytes)
	if err != nil {
		fatalf("%v", err)
	}
	fmt.Print(chatlog.BuildResume(entries, cfg.ChatLog.TailN, cfg.ChatLog.MaxChars, cfg.ChatLog.Template))
}

func doctorCmd(cfg *config.Config) {
	fails := 0
	pass := func(name string, err error) {
		if err != nil {
			fails++
			fmt.Printf("FAIL  %-22s %v\n", name, err)
			return
		}
		fmt.Printf("ok    %-22s\n", name)
	}

	dirErr := os.MkdirAll(cfg.StateDir, 0o755)
	tmp := filepath.Join(cfg.StateDir, ".doctor")
	if dirErr == nil {
		dirErr = os.WriteFile(tmp, []byte("x"), 0o644)
		if dirErr == nil {
			_ = os.Remove(tmp)
		}
	}
	pass("state dir writable", dirErr)

	_, err := exec.LookPath(cfg.Opencode.Cmd[0])
	pass("opencode binary", err)

	entries, err := chatlog.Tail(cfg.ChatLog.Path, cfg.ChatLog.MaxBytes)
	if err == nil && len(entries) == 0 {
		err = fmt.Errorf("no entries in %s", cfg.ChatLog.Path)
	}
	pass("chat log", err)
	if err == nil {
		fmt.Printf("      entries: %d\n", len(entries))
	}

	if cfg.VPN == "none" {
		fmt.Println("ok    vpn backend           disabled by config")
	} else {
		b, verr := vpn.Detect(cfg.VPN)
		pass("vpn backend", verr)
		if b != nil {
			fmt.Printf("      backend: %s\n", b.Kind)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	if len(cfg.Regions) > 0 {
		cur, verr := netcheck.Country(ctx, cfg.Regions[0].VerifyURL)
		pass("ip country check", verr)
		if verr == nil {
			fmt.Printf("      current country: %s\n", cur)
		}
	}

	if cfg.Opencode.Port > 0 && !proc.PortFree(cfg.Opencode.Port) {
		pass("opencode port", fmt.Errorf("port %d is busy", cfg.Opencode.Port))
	} else {
		pass("opencode port", nil)
	}

	c, err := cage.New(cfg, log.New(io.Discard, "", 0))
	if err == nil {
		limited, perr := c.Probe(ctx)
		switch {
		case perr != nil:
			fmt.Printf("warn  %-22s %v\n", "quota probe", perr)
		case limited:
			fmt.Println("warn  quota probe            free limit exhausted right now")
		default:
			fmt.Println("ok    quota probe            model responds")
		}
	}

	fmt.Println()
	if fails > 0 {
		fmt.Printf("%d check(s) failed\n", fails)
		os.Exit(1)
	}
	fmt.Println("all checks passed")
}

func switchCmd(cfg *config.Config, id string) {
	logger := newLogger(cfg)
	st, err := state.Open(cfg.StateDir)
	if err != nil {
		fatalf("%v", err)
	}
	release, err := st.AcquirePIDLock()
	if err != nil {
		fatalf("supervisor is running, use `systemctl stop claude-cage` first: %v", err)
	}
	defer release()

	c, err := cage.New(cfg, logger)
	if err != nil {
		fatalf("%v", err)
	}
	if err := c.StopFromState("manual switch"); err != nil {
		fatalf("stop failed: %v", err)
	}
	logger.Printf("previous opencode stopped, switching to %s", id)

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(cfg.VerifyTimeoutS+180)*time.Second)
	defer cancel()
	if err := c.SwitchTo(ctx, id, true); err != nil {
		fatalf("%v", err)
	}
	r, _ := cfg.RegionByID(id)
	fmt.Printf("region %s active (%s)\n", r.ID, r.Name)
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "claude-cage: "+format+"\n", args...)
	os.Exit(1)
}
