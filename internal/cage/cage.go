package cage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/uDa4a100/claude-cage/internal/chatlog"
	"github.com/uDa4a100/claude-cage/internal/config"
	"github.com/uDa4a100/claude-cage/internal/netcheck"
	"github.com/uDa4a100/claude-cage/internal/proc"
	"github.com/uDa4a100/claude-cage/internal/regions"
	"github.com/uDa4a100/claude-cage/internal/state"
	"github.com/uDa4a100/claude-cage/internal/vpn"
)

type Cage struct {
	cfg      *config.Config
	log      *log.Logger
	st       *state.Store
	patterns []*regexp.Regexp
	vpn      *vpn.Backend
	vpnErr   error

	mu      sync.Mutex
	cmd     *exec.Cmd
	pid     int
	signal  chan string
	exit    chan error
	logFile *os.File
}

func New(cfg *config.Config, logger *log.Logger) (*Cage, error) {
	st, err := state.Open(cfg.StateDir)
	if err != nil {
		return nil, fmt.Errorf("open state: %w", err)
	}
	c := &Cage{cfg: cfg, log: logger, st: st}
	c.vpn, c.vpnErr = vpn.Detect(cfg.VPN)
	if c.vpn != nil {
		logger.Printf("vpn backend: %s (%s)", c.vpn.Kind, c.vpn.Bin)
	} else if cfg.VPN != "none" {
		logger.Printf("vpn backend not available: %v", c.vpnErr)
	}
	for _, p := range cfg.Detect.Patterns {
		re, err := regexp.Compile("(?i)" + regexp.QuoteMeta(p))
		if err != nil {
			return nil, fmt.Errorf("bad detect pattern %q: %w", p, err)
		}
		c.patterns = append(c.patterns, re)
	}
	return c, nil
}

func (c *Cage) State() state.State { return c.st.Get() }

// Run is the supervisor loop: start session, watch, rotate on limit, resume.
func (c *Cage) Run(ctx context.Context) error {
	rot := c.cfg.OrderedRotation()
	if len(rot) == 0 {
		return errors.New("empty rotation")
	}
	idx := c.cfg.RotationIndex(c.cfg.StartRegion)
	exhaustedAt := map[string]time.Time{}
	boot := true
	exits := 0

	for {
		if ctx.Err() != nil {
			c.stopSession("shutdown")
			return nil
		}
		r := rot[idx]
		force := boot || c.st.Get().CurrentRegion != r.ID
		boot = false

		if err := c.SwitchTo(ctx, r.ID, force); err != nil {
			c.log.Printf("region %s not ready: %v", r.ID, err)
			c.st.Journal("region_not_ready", map[string]any{"region": r.ID, "error": err.Error()})
			exhaustedAt[r.ID] = time.Now()
			next, waitUntil, ok := c.pickNext(rot, idx, exhaustedAt)
			if !ok {
				c.log.Printf("all regions exhausted, waiting until %s", waitUntil.Format(time.RFC3339))
				c.st.Journal("wait_for_reset", map[string]any{"until": waitUntil.Format(time.RFC3339)})
				if err := sleepUntil(ctx, waitUntil.Add(2*time.Minute)); err != nil {
					c.stopSession("shutdown")
					return nil
				}
				exhaustedAt = map[string]time.Time{}
			}
			idx = next
			continue
		}

		resume := c.buildResume()
		if err := c.startSession(r, resume); err != nil {
			c.log.Printf("start opencode failed: %v", err)
			c.st.Journal("session_start_failed", map[string]any{"region": r.ID, "error": err.Error()})
			time.Sleep(time.Duration(c.cfg.RestartDelayS) * time.Second)
			idx = (idx + 1) % len(rot)
			continue
		}

		reason := c.watch(ctx)
		c.stopSession(reason)

		if reason == "shutdown" {
			return nil
		}
		if reason == "exit" {
			exits++
			if exits < 3 {
				c.log.Printf("opencode exited unexpectedly, restarting same region (%d/3)", exits)
				time.Sleep(time.Duration(c.cfg.RestartDelayS) * time.Second)
				continue
			}
			c.log.Printf("opencode keeps exiting, rotating region")
		}

		now := time.Now()
		exhaustedAt[r.ID] = now
		c.st.Update(func(s *state.State) {
			s.Switches++
			s.LastReason = reason
		})
		next, waitUntil, ok := c.pickNext(rot, idx, exhaustedAt)
		if !ok {
			c.log.Printf("every region recently exhausted, waiting until %s", waitUntil.Format(time.RFC3339))
			c.st.Journal("wait_for_reset", map[string]any{"until": waitUntil.Format(time.RFC3339)})
			if err := sleepUntil(ctx, waitUntil.Add(2*time.Minute)); err != nil {
				c.stopSession("shutdown")
				return nil
			}
			exhaustedAt = map[string]time.Time{}
		}
		idx = next
		exits = 0
	}
}

