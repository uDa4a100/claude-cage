package netcheck

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

var client = &http.Client{Timeout: 15 * time.Second}

// Country returns the ISO-3166 alpha-2 country code of the current public IP.
// Supports ipinfo.io, ipapi.co and ifconfig.co response shapes.
func Country(ctx context.Context, verifyURL string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, verifyURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("user-agent", "claude-cage/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("verify url %s: http %d", verifyURL, resp.StatusCode)
	}
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		return "", fmt.Errorf("verify url %s: bad json: %w", verifyURL, err)
	}
	for _, k := range []string{"country_code", "countryCode", "country_iso", "country"} {
		if v, ok := m[k].(string); ok && v != "" {
			return strings.ToUpper(v), nil
		}
	}
	return "", fmt.Errorf("verify url %s: no country field", verifyURL)
}

// WaitCountry polls until the observed country is one of want or timeout hits.
func WaitCountry(ctx context.Context, verifyURL string, want []string, timeout time.Duration) (string, error) {
	if len(want) == 0 {
		return "", nil
	}
	allowed := make(map[string]bool, len(want))
	for _, w := range want {
		allowed[strings.ToUpper(w)] = true
	}
	deadline := time.Now().Add(timeout)
	var last string
	var lastErr error
	for {
		got, err := Country(ctx, verifyURL)
		if err == nil {
			last = got
			if allowed[got] {
				return got, nil
			}
			lastErr = fmt.Errorf("country %s not in %v", got, want)
		} else {
			lastErr = err
		}
		if time.Now().After(deadline) {
			if last != "" {
				return last, fmt.Errorf("timeout waiting for %v, last seen %s", want, last)
			}
			return "", fmt.Errorf("timeout waiting for %v: %w", want, lastErr)
		}
		select {
		case <-ctx.Done():
			return last, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}
