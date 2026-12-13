package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "time/tzdata"
)

type Region struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	TZ           string   `json:"tz"`
	ResetAt      string   `json:"reset_at"`
	CountryCodes []string `json:"country_codes"`
	SwitchCmd    string   `json:"switch_cmd"`
	VerifyURL    string   `json:"verify_url"`
}

type Opencode struct {
	Cmd        []string `json:"cmd"`
	Dir        string   `json:"dir"`
	Env        []string `json:"env"`
	Port       int      `json:"port"`
	LogFile    string   `json:"log_file"`
	StopGraceS int      `json:"stop_grace_sec"`
}

type ChatLog struct {
	Path     string `json:"path"`
	TailN    int    `json:"tail_messages"`
	MaxChars int    `json:"max_chars"`
	MaxBytes int64  `json:"max_bytes"`
	Template string `json:"template"`
}

type Detect struct {
	Enabled     bool     `json:"enabled"`
	URL         string   `json:"url"`
	Model       string   `json:"model"`
	Key         string   `json:"key"`
	IntervalSec int      `json:"interval_sec"`
	TimeoutSec  int      `json:"timeout_sec"`
	CooldownSec int      `json:"cooldown_sec"`
	Patterns    []string `json:"patterns"`
}

type Config struct {
	Regions        []Region `json:"regions"`
	Rotation       []string `json:"rotation"`
	StartRegion    string   `json:"start_region"`
	VPN            string   `json:"vpn"`
	Opencode       Opencode `json:"opencode"`
	ChatLog        ChatLog  `json:"chat_log"`
	Detect         Detect   `json:"detect"`
	StateDir       string   `json:"state_dir"`
	ResumeFile     string   `json:"resume_file"`
	VerifyTimeoutS int      `json:"verify_timeout_sec"`
	RestartDelayS  int      `json:"restart_delay_sec"`
}

func Load(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	var c Config
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	c.applyDefaults(filepath.Dir(path))
	if err := c.validate(); err != nil {
		return nil, err
	}
	return &c, nil
}

func (c *Config) applyDefaults(baseDir string) {
	if c.StateDir == "" {
		c.StateDir = filepath.Join(baseDir, "state")
	}
	if c.ResumeFile == "" {
		c.ResumeFile = filepath.Join(c.StateDir, "resume.txt")
	}
	if c.VerifyTimeoutS <= 0 {
		c.VerifyTimeoutS = 90
	}
	if c.RestartDelayS <= 0 {
		c.RestartDelayS = 5
	}
	for i := range c.Regions {
		r := &c.Regions[i]
		if r.ResetAt == "" {
			r.ResetAt = "00:00"
		}
		if r.VerifyURL == "" {
			r.VerifyURL = "https://ipinfo.io/json"
		}
	}
	if len(c.Rotation) == 0 {
		for _, r := range c.Regions {
			c.Rotation = append(c.Rotation, r.ID)
		}
	}
	if c.StartRegion == "" && len(c.Rotation) > 0 {
		c.StartRegion = c.Rotation[0]
	}
	if c.VPN == "" {
		c.VPN = "auto"
	}
	if c.Opencode.StopGraceS <= 0 {
		c.Opencode.StopGraceS = 20
	}
	if c.ChatLog.TailN <= 0 {
		c.ChatLog.TailN = 40
	}
	if c.ChatLog.MaxChars <= 0 {
		c.ChatLog.MaxChars = 12000
	}
	if c.ChatLog.MaxBytes <= 0 {
		c.ChatLog.MaxBytes = 256 * 1024
	}
	d := &c.Detect
	if d.URL == "" {
		d.URL = "https://opencode.ai/inference/openai/v1/chat/completions"
	}
	if d.Model == "" {
		d.Model = "big-pickle"
	}
	if d.Key == "" {
		d.Key = "public"
	}
	if d.IntervalSec <= 0 {
		d.IntervalSec = 120
	}
	if d.TimeoutSec <= 0 {
		d.TimeoutSec = 30
	}
	if d.CooldownSec <= 0 {
		d.CooldownSec = 900
	}
	if len(d.Patterns) == 0 {
		d.Patterns = []string{"FreeUsageLimit", "Free usage limit", "usage limit reached", "limit reached"}
	}
}

func (c *Config) validate() error {
	if len(c.Regions) == 0 {
		return fmt.Errorf("config: no regions defined")
	}
	ids := map[string]bool{}
	for i := range c.Regions {
		r := &c.Regions[i]
		if r.ID == "" {
			return fmt.Errorf("config: region[%d] has empty id", i)
		}
		if ids[r.ID] {
			return fmt.Errorf("config: duplicate region id %q", r.ID)
		}
		ids[r.ID] = true
		if _, err := time.LoadLocation(r.TZ); err != nil {
			return fmt.Errorf("config: region %q has bad tz %q: %w", r.ID, r.TZ, err)
		}
		if _, _, err := ParseHHMM(r.ResetAt); err != nil {
			return fmt.Errorf("config: region %q bad reset_at %q: %w", r.ID, r.ResetAt, err)
		}
	}
	for _, id := range c.Rotation {
		if !ids[id] {
			return fmt.Errorf("config: rotation references unknown region %q", id)
		}
	}
	if !ids[c.StartRegion] {
		return fmt.Errorf("config: start_region %q not found", c.StartRegion)
	}
	if len(c.Opencode.Cmd) == 0 {
		return fmt.Errorf("config: opencode.cmd is empty")
	}
	switch c.VPN {
	case "auto", "none", "mullvad", "protonvpn", "wireguard":
	default:
		return fmt.Errorf("config: vpn must be auto|none|mullvad|protonvpn|wireguard, got %q", c.VPN)
	}
	return nil
}

func ParseHHMM(s string) (hour, min int, err error) {
	if _, err = fmt.Sscanf(s, "%d:%d", &hour, &min); err != nil {
		return 0, 0, err
	}
	if hour < 0 || hour > 23 || min < 0 || min > 59 {
		return 0, 0, fmt.Errorf("out of range")
	}
	return hour, min, nil
}

func (c *Config) RegionByID(id string) (*Region, error) {
	for i := range c.Regions {
		if c.Regions[i].ID == id {
			return &c.Regions[i], nil
		}
	}
	return nil, fmt.Errorf("region %q not found", id)
}

func (c *Config) OrderedRotation() []Region {
	out := make([]Region, 0, len(c.Rotation))
	for _, id := range c.Rotation {
		if r, err := c.RegionByID(id); err == nil {
			out = append(out, *r)
		}
	}
	return out
}

func (c *Config) RotationIndex(id string) int {
	for i, rid := range c.Rotation {
		if rid == id {
			return i
		}
	}
	return 0
}
