package vpn

import (
	"strings"
	"testing"
)

func TestMullvadCommand(t *testing.T) {
	b := &Backend{Kind: "mullvad", Bin: "/usr/bin/mullvad"}
	cmd, err := b.Command("IE")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(cmd, "mullvad relay set location ie") || !strings.Contains(cmd, "mullvad connect") {
		t.Fatalf("unexpected cmd: %s", cmd)
	}
}

func TestProtonCommand(t *testing.T) {
	b := &Backend{Kind: "protonvpn", Bin: "/usr/bin/protonvpn"}
	cmd, err := b.Command("us")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(cmd, "--cc US") {
		t.Fatalf("unexpected cmd: %s", cmd)
	}
}

func TestWireguardCommand(t *testing.T) {
	b := &Backend{Kind: "wireguard", Bin: "/usr/bin/wg-quick"}
	cmd, err := b.Command("ie")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(cmd, "/etc/wireguard/*ie*.conf") {
		t.Fatalf("unexpected cmd: %s", cmd)
	}
}

func TestBadCountry(t *testing.T) {
	b := &Backend{Kind: "mullvad"}
	if _, err := b.Command("Ireland"); err == nil {
		t.Fatal("expected error for non-2-letter code")
	}
}