// pickNext returns the next region to use. ok=false means all regions were
// exhausted within the cooldown window; waitUntil is the earliest reset then.
func (c *Cage) pickNext(rot []config.Region, cur int, exhausted map[string]time.Time) (int, time.Time, bool) {
	now := time.Now()
	cooldown := time.Duration(c.cfg.Detect.CooldownSec) * time.Second
	for k := 1; k <= len(rot); k++ {
		j := (cur + k) % len(rot)
		if t, ok := exhausted[rot[j].ID]; !ok || now.Sub(t) >= cooldown {
			return j, time.Time{}, true
		}
	}
	bestID := ""
	var bestAt time.Time
	for _, r := range rot {
		info, err := regions.Describe(r, now)
		if err != nil {
			continue
		}
		if bestAt.IsZero() || info.Next.Before(bestAt) {
			bestID, bestAt = r.ID, info.Next
		}
	}
	for i, r := range rot {
		if r.ID == bestID {
			return i, bestAt, false
		}
	}
	return cur, bestAt, false
}

// SwitchTo applies the region switch command (when force or mismatch) and
// verifies the exit country before any session is started. When a region has
// no explicit switch_cmd, the auto-detected VPN backend is used.
func (c *Cage) SwitchTo(ctx context.Context, regionID string, force bool) error {
	r, err := c.cfg.RegionByID(regionID)
	if err != nil {
		return err
	}
	if !force && len(r.CountryCodes) > 0 {
		got, err := netcheck.Country(ctx, r.VerifyURL)
		if err == nil && countryAllowed(got, r.CountryCodes) {
			c.st.Update(func(s *state.State) { s.CurrentRegion = r.ID })
			return nil
		}
		c.log.Printf("exit country %q does not match region %s, switching", got, r.ID)
		force = true
	}

	cmd := r.SwitchCmd
	if force && cmd == "" && len(r.CountryCodes) > 0 {
		if c.vpn == nil {
			return fmt.Errorf("region %s needs a switch but no vpn backend is available: %v (install a vpn, set vpn or switch_cmd)",
				r.ID, c.vpnErr)
		}
		cmd, err = c.vpn.Command(r.CountryCodes[0])
		if err != nil {
			return err
		}
	}

	attempts := 1
	if force {
		attempts = 2
	}
	var lastErr error
	for attempt := 1; attempt <= attempts; attempt++ {
		if force {
			c.st.Journal("region_switch_begin", map[string]any{
				"region": r.ID, "cmd": cmd, "attempt": attempt, "force": true,
			})
			if cmd != "" {
				if err := runShell(ctx, cmd); err != nil {
					lastErr = fmt.Errorf("switch cmd: %w", err)
					c.st.Journal("region_switch_failed", map[string]any{
						"region": r.ID, "error": lastErr.Error(), "attempt": attempt,
					})
					if attempt < attempts {
						c.log.Printf("switch %s failed (attempt %d), retrying: %v", r.ID, attempt, lastErr)
						continue
					}
					return lastErr
				}
			}
		}
		if len(r.CountryCodes) > 0 {
			timeout := time.Duration(c.cfg.VerifyTimeoutS) * time.Second
			got, verr := netcheck.WaitCountry(ctx, r.VerifyURL, r.CountryCodes, timeout)
			if verr != nil {
				lastErr = verr
				c.st.Journal("region_verify_failed", map[string]any{
					"region": r.ID, "error": verr.Error(), "country": got, "attempt": attempt,
				})
				if attempt < attempts {
					c.log.Printf("verify %s failed (attempt %d), retrying: %v", r.ID, attempt, verr)
					continue
				}
				return verr
			}
			c.st.Journal("region_switch_ok", map[string]any{"region": r.ID, "country": got, "attempt": attempt})
		} else {
			c.st.Journal("region_switch_ok", map[string]any{"region": r.ID, "country": "unchecked"})
		}
		lastErr = nil
		break
	}
	if lastErr != nil {
		return lastErr
	}
	c.st.Update(func(s *state.State) {
		s.CurrentRegion = r.ID
		s.Since = time.Now().UTC()
	})
	c.log.Printf("region %s active", r.ID)
	return nil
}

