package tui

import "testing"

func TestThemeForMode(t *testing.T) {
	cases := []struct {
		mode      string
		wantName  string
		wantBg    BackdropKind
		wantStop0 string
		wantStop4 string
	}{
		{"normal", "Kyoto dusk", BackdropDigits, "#0A162B", "#D56D37"},
		{"coma", "Snow country", BackdropASCIIRamp, "#D5DADF", "#252A32"},
		{"deep-coma", "Autumn ridge", BackdropDiamonds, "#24180F", "#EACB9D"},
		{"critical", "Shrine gate", BackdropScanlines, "#10121E", "#E2C9CE"},
		{"unknown", "Kyoto dusk", BackdropDigits, "#0A162B", "#D56D37"},
	}
	for _, tc := range cases {
		got := ThemeForMode(tc.mode)
		if got.Name != tc.wantName {
			t.Errorf("mode %q: Name=%q want %q", tc.mode, got.Name, tc.wantName)
		}
		if got.Backdrop != tc.wantBg {
			t.Errorf("mode %q: Backdrop=%q want %q", tc.mode, got.Backdrop, tc.wantBg)
		}
		if got.GradientAt(0).Hex() != tc.wantStop0 {
			t.Errorf("mode %q: top stop=%s want %s", tc.mode, got.GradientAt(0).Hex(), tc.wantStop0)
		}
		if got.GradientAt(1).Hex() != tc.wantStop4 {
			t.Errorf("mode %q: bottom stop=%s want %s", tc.mode, got.GradientAt(1).Hex(), tc.wantStop4)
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
