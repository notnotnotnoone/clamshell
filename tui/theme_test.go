package tui

import "testing"

func TestThemeForMode(t *testing.T) {
	cases := []struct {
		mode     string
		wantName string
		wantBg   BackdropKind
		wantSurf string
	}{
		{"normal", "Moon haze", BackdropGrain, "#23262E"},
		{"coma", "Snow country", BackdropASCIIRamp, "#252A32"},
		{"deep-coma", "Autumn ridge", BackdropDiamonds, "#24180F"},
		{"critical", "Shrine gate", BackdropScanlines, "#10121E"},
		{"unknown", "Moon haze", BackdropGrain, "#23262E"},
	}
	for _, tc := range cases {
		got := ThemeForMode(tc.mode)
		if got.Name != tc.wantName {
			t.Errorf("mode %q: Name=%q want %q", tc.mode, got.Name, tc.wantName)
		}
		if got.Backdrop != tc.wantBg {
			t.Errorf("mode %q: Backdrop=%q want %q", tc.mode, got.Backdrop, tc.wantBg)
		}
		if string(got.Surface) != tc.wantSurf {
			t.Errorf("mode %q: Surface=%q want %q", tc.mode, got.Surface, tc.wantSurf)
		}
		if got.CardStyle(32).Render("hi") == "" {
			t.Errorf("mode %q: CardStyle rendered empty", tc.mode)
		}
		if got.DrawerStyle(40, 12).Render("hi") == "" {
			t.Errorf("mode %q: DrawerStyle rendered empty", tc.mode)
		}
		if got.FooterStyle().Render("v vitals") == "" {
			t.Errorf("mode %q: FooterStyle rendered empty", tc.mode)
		}
	}
}
