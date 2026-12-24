package test

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/reny1cao/baton/internal/client"
)

// built is the program under test with another version in it.
func built(t *testing.T, version string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), client.PlatformFile(runtime.GOOS, runtime.GOARCH))
	cmd := exec.Command("go", "build", "-ldflags", "-s -w -X main.version="+version, "-o", path, "..")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	return path
}

func soon(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(40 * time.Second); !ok(); time.Sleep(100 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("this did not happen: " + what)
		}
	}
}

// asker is an AI tool that stays open, and never stops asking.
type asker struct {
	*person
	session        *mcp.ClientSession
	pid            string
	told, answered atomic.Int32
	stop           chan struct{}
	stopped        chan error
}

func (p *person) opens(name string) *asker {
	p.t.Helper()
	a := &asker{person: p, stop: make(chan struct{}), stopped: make(chan error, 1)}
	c := p.server(".cursor", "mcp.json")
	cmd := exec.Command(c.Command, c.Args...)
	cmd.Dir, cmd.Env = filepath.Join(p.home, "work"), p.env
	s, err := mcp.NewClient(&mcp.Implementation{Name: name, Version: "1"}, &mcp.ClientOptions{
		ToolListChangedHandler: func(context.Context, *mcp.ToolListChangedRequest) { a.told.Add(1) },
	}).Connect(p.t.Context(), &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		p.t.Fatal(err)
	}
	a.session, a.pid = s, strconv.Itoa(cmd.Process.Pid)
	go func() {
		for {
			select {
			case <-a.stop:
				a.stopped <- s.Close()
				return
			case <-time.After(20 * time.Millisecond):
			}
			r, err := s.CallTool(p.t.Context(), &mcp.CallToolParams{Name: "inbox"})
			if err == nil && (r.IsError || !strings.Contains(r.Content[0].(*mcp.TextContent).Text, "登录页改版")) {
				err = errors.New("another answer")
			}
			if err != nil {
				a.stopped <- err
				return
			}
			a.answered.Add(1)
		}
	}()
	return a
}

// goesOn fails when the tool got no answer to something, or gets none any more.
func (a *asker) goesOn() {
	a.t.Helper()
	before := a.answered.Load()
	soon(a.t, "it answers", func() bool {
		select {
		case err := <-a.stopped:
			a.t.Fatal(err)
		default:
		}
		return a.answered.Load() > before+5
	})
}
func (a *asker) closes() {
	a.t.Helper()
	close(a.stop)
	if err := <-a.stopped; err != nil {
		a.t.Error("not every question got its answer, or it did not end by itself: ", err)
	}
}

// speaks is an AI tool of today, which speaks an older version of the protocol. It writes lines, and gets lines.
func (p *person) speaks() (write func(string), next func() string) {
	p.t.Helper()
	c := p.server(".cursor", "mcp.json")
	cmd := exec.Command(c.Command, c.Args...)
	cmd.Dir, cmd.Env = filepath.Join(p.home, "work"), p.env
	in, err1 := cmd.StdinPipe()
	out, err2 := cmd.StdoutPipe()
	if err := errors.Join(err1, err2, cmd.Start()); err != nil {
		p.t.Fatal(err)
	}
	p.t.Cleanup(func() { in.Close(); _ = cmd.Wait() })
	lines := make(chan string, 9)
	go func() {
		for r := bufio.NewReader(out); ; {
			s, err := r.ReadString('\n')
			if err != nil {
				close(lines)
				return
			}
			lines <- s
		}
	}()
	return func(s string) { _, _ = in.Write([]byte(s)) }, func() string {
		p.t.Helper()
		select {
		case s := <-lines:
			return s
		case <-time.After(40 * time.Second):
			p.t.Fatal("no answer")
		}
		return ""
	}
}

func (p *person) joins() {
	p.t.Helper()
	_, invite := teamServer(p.t, "")
	unix, win := invite()
	name, args := "/bin/sh", []string{"-c", unix}
	if windows {
		name, args = "powershell.exe", []string{"-NoProfile", "-ExecutionPolicy", "Restricted", "-Command", win}
	}
	if out, ok := p.run(nil, name, args...); !ok {
		p.t.Fatal(out)
	}
}
func (p *person) installed() string { return filepath.Join(p.home, ".baton", "bin", exe("baton")) }

// running gives the versions of all copies.
func (p *person) running() (versions []string) {
	files, _ := filepath.Glob(filepath.Join(p.home, ".baton", "running", "*"))
	for _, f := range files {
		versions = append(versions, read(f))
	}
	return
}

