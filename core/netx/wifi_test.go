package netx

import (
	"reflect"
	"testing"
)

func TestParseInterfaces(t *testing.T) {
	sample := `
There is 1 interface on the system:

    Name                   : Wi-Fi
    Description            : Intel(R) Wi-Fi 6E AX211 160MHz
    GUID                   : 12345678-1234-1234-1234-1234567890ab
    Physical address       : aa:bb:cc:dd:ee:ff
    State                  : connected
    AP BSSID               : 11:22:33:44:55:66
    BSSID                  : 11:22:33:44:55:66
    ssid                   : Coffee Shop Wi-Fi
    Network type           : Infrastructure
    Radio type             : 802.11ax
    Signal                 : 84%
`
	ssid, pct := ParseInterfaces(sample)
	if ssid != "Coffee Shop Wi-Fi" {
		t.Fatalf("want ssid %q, got %q", "Coffee Shop Wi-Fi", ssid)
	}
	if pct != 84 {
		t.Fatalf("want pct 84, got %d", pct)
	}

	disconnected := `
There is 1 interface on the system:

    Name                   : Wi-Fi
    State                  : disconnected
`
	ssid, pct = ParseInterfaces(disconnected)
	if ssid != "" || pct != 0 {
		t.Fatalf("want empty/0 when disconnected, got %q/%d", ssid, pct)
	}
}

func TestParseInterfacesExcludesBSSIDFirst(t *testing.T) {
	sample := `
    BSSID                  : 11:22:33:44:55:66
    AP BSSID               : aa:bb:cc:dd:ee:ff
    SSID                   : MyBSSIDNet
    Signal                 : 60%
`
	ssid, pct := ParseInterfaces(sample)
	if ssid != "MyBSSIDNet" || pct != 60 {
		t.Fatalf("got %q/%d", ssid, pct)
	}
}

func TestParseNetworks(t *testing.T) {
	sample := `
Interface name : Wi-Fi

There are 5 networks currently visible.

SSID 1 : HomeWifi
    Network type            : Infrastructure
    Authentication          : WPA2-Personal
    Encryption              : CCMP
    BSSID 1                 : aa:bb:cc:dd:ee:01

SSID 2 :
    Network type            : Infrastructure

SSID 3 : My Phone Hotspot
    Network type            : Infrastructure

SSID 4 : HomeWifi
    Network type            : Infrastructure

ssid 5 : Cafe-Guest
    Network type            : Infrastructure
`
	got := ParseNetworks(sample)
	want := []string{"HomeWifi", "My Phone Hotspot", "Cafe-Guest"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("want %v, got %v", want, got)
	}

	if got := ParseNetworks("Interface name : Wi-Fi\nThere are 0 networks currently visible.\n"); len(got) != 0 {
		t.Fatalf("want empty, got %v", got)
	}
}

func TestPctToDbm(t *testing.T) {
	cases := []struct {
		pct  int
		want int
	}{
		{100, -50},
		{80, -60},
		{60, -70},
		{0, -100},
		{-5, -100},
	}
	for _, c := range cases {
		if got := PctToDbm(c.pct); got != c.want {
			t.Errorf("PctToDbm(%d) = %d, want %d", c.pct, got, c.want)
		}
	}
}

func TestContainsSSID(t *testing.T) {
	list := []string{"HomeWifi", "My Hotspot", "Office"}
	if !ContainsSSID(list, "my hotspot") {
		t.Fatal("expected case-insensitive match")
	}
	if !ContainsSSID(list, "  HomeWifi ") {
		t.Fatal("expected trimmed match")
	}
	if ContainsSSID(list, "Other") {
		t.Fatal("unexpected match for Other")
	}
	if ContainsSSID(list, "   ") {
		t.Fatal("unexpected match for blank target")
	}
}

func TestParseNetworksDetailed(t *testing.T) {
	sample := `
Interface name : Wi-Fi
There are 3 networks currently visible.

SSID 1 : WeakNet
    Network type            : Infrastructure
    BSSID 1                 : 11:22:33:44:55:01
         Signal             : 40%
         Band               : 2.4 GHz

SSID 2 :
    Network type            : Infrastructure

SSID 3 : Pixel_HS
    Network type            : Infrastructure
    BSSID 1                 : aa:bb:cc:dd:ee:01
         Signal             : 72%
         Band               : 5 GHz
    BSSID 2                 : aa:bb:cc:dd:ee:02
         Signal             : 90%
         Band               : 5 GHz
`
	got := ParseNetworksDetailed(sample)
	if len(got) != 2 {
		t.Fatalf("expected 2 networks, got %+v", got)
	}
	if got[0].SSID != "Pixel_HS" || got[0].SignalPct != 90 || got[0].Band != "5 GHz" {
		t.Fatalf("unexpected top network: %+v", got[0])
	}
	if got[1].SSID != "WeakNet" || got[1].SignalPct != 40 {
		t.Fatalf("unexpected second network: %+v", got[1])
	}
}
