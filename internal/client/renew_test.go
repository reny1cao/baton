package client

import (
	"bytes"
	"context"
	"io"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	. "github.com/reny1cao/baton/internal/wire"
)

// line reads one line the way the MCP library does: in pieces, and not further.
func line(t *testing.T, l *lines) string {
	t.Helper()
	var out []byte
	for !bytes.HasSuffix(out, []byte("\n")) {
		p := make([]byte, 7)
		n, err := l.Read(p)
		if err != nil {
			t.Fatal(err, string(out))
		}
		out = append(out, p[:n]...)
	}
	return strings.TrimSpace(string(out))
}

func TestAnotherProgramGoesOnWhereThisOneStops(t *testing.T) {
	in, send := io.Pipe()
	var out bytes.Buffer
	tell := func(s string) { _, _ = send.Write([]byte(s)) }
	answer := func(l *lines, s string) {
		t.Helper()
		if _, err := l.Write([]byte(s + "\n")); err != nil {
			t.Fatal(err)
		}
	}
	const hello = `{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2099-01-01","clientInfo":{"name":"x"}}}`
	const ready = `{"jsonrpc":"2.0","method":"notifications/initialized"}`

	one := newLines(in, &out)
	go tell(hello + "\n" + ready + "\n" + `{"id":"0","method":"tools/call"}` + "\n" + `{"id":7,"meth`)
	same(t, line(t, one), hello)
	same(t, one.isFree(), false, "the greeting has no answer yet")
	answer(one, `{"jsonrpc":"2.0","id":0,"result":{"protocolVersion":"2025-06-18"}}`)
	same(t, line(t, one), ready)
	same(t, one.isFree(), true)
	same(t, line(t, one), `{"id":"0","method":"tools/call"}`)
	same(t, one.isFree(), false)
	answer(one, `{"id":0,"method":"notifications/progress"}`)
	answer(one, `{"id":0,"result":{}}`)
	same(t, one.isFree(), false, "0 and \"0\" are two requests")
	answer(one, `{"id":"0","result":{}}`)
	same(t, one.isFree(), true)

	var s saved
	one.mu.Lock()
	one.save(&s)
	one.mu.Unlock()
	same(t, string(s.Ahead), `{"id":7,"meth`)
	out.Reset()

	two := newLines(in, &out)
	two.takeOver(&s)
	// It is greeted again, with the version that was agreed on. The tool does not see the answer.
	greeting := line(t, two)
	has(t, greeting, `"2025-06-18"`, `"id":0`, `"initialize"`, `"name":"x"`)
	hasNot(t, greeting, "2099")
	next := make(chan string)
	go func() { next <- line(t, two) }()
	select {
	case s := <-next:
		t.Error("the rest waits until that is done", s)
	case <-time.After(50 * time.Millisecond):
	}
	same(t, two.isFree(), false)
	answer(two, `{"jsonrpc":"2.0","id":0,"result":{"protocolVersion":"2025-06-18"}}`)
	same(t, <-next, ready)
	same(t, out.String(), "")
	// And the line that came in two halves is whole.
	go tell("od\":\"tools/list\"}\n")
	same(t, line(t, two), `{"id":7,"method":"tools/list"}`)
	answer(two, `{"id":7,"result":{}}`)
	same(t, out.String(), `{"id":7,"result":{}}`+"\n")
	same(t, two.isFree(), true)

	// A third one, from the second.
	s = saved{}
	two.mu.Lock()
	two.save(&s)
	two.mu.Unlock()
	same(t, string(s.Ready), ready+"\n")
	has(t, string(s.Hello), "2025-06-18")
	send.Close()
	if _, err := two.Read(make([]byte, 9)); err != io.EOF {
		t.Error(err)
	}
	same(t, two.isFree(), false, "the tool is gone, so nothing takes over")
}

func TestARequestToHearOfChangesIsAskedAgain(t *testing.T) {
	const listen = `{"id":3,"method":"subscriptions/listen","params":{}}` + "\n"
	l := newLines(strings.NewReader(listen+`{"id":4,"method":"subscriptions/listen"}`+"\n"+`{"method":"notifications/cancelled","params":{"requestId":4}}`+"\n"), io.Discard)
	for range 3 {
		line(t, l)
	}
	same(t, l.isFree(), true, "it stays open for hours")
	var s saved
	l.save(&s)
	next := newLines(strings.NewReader(""), io.Discard)
	next.takeOver(&s)
	same(t, line(t, next), strings.TrimSpace(listen))
	if _, err := next.Read(make([]byte, 9)); err != io.EOF {
		t.Error(err)
	}
}

func TestTheNextProgramKnowsWhatWasSent(t *testing.T) {
	one := &Baton{recent: map[string]sent{"x": {time.Now(), &Envelope{ID: "q-1"}, true}}, offered: map[string]bool{"h-1": true}}
	two := &Baton{recent: map[string]sent{}, offered: map[string]bool{}}
	var s saved
	one.handOver(&s)
	two.takeOver(&s)
	same(t, two.offered, one.offered)
	same(t, two.recent["x"].env.ID, "q-1")
	same(t, two.recent["x"].unsure, true)
}

