package vpn

import (
	"fmt"
	"os/exec"
	"strings"
)

type Backend struct {
	Kind string
	Bin  string
}

// Detect picks a VPN backend. preferred may be "auto", "none", "mullvad",
// "protonvpn" or "wireguard". Returns (nil, nil) when preferred is "none".
func Detect(preferred string) (*Backend, error) {
	switch strings.ToLower(strings.TrimSpace(preferred)) {
	case "", "auto":
		for _, kind := range []string{"mullvad", "protonvpn", "wireguard"} {
			if b, err := byKind(kind); err == nil {
				return b, nil
			}
		}
		return nil, fmt.Errorf("no VPN backend found (install mullvad, protonvpn or wireguard-tools)")
	case "none":
		return nil, nil
	default:
		return byKind(strings.ToLower(preferred))
	}
}

func byKind(kind string) (*Backend, error) {
	bins := map[string]string{
		"mullvad":   "mullvad",
		"protonvpn": "protonvpn",
		"wireguard": "wg-quick",
	}
	bin, ok := bins[kind]
	if !ok {
		return nil, fmt.Errorf("unknown vpn backend %q (want auto, none, mullvad, protonvpn, wireguard)", kind)
	}
	p, err := exec.LookPath(bin)
	if err != nil {
		return nil, fmt.Errorf("%s not found: %w", bin, err)
	}
	return &Backend{Kind: kind, Bin: p}, nil
}

// Command builds a shell command that moves the machine to the given
// two-letter country code. Callers verify the actual exit country afterwards.
func (b *Backend) Command(country string) (string, error) {
	cc := strings.ToLower(strings.TrimSpace(country))
	if len(cc) != 2 {
		return "", fmt.Errorf("vpn: need 2-letter country code, got %q", country)
	}
	switch b.Kind {
	case "mullvad":
		return fmt.Sprintf("mullvad relay set location %s && mullvad connect && sleep 2", cc), nil
	case "protonvpn":
		return fmt.Sprintf("protonvpn connect --cc %s", strings.ToUpper(cc)), nil
	case "wireguard":
		return fmt.Sprintf(
			`for f in /etc/wireguard/*.conf; do wg-quick down "$f" >/dev/null 2>&1 || true; done; `+
				`f=$(ls /etc/wireguard/*%s*.conf 2>/dev/null | head -n1); `+
				`[ -n "$f" ] || { echo "no /etc/wireguard config for %s" >&2; exit 1; }; wg-quick up "$f"`,
			cc, cc), nil
	default:
		return "", fmt.Errorf("vpn: unknown backend %q", b.Kind)
	}
}
