package freeze

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	labRatEnv = "CLAMSHELL_LAB_RAT"

	// A throttled rat gets only what one busy core has left over, so be patient.
	answerWait = 2 * time.Minute
)

// labRat is this test binary re-run as a harmless process that obeys commands on stdin.
type labRat struct {
	t     *testing.T
	id    ProcID
	cmd   *exec.Cmd
	stdin io.WriteCloser
	lines chan string
}

func ratCommand(mode string) *exec.Cmd {
	cmd := exec.Command(os.Args[0], "-test.run=^TestLabRatProcess$")
	cmd.Env = append(os.Environ(), labRatEnv+"="+mode)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	return cmd
}

func startRat(t *testing.T, tweak ...func(*exec.Cmd)) *labRat {
	t.Helper()
	cmd := ratCommand("normal")
	for _, f := range tweak {
		f(cmd)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start lab rat: %v", err)
	}
	r := &labRat{t: t, cmd: cmd, stdin: stdin, lines: make(chan string, 16)}
	go func() {
		s := bufio.NewScanner(stdout)
		for s.Scan() {
			r.lines <- s.Text()
		}
		close(r.lines)
	}()
	t.Cleanup(r.kill)
	if r.id, err = Identify(cmd.Process.Pid); err != nil {
		t.Fatal(err)
	}
	r.ask("ping")
	return r
}

func (r *labRat) kill() {
	_ = r.cmd.Process.Kill()
	_ = r.stdin.Close()
	_ = r.cmd.Wait()
}

func (r *labRat) send(line string) {
	r.t.Helper()
	if _, err := fmt.Fprintln(r.stdin, line); err != nil {
		r.t.Fatal(err)
	}
}

func (r *labRat) reply(wait time.Duration) (string, bool) {
	select {
	case s, ok := <-r.lines:
		return s, ok
	case <-time.After(wait):
		return "", false
	}
}

func (r *labRat) ask(line string) string {
	r.t.Helper()
	r.send(line)
	s, ok := r.reply(answerWait)
	if !ok {
		r.t.Fatalf("lab rat did not answer %q", line)
	}
	return s
}

func (r *labRat) askJSON(verb string, arg any) {
	r.t.Helper()
	b, err := json.Marshal(arg)
	if err != nil {
		r.t.Fatal(err)
	}
	if got := r.ask(verb + " " + string(b)); got != "ok" {
		r.t.Fatalf("%s: %s", verb, got)
	}
}

// spawn makes the rat start a rat of its own. A "normal" one dies with its parent, an
// "orphan" survives it for a while.
func (r *labRat) spawn(mode string) ProcID {
	r.t.Helper()
	var id ProcID
	if err := json.Unmarshal([]byte(r.ask("spawn "+mode)), &id); err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() {
		if h, err := open(id, windows.PROCESS_TERMINATE); err == nil {
			_ = windows.TerminateProcess(h, 1)
			_ = windows.CloseHandle(h)
		}
	})
	return id
}

func (r *labRat) mustRun(what string) {
	r.t.Helper()
	if got := r.ask("ping"); got != "pong" {
		r.t.Fatalf("%s: got %q", what, got)
	}
}

func TestLabRatProcess(t *testing.T) {
	if os.Getenv(labRatEnv) == "" {
		t.Skip("only runs as a lab rat")
	}
	var children []io.Closer // keeps the pipes open so grandchildren live as long as we do
	report := func(err error) {
		if err != nil {
			fmt.Println("error:", err)
			return
		}
		fmt.Println("ok")
	}
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		verb, arg, _ := strings.Cut(in.Text(), " ")
		switch verb {
		case "ping":
			fmt.Println("pong")
		case "suspend":
			var id ProcID
			_ = json.Unmarshal([]byte(arg), &id)
			report(Suspend(id))
		case "throttle":
			var th Throttled
			_ = json.Unmarshal([]byte(arg), &th)
			report(ApplyThrottle(th))
		case "spawn":
			cmd := ratCommand(arg)
			p, err := cmd.StdinPipe()
			if err == nil {
				err = cmd.Start()
			}
			if err != nil {
				report(err)
				continue
			}
			children = append(children, p)
			id, _ := Identify(cmd.Process.Pid)
			b, _ := json.Marshal(id)
			fmt.Println(string(b))
		}
	}
	for _, c := range children {
		_ = c.Close()
	}
	if os.Getenv(labRatEnv) == "orphan" {
		time.Sleep(30 * time.Second)
	}
	os.Exit(0)
}

// denyAll starts a rat that no other process may open.
func denyAll(t *testing.T) func(*exec.Cmd) {
	sd, err := windows.SecurityDescriptorFromString("D:P")
	if err != nil {
		t.Fatal(err)
	}
	return func(cmd *exec.Cmd) {
		cmd.SysProcAttr.ProcessAttributes = &syscall.SecurityAttributes{
			Length:             uint32(unsafe.Sizeof(syscall.SecurityAttributes{})),
			SecurityDescriptor: uintptr(unsafe.Pointer(sd)),
		}
	}
}

type settings struct {
	priority uint32
	affinity uint64
	eco      uint32
}

func read(t *testing.T, id ProcID) settings {
	t.Helper()
	h, err := open(id, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	class, err := windows.GetPriorityClass(h)
	if err != nil {
		t.Fatal(err)
	}
	cur, _, err := affinity(h)
	if err != nil {
		t.Fatal(err)
	}
	return settings{class, cur, getEco(h)}
}

func write(t *testing.T, id ProcID, s settings) {
	t.Helper()
	h, err := open(id, windows.PROCESS_SET_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	if err := windows.SetPriorityClass(h, s.priority); err != nil {
		t.Fatal(err)
	}
	if err := setAffinity(h, s.affinity); err != nil {
		t.Fatal(err)
	}
	if err := setEco(h, s.eco); err != nil {
		t.Fatal(err)
	}
}