func TestTheNewestVersionListens(t *testing.T) {
	defer os.Remove(lockPath())
	defer register("0.2.10")()
	parent := os.Getppid()
	hold := func(version string) {
		t.Helper()
		_ = os.WriteFile(lockPath(), []byte(strconv.Itoa(parent)), 0o600)
		if os.Remove(runningPath(parent)); version != "" {
			_ = writePrivate(runningPath(parent), []byte(version))
		}
	}
	defer os.Remove(runningPath(parent))
	for version, over := range map[string]bool{"": true, "0.2.9": true, "0.2.10": false, "0.3.0": false} {
		hold(version)
		same(t, lead(), false, "the other one has to see it first")
		same(t, lead(), over, "from "+version)
	}
	// What cannot say its own version does not push others away.
	os.Remove(runningPath(os.Getpid()))
	hold("")
	lead()
	same(t, lead(), false)
}

func TestTheNamesOfAppsPeopleKnow(t *testing.T) {
	for path, name := range map[string]string{
		"/Users/x/Library/Application Support/Claude/claude-code/2.1/claude.app/Contents/MacOS/claude":                  "Claude",
		"/Applications/ChatGPT.app/Contents/Resources/codex-cli/CodexCLI.app/Contents/MacOS/codex":                      "ChatGPT",
		"/Applications/Cursor.app/Contents/Frameworks/Cursor Helper (Plugin).app/Contents/MacOS/Cursor Helper (Plugin)": "Cursor",
		"opencode": "Opencode", "-zsh": "", "/bin/sh": "", "node": "", "": "",
	} {
		same(t, appName(path), name, path)
	}
}

func TestDoctorKnowsWhichToolsHaveBaton(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	t.Setenv("CODEX_HOME", "")
	t.Setenv("PATH", "")
	for _, tool := range Tools {
		same(t, tool.starts(), "", tool.Name)
		if err := tool.set(tool.settings()[0], &Launch{Command: "/x/baton"}); err != nil {
			t.Fatal(err)
		}
		same(t, tool.starts(), "/x/baton", tool.Name)
	}
}

// The newest protocol sends no answer to what was cancelled. That must not keep a copy old, and a message that is on its way out must still get there.
func TestACancelledCallDoesNotHoldBackAnUpdate(t *testing.T) {
	a, b := io.Pipe()
	c, d := io.Pipe()
	l := newLines(a, d)
	to := mcp.NewServer(&mcp.Implementation{Name: "x", Version: "1"}, nil)
	to.AddReceivingMiddleware(l.count)
	began, end := make(chan bool), make(chan bool)
	mcp.AddTool(to, &mcp.Tool{Name: "slow"}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
		began <- true
		<-end // it does not stop halfway
		return &mcp.CallToolResult{}, nil, nil
	})
	if _, err := to.Connect(t.Context(), &mcp.IOTransport{Reader: l, Writer: l}, nil); err != nil {
		t.Fatal(err)
	}
	tool, err := mcp.NewClient(&mcp.Implementation{Name: "x", Version: "1"}, nil).Connect(t.Context(), &mcp.IOTransport{Reader: c, Writer: b}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	go func() { <-began; cancel() }()
	if _, err := tool.CallTool(ctx, &mcp.CallToolParams{Name: "slow", Arguments: struct{}{}}); err == nil {
		t.Fatal("it was not cancelled")
	}
	asked := func() int { l.mu.Lock(); defer l.mu.Unlock(); return len(l.asked) }
	for limit := time.Now().Add(5 * time.Second); asked() > 0 && time.Now().Before(limit); {
		time.Sleep(time.Millisecond)
	}
	same(t, asked(), 0)
	same(t, l.isFree(), false, "it is still at work")
	close(end)
	for limit := time.Now().Add(5 * time.Second); !l.isFree() && time.Now().Before(limit); {
		time.Sleep(time.Millisecond)
	}
	same(t, l.isFree(), true)
}

func TestTwoListenersNeverRunAtOnce(t *testing.T) {
	var now, most, runs atomic.Int32
	start := oneAtATime(t.Context(), func(ctx context.Context) {
		most.Store(max(most.Load(), now.Add(1)))
		runs.Add(1)
		<-ctx.Done()
		if runs.Load() == 1 {
			time.Sleep(2500 * time.Millisecond) // a notification that takes long
		}
		now.Add(-1)
	})
	stop := start()
	for runs.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	same(t, stop(), false, "it is not over yet")
	stop = start()
	for limit := time.Now().Add(5 * time.Second); runs.Load() < 2 && time.Now().Before(limit); {
		time.Sleep(time.Millisecond)
	}
	same(t, stop(), true)
	same(t, []int32{runs.Load(), most.Load()}, []int32{2, 1})
}