func TestAnUpdateReachesWhatIsOpen(t *testing.T) {
	t.Parallel()
	p := newPerson(t)
	p.joins()
	tool := p.opens("cursor")
	if v := p.running(); len(v) != 1 || v[0] == "9.0.1" {
		t.Fatal(v)
	}
	write, next := p.speaks()
	write(`{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"today","version":"1"}}}` + "\n")
	want(t, next(), `"id":0`, `"2025-06-18"`, `"listChanged":true`)
	write(`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" + `{"jsonrpc":"2.0","id":"half`) // the rest comes after the first update
	for i, version := range []string{"9.0.1", "9.0.2"} {
		out, ok := p.run(nil, built(t, version), "setup")
		if !ok {
			t.Fatal(out)
		}
		want(t, out, "Baton "+version+" is ready.", "AI tools that are open change to it by themselves.")
		wantNot(t, out, "Restart")
		changed := func(copies int) {
			t.Helper()
			soon(t, version+" takes over", func() bool {
				v := p.running() // always two, so the old ones do not go on beside them
				return len(v) == 2 && len(slices.DeleteFunc(v, func(v string) bool { return v != version })) == copies
			})
		}
		if windows {
			// There a copy that nobody uses changes when its tool says something, and the new
			// one answers that. Until then it looks for a new program every five seconds.
			changed(1)
			time.Sleep(8 * time.Second)
		} else {
			changed(2)
		}
		if i == 0 {
			write(`","method":"tools/list"}` + "\n")
			want(t, next()+next(), `"id":"half"`, `"withdraw"`, "notifications/tools/list_changed")
		} else {
			told := ""
			if !windows {
				told = next() // without having asked for anything
			}
			write(`{"jsonrpc":"2.0","id":0,"method":"tools/call","params":{"name":"inbox","arguments":{}}}` + "\n")
			if windows {
				told = next()
			}
			want(t, told+next(), "notifications/tools/list_changed", `"id":0`, "登录页改版")
		}
		changed(2)
		tool.goesOn()
		soon(t, "the tool hears that there may be new tools", func() bool { return tool.told.Load() > int32(i) })
	}
	if !windows && read(p.home, ".baton", "running", tool.pid) != "9.0.2" {
		t.Error("it is still the program that the tool started")
	}
	if left, _ := os.ReadDir(filepath.Join(p.home, ".baton", "resume")); len(left) > 0 {
		t.Error("what was handed over is still there", left)
	}
	tool.closes()
	soon(t, "the copy closes with its tool", func() bool { return len(p.running()) == 1 })
}

func TestWhatAnUpdateCannotReach(t *testing.T) {
	t.Parallel()
	p := newPerson(t)
	p.joins()
	tool := p.opens("cursor")
	version := p.running()

	// A new program that does not start leaves the old one alone.
	path := p.installed()
	if err := os.Rename(path, path+".old-1"); err != nil {
		t.Fatal(err)
	}
	write(t, path, "not a program")
	_ = os.Chmod(path, 0o755)
	time.Sleep(6 * time.Second)
	tool.goesOn()
	if v := p.running(); len(v) != 1 || v[0] != version[0] {
		t.Error(v)
	}
	if err := errors.Join(os.Remove(path), os.Rename(path+".old-1", path)); err != nil {
		t.Fatal(err)
	}
	doctor := func() string {
		out, _ := p.run(nil, path, "doctor") // the mail server here cannot pass all of it
		return out
	}
	if windows { // it does not list programs there
		want(t, doctor(), "✓ Program: "+version[0], "✓ Open AI tools: ", "✓ AI tools: set up in ")
		tool.closes()
		return
	}

	// A copy from before all this does not say its version, and cannot change by itself.
	listener := func() string { return read(p.home, ".baton", "listener") }
	soon(t, "it listens", func() bool { return listener() == tool.pid })
	if err := os.Remove(filepath.Join(p.home, ".baton", "running", tool.pid)); err != nil {
		t.Fatal(err)
	}
	want(t, doctor(), "✓ Program: "+version[0], "✗ Open AI tools: an older Baton still runs in ", "✓ AI tools: set up in ")
	out, _ := p.run(nil, path, "setup")
	want(t, out, "Restart ", "Others that are open change to it by themselves.")
	newer := p.opens("codex")
	soon(t, "the newer one listens", func() bool { return listener() == newer.pid })
	newer.closes()
	tool.closes()
}