func countryAllowed(got string, want []string) bool {
	got = strings.ToUpper(got)
	for _, w := range want {
		if strings.ToUpper(w) == got {
			return true
		}
	}
	return false
}

func (c *Cage) buildResume() string {
	cl := c.cfg.ChatLog
	if cl.Path == "" {
		return ""
	}
	entries, err := chatlog.Tail(cl.Path, cl.MaxBytes)
	if err != nil {
		c.log.Printf("chat log read failed: %v", err)
		c.st.Journal("chatlog_error", map[string]any{"error": err.Error()})
		return ""
	}
	resume := chatlog.BuildResume(entries, cl.TailN, cl.MaxChars, cl.Template)
	if len(entries) > 0 {
		c.log.Printf("resume built from %d chat entries (%d chars)", len(entries), len(resume))
	}
	return resume
}

func (c *Cage) startSession(r config.Region, resume string) error {
	if !proc.PortFree(c.cfg.Opencode.Port) {
		return fmt.Errorf("port %d is busy before start", c.cfg.Opencode.Port)
	}
	sessionID := "s_" + time.Now().UTC().Format("20060102-150405") + "_" + randomSuffix()
	if resume != "" {
		if err := writeAtomic(c.cfg.ResumeFile, resume); err != nil {
			c.log.Printf("resume file write failed: %v", err)
		}
	}

	argv := c.cfg.Opencode.Cmd
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = c.cfg.Opencode.Dir
	env := os.Environ()
	env = append(env, c.cfg.Opencode.Env...)
	env = append(env,
		"CAGE_REGION="+r.ID,
		"CAGE_SESSION_ID="+sessionID,
		"CAGE_RESUME_FILE="+c.cfg.ResumeFile,
	)
	cmd.Env = env

	sig := make(chan string, 8)
	exit := make(chan error, 1)

	var out io.Writer = io.Discard
	if c.cfg.Opencode.LogFile != "" {
		if err := os.MkdirAll(filepath.Dir(c.cfg.Opencode.LogFile), 0o755); err == nil {
			if f, err := os.OpenFile(c.cfg.Opencode.LogFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
				out = f
				c.mu.Lock()
				c.logFile = f
				c.mu.Unlock()
			}
		}
	}
	lw := &lineWriter{onLine: func(line string) {
		for _, re := range c.patterns {
			if re.MatchString(line) {
				select {
				case sig <- line:
				default:
				}
				return
			}
		}
	}}
	cmd.Stdout = io.MultiWriter(out, lw)
	cmd.Stderr = cmd.Stdout

	if err := proc.Start(cmd); err != nil {
		return fmt.Errorf("exec %v: %w", argv, err)
	}

	c.mu.Lock()
	c.cmd = cmd
	c.pid = cmd.Process.Pid
	c.signal = sig
	c.exit = exit
	c.mu.Unlock()

	go func(cm *exec.Cmd, ch chan error) {
		err := cm.Wait()
		select {
		case ch <- err:
		default:
		}
	}(cmd, exit)

	c.st.Update(func(s *state.State) {
		s.CurrentRegion = r.ID
		s.SessionID = sessionID
		s.Pid = cmd.Process.Pid
		s.Since = time.Now().UTC()
	})
	c.st.Journal("session_started", map[string]any{
		"region":     r.ID,
		"session_id": sessionID,
		"pid":        cmd.Process.Pid,
		"resume_len": len(resume),
		"cmd":        strings.Join(argv, " "),
	})
	c.log.Printf("session %s started in region %s (pid %d, resume %d chars)",
		sessionID, r.ID, cmd.Process.Pid, len(resume))
	return nil
}

// Probe exposes the quota probe for the doctor command.
func (c *Cage) Probe(ctx context.Context) (bool, error) { return c.probe(ctx) }

func (c *Cage) watch(ctx context.Context) string {
	c.mu.Lock()
	sig := c.signal
	exit := c.exit
	c.mu.Unlock()

	interval := time.Duration(c.cfg.Detect.IntervalSec) * time.Second
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return "shutdown"
		case line := <-sig:
			c.log.Printf("limit marker in opencode output: %s", strings.TrimSpace(line))
			return "limit"
		case err := <-exit:
			c.log.Printf("opencode exited: %v", err)
			return "exit"
		case <-ticker.C:
			if !c.cfg.Detect.Enabled {
				continue
			}
			limited, err := c.probe(ctx)
			if err != nil {
				c.log.Printf("probe error: %v", err)
				continue
			}
			if limited {
				c.log.Printf("probe reports free limit exhausted")
				return "limit"
			}
		}
	}
}

