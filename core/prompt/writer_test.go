package prompt

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

const (
	current = Start + "\n" + Snippet + "\n" + End + "\n"
	stale   = Start + "\n" + oldSnippet + "\n" + End + "\n"
)

func crlf(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }

func file(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "CLAUDE.md")
	put(t, p, content)
	return p
}

func put(t *testing.T, p, content string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func get(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func install(t *testing.T, p string) {
	t.Helper()
	if err := Install(p); err != nil {
		t.Fatal(err)
	}
}

func uninstall(t *testing.T, p string) {
	t.Helper()
	if err := Uninstall(p); err != nil {
		t.Fatal(err)
	}
}

func TestInstall(t *testing.T) {
	for name, c := range map[string]struct{ in, want string }{
		"empty":            {"", current},
		"no newline":       {"hello", "hello\n" + current},
		"newline":          {"hello\n", "hello\n\n" + current},
		"crlf":             {"a\r\nb\r\n", "a\r\nb\r\n\r\n" + crlf(current)},
		"bom":              {bom + "hello\n", bom + "hello\n\n" + current},
		"bom, block first": {bom + stale, bom + current},
		"stale in place":   {"a\n\n" + stale + "\nb\n", "a\n\n" + current + "\nb\n"},
		"stale crlf":       {crlf("a\n\n" + stale + "\nb\n"), crlf("a\n\n" + current + "\nb\n")},
		"two blocks":       {"a\n\n" + stale + "\nb\n\n" + current, "a\n\n" + current + "\nb\n"},
		"end missing":      {"a\n\n" + Start + "\n" + oldSnippet + "\nmine\n", "a\n\n" + current + "mine\n"},
		"end missing, edited": {
			Start + "\nmine\n", current + "mine\n"},
		"end missing, then a full block": {
			Start + "\nmine\n\n" + stale + "\nb\n", current + "mine\n\nb\n"},
		"marker quoted in prose": {
			"Do not touch `" + Start + "`.\n", "Do not touch `" + Start + "`.\n\n" + current},
	} {
		t.Run(name, func(t *testing.T) {
			p := file(t, c.in)
			install(t, p)
			if got := get(t, p); got != c.want {
				t.Fatalf("got  %q\nwant %q", got, c.want)
			}
			if !IsInstalled(p) {
				t.Fatal("not reported as installed")
			}
			install(t, p)
			if got := get(t, p); got != c.want {
				t.Fatalf("second install changed the file: %q", got)
			}
		})
	}
}

func TestUninstallRestoresOriginal(t *testing.T) {
	for _, in := range []string{"", "hello", "hello\n", "hello\n\n", "a\r\nb\r\n", "a\r\nb", bom + "x\n", bom} {
		p := file(t, in)
		install(t, p)
		uninstall(t, p)
		if got := get(t, p); got != in {
			t.Errorf("%q came back as %q", in, got)
		}
	}
}

func TestUninstallElsewhereInFile(t *testing.T) {
	for in, want := range map[string]string{
		"a\n\n" + current + "\nb\n":             "a\n\nb\n",
		"a\n" + current + "b\n":                 "a\nb\n",
		"\n" + stale + "\nb\n":                  "b\n", // older versions put a newline first
		"a\n\n" + stale + "\n" + current + "\n": "a\n",
		"a\r\n\n" + stale:                       "a\r\n", // older versions ignored CRLF
		"a\n\n" + Start + "\nmine\n":            "a\n\nmine\n",
		"nothing here\n":                        "nothing here\n",
	} {
		p := file(t, in)
		uninstall(t, p)
		if got := get(t, p); got != want {
			t.Errorf("%q became %q, want %q", in, got, want)
		}
	}
	if err := Uninstall(filepath.Join(t.TempDir(), "none.md")); err != nil {
		t.Error(err)
	}
}

func TestBackup(t *testing.T) {
	for name, c := range map[string]struct{ cur, bak, want string }{
		"first":                         {"mine\n", "", "mine\n"},
		"keeps an existing good one":    {"mine now\n", "mine before\n", "mine before\n"},
		"good one beats one with block": {"a\n\n" + stale, "a\n", "a\n"},
		"replaces one with block":       {"mine\n", "mine\n\n" + stale, "mine\n"},
		"replaces a blank one":          {"mine\n", "\n", "mine\n"},
	} {
		p := file(t, c.cur)
		if c.bak != "" {
			put(t, p+".bak", c.bak)
		}
		install(t, p)
		if got := get(t, p+".bak"); got != c.want {
			t.Errorf("%s: backup is %q, want %q", name, got, c.want)
		}
	}
	p := file(t, "")
	install(t, p)
	if _, err := os.Stat(p + ".bak"); err == nil {
		t.Error("backed up an empty file")
	}
}

func TestUTF16IsRefused(t *testing.T) {
	const in = "\xFF\xFEh\x00i\x00"
	p := file(t, in)
	if err := Install(p); !errors.Is(err, ErrNotUTF8) {
		t.Fatalf("got %v", err)
	}
	if get(t, p) != in {
		t.Fatal("file changed")
	}
}

func TestInstallCreatesNestedFileAndLeavesNoTemp(t *testing.T) {
	p := filepath.Join(t.TempDir(), ".claude", "nested", "CLAUDE.md")
	if IsInstalled(p) {
		t.Fatal("installed before install")
	}
	install(t, p)
	if !IsInstalled(p) {
		t.Fatal("not installed")
	}
	uninstall(t, p)
	if IsInstalled(p) {
		t.Fatal("still installed")
	}
	if es, _ := os.ReadDir(filepath.Dir(p)); len(es) != 1 {
		t.Fatalf("stray files: %v", es)
	}
}

func TestWriteKeepsPermissionsAndAttributes(t *testing.T) {
	p := file(t, "mine\n")
	const info = windows.DACL_SECURITY_INFORMATION
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;WD)")
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(p, windows.SE_FILE_OBJECT, info|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
	name, _ := windows.UTF16PtrFromString(p)
	if err := windows.SetFileAttributes(name, windows.FILE_ATTRIBUTE_HIDDEN); err != nil {
		t.Fatal(err)
	}
	describe := func() string {
		sd, err := windows.GetNamedSecurityInfo(p, windows.SE_FILE_OBJECT, info)
		if err != nil {
			t.Fatal(err)
		}
		return sd.String()
	}
	before := describe()
	install(t, p)
	if after := describe(); after != before {
		t.Errorf("permissions changed from %s to %s", before, after)
	}
	if a, _ := windows.GetFileAttributes(name); a&windows.FILE_ATTRIBUTE_HIDDEN == 0 {
		t.Error("hidden attribute lost")
	}
}

func TestWriteFollowsSymlink(t *testing.T) {
	target := file(t, "mine\n")
	link := filepath.Join(t.TempDir(), "AGENTS.md")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("symlinks need developer mode:", err)
	}
	install(t, link)
	if fi, _ := os.Lstat(link); fi.Mode()&os.ModeSymlink == 0 || !IsInstalled(target) {
		t.Fatal("link was replaced instead of its target")
	}
}

func TestOutdatedAndRefresh(t *testing.T) {
	legacy := "\n" + stale // what the first version appended, right after the user's text
	edited := Start + "\nsomething else\n" + End + "\n"
	for name, c := range map[string]struct {
		in, want string
		outdated bool
	}{
		"current":         {"a\n\n" + current + "\nb\n", "a\n\n" + current + "\nb\n", false},
		"current crlf":    {crlf("a\n\n" + current), crlf("a\n\n" + current), false},
		"legacy":          {"a\n" + legacy + "b\n", "a\n\n" + current + "b\n", true},
		"legacy, no line": {"a" + legacy, "a\n" + current, true},
		"legacy in crlf": {
			crlf("a\nb\nc\n") + legacy + crlf("d\ne\n"),
			crlf("a\nb\nc\n") + "\n" + crlf(current) + crlf("d\ne\n"), true},
		"edited":      {"a\n" + edited + "b\n", "a\n" + current + "b\n", true},
		"twice":       {current + "\nb\n\n" + stale, current + "\nb\n", true},
		"none":        {"mine\n", "mine\n", false},
		"only quoted": {"use `" + Start + "`\n", "use `" + Start + "`\n", false},
		"empty":       {"", "", false},
	} {
		t.Run(name, func(t *testing.T) {
			p := file(t, c.in)
			if got := Outdated(p); got != c.outdated {
				t.Fatalf("outdated = %v", got)
			}
			updated, err := RefreshInstalled(p)
			if err != nil || (len(updated) == 1) != c.outdated {
				t.Fatalf("updated %v, %v", updated, err)
			}
			if got := get(t, p); got != c.want {
				t.Fatalf("got  %q\nwant %q", got, c.want)
			}
			if Outdated(p) {
				t.Fatal("still outdated")
			}
		})
	}
}

func TestRefreshCreatesNothingAndGoesOnAfterAnError(t *testing.T) {
	dir := t.TempDir()
	locked, old := file(t, stale), file(t, stale)
	name, _ := windows.UTF16PtrFromString(locked)
	h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	updated, err := RefreshInstalled(filepath.Join(dir, "none", "AGENTS.md"), locked, old)
	if err == nil || len(updated) != 1 || updated[0] != old || Outdated(old) {
		t.Fatalf("updated %v, %v", updated, err)
	}
	if es, _ := os.ReadDir(dir); len(es) != 0 {
		t.Fatalf("created %v", es)
	}
}
