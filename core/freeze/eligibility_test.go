package freeze

import "testing"

func TestDecide(t *testing.T) {
	cases := []struct {
		name string
		p    Proc
		deep bool
		want Decision
	}{
		{"self", Proc{PID: 100, Name: "coma.exe", IsSelf: true}, false, Skip},
		{"ancestor", Proc{PID: 50, Name: "wt.exe", IsAncestor: true}, false, Skip},
		{"system", Proc{PID: 4, Name: "System"}, false, Skip},
		{"windows", Proc{PID: 500, Name: "dwm.exe", ExePath: `C:\Windows\System32\dwm.exe`}, false, Skip},
		{"never", Proc{PID: 501, Name: "csrss.exe", ExePath: `C:\Foo\csrss.exe`}, false, Skip},
		{"child normal", Proc{PID: 900, Name: "chrome.exe", ExePath: `C:\Foo\chrome.exe`, IsChild: true}, false, Skip},
		{"child deep", Proc{PID: 900, Name: "chrome.exe", ExePath: `C:\Foo\chrome.exe`, IsChild: true}, true, Throttle},
		{"fragile", Proc{PID: 901, Name: "Discord.exe", ExePath: `C:\Users\u\a.exe`}, false, Throttle},
		{"bloat", Proc{PID: 902, Name: "chrome.exe", ExePath: `C:\Users\u\chrome.exe`}, false, Freeze},
		{"empty path failsafe", Proc{PID: 903, Name: "Registry", ExePath: ``}, false, Skip},
		{"secure system", Proc{PID: 188, Name: "Secure System", ExePath: ``}, false, Skip},
		{"sibling agent", Proc{PID: 904, Name: "opencode.exe", ExePath: `C:\tools\opencode.exe`}, false, Skip},
		{"antigravity agent", Proc{PID: 905, Name: "Antigravity.exe", ExePath: `C:\Users\u\AppData\Local\Programs\Antigravity\Antigravity.exe`}, false, Skip},
		{"openclaw agent", Proc{PID: 906, Name: "openclaw.exe", ExePath: `C:\tools\openclaw.exe`}, false, Skip},
		{"t3 code agent", Proc{PID: 907, Name: "T3 Code.exe", ExePath: `C:\Users\u\T3 Code.exe`}, false, Skip},
		{"t3-code agent", Proc{PID: 908, Name: "t3-code.exe", ExePath: `C:\Users\u\t3-code.exe`}, false, Skip},
		{"windows fake prefix", Proc{PID: 909, Name: "app.exe", ExePath: `C:\WindowsFake\app.exe`}, false, Freeze},
	}
	for _, c := range cases {
		got, _ := Decide(c.p, c.deep)
		if got != c.want {
			t.Errorf("%s: want %s got %s", c.name, c.want, got)
		}
	}
}