// probe sends a minimal chat completion; limited=true means 429 with a limit
// message (quota exhausted), err covers transient network/server failures.
func (c *Cage) probe(ctx context.Context) (bool, error) {
	d := c.cfg.Detect
	body, _ := json.Marshal(map[string]any{
		"model":      d.Model,
		"messages":   []map[string]string{{"role": "user", "content": "ping"}},
		"max_tokens": 1,
		"stream":     false,
	})
	reqCtx, cancel := context.WithTimeout(ctx, time.Duration(d.TimeoutSec)*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, d.URL, bytes.NewReader(body))
	if err != nil {
		return false, err
	}
	req.Header.Set("content-type", "application/json")
	req.Header.Set("authorization", "Bearer "+d.Key)
	req.Header.Set("user-agent", "opencode/1.18.35 ai-sdk/provider-utils/4.0.23 runtime/bun/1.3.14")
	req.Header.Set("x-opencode-client", "cli")
	req.Header.Set("x-opencode-project", "global")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode == http.StatusOK {
		return false, nil
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return true, nil
	}
	return false, fmt.Errorf("probe http %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
}

// StopFromState stops an opencode instance recorded by a previous run
// (used by the one-shot "switch" command).
func (c *Cage) StopFromState(reason string) error {
	st := c.st.Get()
	if st.Pid <= 0 {
		return nil
	}
	pid := st.Pid
	if !proc.Alive(pid) {
		return c.st.Update(func(s *state.State) { s.Pid = 0 })
	}
	c.st.Journal("stop_begin", map[string]any{"pid": pid, "reason": reason})
	_ = proc.Stop(pid, time.Duration(c.cfg.Opencode.StopGraceS)*time.Second)
	freed := proc.WaitPortFree(c.cfg.Opencode.Port, 15*time.Second)
	if err := c.st.Update(func(s *state.State) { s.Pid = 0 }); err != nil {
		return err
	}
	c.st.Journal("stop_ok", map[string]any{"pid": pid})
	if !freed {
		return fmt.Errorf("port %d still busy after stop", c.cfg.Opencode.Port)
	}
	return nil
}

func (c *Cage) stopSession(reason string) {
	c.mu.Lock()
	pid := c.pid
	c.mu.Unlock()
	if pid <= 0 {
		return
	}
	c.st.Journal("stop_begin", map[string]any{"pid": pid, "reason": reason})
	grace := time.Duration(c.cfg.Opencode.StopGraceS) * time.Second
	_ = proc.Stop(pid, grace)
	freed := proc.WaitPortFree(c.cfg.Opencode.Port, 15*time.Second)
	c.mu.Lock()
	c.pid = 0
	c.cmd = nil
	lf := c.logFile
	c.logFile = nil
	c.mu.Unlock()
	if lf != nil {
		go func(f *os.File) {
			time.Sleep(time.Second)
			_ = f.Close()
		}(lf)
	}
	if !freed {
		c.log.Printf("WARNING: port %d still busy after stop", c.cfg.Opencode.Port)
		c.st.Journal("stop_port_busy", map[string]any{"port": c.cfg.Opencode.Port})
	}
	c.st.Update(func(s *state.State) { s.Pid = 0 })
	c.st.Journal("stop_ok", map[string]any{"pid": pid})
	c.log.Printf("opencode stopped (pid %d, reason %s)", pid, reason)
}

func sleepUntil(ctx context.Context, t time.Time) error {
	d := time.Until(t)
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func runShell(ctx context.Context, command string) error {
	var cmd *exec.Cmd
	if filepath.Separator == '\\' {
		cmd = exec.CommandContext(ctx, "cmd", "/C", command)
	} else {
		cmd = exec.CommandContext(ctx, "sh", "-c", command)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func writeAtomic(path, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func randomSuffix() string {
	return fmt.Sprintf("%06x", time.Now().UnixNano()&0xffffff)
}

type lineWriter struct {
	mu     sync.Mutex
	buf    bytes.Buffer
	onLine func(string)
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf.Write(p)
	for {
		b := w.buf.Bytes()
		i := bytes.IndexByte(b, '\n')
		if i < 0 {
			break
		}
		line := string(b[:i])
		w.buf.Next(i + 1)
		if w.onLine != nil {
			w.onLine(line)
		}
	}
	return len(p), nil
}
