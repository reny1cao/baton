package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	. "github.com/reny1cao/baton/internal/wire"
)

// An update puts a new program in place, but the copies that AI tools have open
// would go on running the old one for days: a tool starts its copy once, and
// nobody restarts them all. So a copy that has nothing to do lets the new
// program take over its connection. The tool notices nothing.

// Resumes is what a program answers to "baton resumes" when it can take over
// from this one. It changes when what is handed over does.
const Resumes = "1"

const (
	resumeEnv = "BATON_RESUME"  // the file with what was handed over
	underEnv  = "BATON_STARTED" // set for a copy that an older one started, see handOn
	startNext = 75              // how such a copy ends when there is a still newer one

	renewEvery = 5 * time.Second // how often to look for a new program
)

// inPlace is true where a program can turn into another one. Elsewhere the old one starts it, and waits.
var inPlace = runtime.GOOS != "windows"

// ---- The connection to the AI tool ------------------------------------------------

// lines is stdin and stdout with one message on each line. It knows what is
// under way, so that nothing gets lost between two programs.
type lines struct {
	in      io.Reader
	out     io.Writer
	wait    func() bool // waits until there is something to read, and takes nothing. false or nil: that cannot be told
	arrived func()      // without wait: something was read, and nothing is being read now

	writing sync.Mutex // comes before mu, for whoever needs both

	mu    sync.Mutex
	ended error
	ahead []byte // read, and not given on yet
	given []byte // what is left of the line that is being given on
	// For a program that takes over: how the tool began, said again to this one. The
	// answer has the id mute and is not passed on, because the tool has had it. nil: wait for that.
	again [][]byte
	mute  string
	muted chan struct{}

	hello, ready []byte            // how the tool began
	spoken       string            // the protocol version both agreed on
	asked        map[string]bool   // the tool's requests that have no answer yet
	working      atomic.Int32      // uses of a tool that are not over, also when nobody waits for them
	standing     map[string][]byte // its requests to hear of changes, which stay open
}

func newLines(in io.Reader, out io.Writer) *lines {
	return &lines{in: in, out: out, muted: make(chan struct{}), asked: map[string]bool{}, standing: map[string][]byte{}}
}

// spoke is the part of a message that matters here.
type spoke struct {
	ID     json.RawMessage
	Method string
	Params struct {
		RequestID json.RawMessage
	}
	Result struct{ ProtocolVersion string }
}

func parts(line []byte) []spoke {
	if line = bytes.TrimSpace(line); bytes.HasPrefix(line, []byte("[")) {
		var all []spoke
		_ = json.Unmarshal(line, &all)
		return all
	}
	var one spoke
	_ = json.Unmarshal(line, &one) // what does not fit is not needed
	return []spoke{one}
}

// idKey is the same for one id, however it is written. No id is "".
func idKey(raw json.RawMessage) string {
	var v any
	if json.Unmarshal(raw, &v) != nil || v == nil {
		return ""
	}
	return fmt.Sprintf("%T %v", v, v)
}

// Read gives on whole lines only, so what is not given on can go to the next program.
func (l *lines) Read(p []byte) (int, error) {
	for {
		l.mu.Lock()
		if len(l.given) == 0 && len(l.again) > 0 && l.again[0] == nil {
			l.mu.Unlock()
			<-l.muted
			l.mu.Lock()
			l.again = l.again[1:]
		}
		if len(l.given) == 0 {
			l.next()
		}
		if len(l.given) > 0 {
			n := copy(p, l.given)
			l.given = l.given[n:]
			l.mu.Unlock()
			return n, nil
		}
		ended := l.ended
		l.mu.Unlock()
		if ended != nil {
			return 0, ended
		}
		l.fill()
	}
}

// next needs l.mu. It takes the next line that is there, and keeps in mind what it asks.
func (l *lines) next() {
	if len(l.again) > 0 {
		l.given, l.again = l.again[0], l.again[1:]
	} else if i := bytes.IndexByte(l.ahead, '\n'); i >= 0 {
		l.given, l.ahead = l.ahead[:i+1:i+1], l.ahead[i+1:]
	} else if l.ended != nil {
		l.given, l.ahead = l.ahead, nil
	}
	for _, m := range parts(l.given) {
		id := idKey(m.ID)
		switch {
		case m.Method == "notifications/initialized":
			l.ready = bytes.Clone(l.given)
		case m.Method == "notifications/cancelled":
			// There may be no answer to this one any more. What it still does is in working.
			delete(l.asked, idKey(m.Params.RequestID))
			delete(l.standing, idKey(m.Params.RequestID))
		case m.Method == "" || id == "":
		case m.Method == "subscriptions/listen":
			l.standing[id] = bytes.Clone(l.given)
		default:
			if m.Method == "initialize" {
				l.hello = bytes.Clone(l.given)
			}
			l.asked[id] = true
		}
	}
}

func (l *lines) fill() {
	chunk := make([]byte, 64<<10)
	if l.wait != nil && l.wait() {
		l.mu.Lock() // whoever holds this knows that nothing is being read
		defer l.mu.Unlock()
		if l.ended == nil {
			n, err := l.in.Read(chunk)
			l.ahead, l.ended = append(l.ahead, chunk[:n]...), err
		}
		return
	}
	n, err := l.in.Read(chunk)
	l.mu.Lock()
	l.ahead, l.ended = append(l.ahead, chunk[:n]...), err
	l.mu.Unlock()
	if err == nil && l.arrived != nil {
		l.arrived()
	}
}

func (l *lines) Write(p []byte) (int, error) {
	l.writing.Lock() // until it is out, so no other program takes over halfway
	defer l.writing.Unlock()
	l.mu.Lock()
	said, muted := parts(p), false
	for _, m := range said {
		id := idKey(m.ID)
		if m.Method != "" || id == "" {
			continue
		}
		// Before the tool sees the answer, because then it may ask the next thing.
		delete(l.asked, id)
		delete(l.standing, id)
		if l.mute != "" && id == l.mute {
			l.mute, muted = "", true
			close(l.muted)
			continue
		}
		l.spoken = first(m.Result.ProtocolVersion, l.spoken)
	}
	l.mu.Unlock()
	if muted {
		return len(p), nil
	}
	return l.out.Write(p)
}

func (l *lines) Close() error { return nil }

// free needs l.mu. It is true when nothing is under way.
func (l *lines) free() bool {
	return l.ended == nil && len(l.asked) == 0 && l.working.Load() == 0 && len(l.given) == 0 && len(l.again) == 0
}

func (l *lines) isFree() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.free()
}

// ---- What is handed over -----------------------------------------------------------

type saved struct {
	Hello, Ready []byte
	Spoken       string
	Standing     [][]byte
	Ahead        []byte
	// What went out lately, so that an agent that tries again does not send it twice.
	Sent    []savedSent
	Offered []string
}
type savedSent struct {
	What   string
	At     time.Time
	Env    *Envelope
	Unsure bool
}

// save needs l.mu.
func (l *lines) save(to *saved) {
	to.Hello, to.Ready, to.Spoken, to.Ahead = l.hello, l.ready, l.spoken, l.ahead
	to.Standing = slices.Collect(maps.Values(l.standing))
}

// takeOver makes this program go on where another one stopped.
func (l *lines) takeOver(from *saved) {
	l.ahead = from.Ahead
	if from.Hello != nil {
		l.mute = idKey(parts(from.Hello)[0].ID)
		l.again = append(l.again, inVersion(from.Hello, from.Spoken), nil)
	} else {
		close(l.muted)
	}
	if from.Ready != nil {
		l.again = append(l.again, from.Ready)
	}
	l.again = append(l.again, from.Standing...)
}

// count keeps in mind which uses of a tool are not over. A message that is on its way out must get there.
func (l *lines) count(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		if method == "tools/call" {
			l.working.Add(1)
			defer l.working.Add(-1)
		}
		return next(ctx, method, req)
	}
}

// announce tells the tool that there may be other things to use now.
func (l *lines) announce(ctx context.Context, session *mcp.ServerSession, from *saved) {
	if from.Ready != nil {
		_, _ = l.Write([]byte(`{"jsonrpc":"2.0","method":"notifications/tools/list_changed"}` + "\n"))
	}
	if len(from.Standing) > 0 {
		time.Sleep(time.Second) // these are asked again first
		_ = session.NotifyToolListChanged(ctx, nil)
	}
}

// inVersion is a greeting that asks for the version which was agreed on, whatever the tool asked for then.
func inVersion(hello []byte, version string) []byte {
	var m, p map[string]json.RawMessage
	if version == "" || json.Unmarshal(hello, &m) != nil || json.Unmarshal(m["params"], &p) != nil || p == nil {
		return hello
	}
	p["protocolVersion"], _ = json.Marshal(version)
	m["params"], _ = json.Marshal(p)
	out, _ := json.Marshal(m)
	return append(out, '\n')
}

func (b *Baton) handOver(to *saved) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for what, s := range b.recent {
		to.Sent = append(to.Sent, savedSent{what, s.at, s.env, s.unsure})
	}
	to.Offered = slices.Collect(maps.Keys(b.offered))
}
func (b *Baton) takeOver(from *saved) {
	for _, s := range from.Sent {
		b.recent[s.What] = sent{s.At, s.Env, s.Unsure}
	}
	for _, id := range from.Offered {
		b.offered[id] = true
	}
}

// resumed is what another program handed to this one, or nil. The file is gone after this.
func resumed() (from *saved, path string, err error) {
	path = os.Getenv(resumeEnv)
	os.Unsetenv(resumeEnv)
	if path == "" {
		return nil, Home("resume", strconv.Itoa(os.Getpid())+".json"), nil
	}
	defer os.Remove(path)
	from = &saved{}
	return from, path, readJSON(path, from)
}

// ---- The new program ----------------------------------------------------------------

type renewer struct {
	lines *lines
	path  string // where to leave what is handed over
	under bool   // an older program started this one, and waits for it

	now os.FileInfo // the program that this copy runs. nil: not the installed one, so updates are not for it

	mu    sync.Mutex
	next  os.FileInfo // a newer one that can take over
	tried os.FileInfo // a newer one that cannot, or did not start

	collect    func(*saved)
	pause      func() bool // stops what goes on by itself, such as showing notifications. false: not now
	unpause    func()      // when it did not work out
	unregister func()      // before another program takes this one's place, but not its id
}

// oneAtATime starts run, and stops it. Stopping is false when that takes long. A
// next one then waits for it: two would both show the notification that is on its way out.
func oneAtATime(ctx context.Context, run func(context.Context)) (start func() (stop func() bool)) {
	last := make(chan struct{})
	close(last)
	return func() func() bool {
		ctx, stop := context.WithCancel(ctx)
		before, done := last, make(chan struct{})
		last = done
		go func() {
			defer close(done)
			if <-before; ctx.Err() == nil {
				run(ctx)
			}
		}()
		return func() bool {
			stop()
			select {
			case <-done:
				return true
			case <-time.After(2 * time.Second):
				return false
			}
		}
	}
}

// installed is the program in Baton's folder, if that is what runs here.
func installed() os.FileInfo {
	self, err := os.Executable()
	if err != nil {
		return nil
	}
	a, err1 := os.Stat(self)
	b, err2 := os.Stat(program())
	if err1 != nil || err2 != nil || !os.SameFile(a, b) {
		return nil
	}
	return b
}

// sameProgram also compares the time, because a new file can get the number of one that is gone.
func sameProgram(a, b os.FileInfo) bool {
	return a != nil && b != nil && os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

// look finds out whether there is a newer program that can take over.
func (r *renewer) look(ctx context.Context) bool {
	now, err := os.Stat(program())
	if err != nil || sameProgram(now, r.now) {
		return false
	}
	r.mu.Lock()
	next, tried := r.next, r.tried
	r.mu.Unlock()
	if sameProgram(now, next) || sameProgram(now, tried) {
		return sameProgram(now, next)
	}
	soon, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(soon, program(), "resumes")
	hideWindow(cmd)
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err == nil && strings.TrimSpace(string(out)) == Resumes {
		r.next = now
		return true
	}
	r.next, r.tried = nil, now // from before all this, or after a change to it. This copy stays until its tool closes
	return false
}

// watch replaces this copy soon after an update.
func (r *renewer) watch(ctx context.Context, every time.Duration) {
	for r.now != nil {
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
		// Where a read that is under way would take the next message from the new
		// program, that one starts when a message has come, see fill.
		if r.look(ctx) && r.lines.wait != nil {
			r.swap()
		}
	}
}

// arrived is called with nothing being read.
func (r *renewer) arrived() {
	r.mu.Lock()
	ready := r.next != nil
	r.mu.Unlock()
	if ready && r.lines.wait == nil {
		r.swap()
	}
}

// swap returns only when the new program did not start, or when there is something to do first.
func (r *renewer) swap() {
	if !r.lines.isFree() {
		return
	}
	defer r.unpause()
	if !r.pause() {
		return
	}
	l := r.lines
	if !l.writing.TryLock() {
		return
	}
	defer l.writing.Unlock()
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.free() {
		return
	}
	var s saved
	l.save(&s)
	r.collect(&s)
	data, err := json.Marshal(s)
	if err == nil {
		err = writePrivate(r.path, data)
	}
	if err == nil {
		err = r.handOn()
	}
	os.Remove(r.path)
	r.mu.Lock()
	r.next, r.tried = nil, r.next
	r.mu.Unlock()
	log.Printf("the new version did not start, so this one goes on: %v", err)
}

// handOn returns only when that failed.
func (r *renewer) handOn() error {
	env := append(os.Environ(), resumeEnv+"="+r.path)
	if inPlace {
		return become(program(), append([]string{program()}, os.Args[1:]...), env)
	}
	if r.under {
		r.unregister()
		os.Exit(startNext) // the one that started this starts the next, so there are never more than two
	}
	for started := false; ; started = true {
		cmd := exec.Command(program(), os.Args[1:]...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr, cmd.Env = os.Stdin, os.Stdout, os.Stderr, append(env, underEnv+"=1")
		hideWindow(cmd)
		err := cmd.Start()
		if err != nil && !started {
			return err
		}
		if err != nil {
			os.Exit(1)
		}
		r.unregister()
		_ = cmd.Wait()
		if code := cmd.ProcessState.ExitCode(); code != startNext || !exists(r.path) {
			os.Exit(max(0, code))
		}
	}
}

// ---- Which copies run --------------------------------------------------------------------

func runningPath(pid int) string { return Home("running", strconv.Itoa(pid)) }

// register writes down which version this copy runs, for the others and for doctor.
func register(version string) (unregister func()) {
	if !exists(Home()) {
		return func() {}
	}
	for _, dir := range []string{"running", "resume"} {
		old, _ := filepath.Glob(Home(dir, "*"))
		for _, f := range old {
			if pid, _ := strconv.Atoi(strings.TrimSuffix(filepath.Base(f), ".json")); pid > 0 && pid != os.Getpid() && !alive(pid) {
				os.Remove(f)
			}
		}
	}
	path := runningPath(os.Getpid())
	_ = writePrivate(path, []byte(version))
	return func() { os.Remove(path) }
}

// versionOf is what a running copy runs. Versions before 0.2.2 do not say, and are "".
func versionOf(pid int) string { return strings.TrimSpace(readText(runningPath(pid))) }

// older is true for a copy that an update did not reach.
func older(theirs, mine string) bool { return theirs == "" || newer(mine, theirs) }

// oldCopies names the apps that have a copy of Baton open which is too old. It
// is given what the copy runs, see versionOf. Where the system does not list
// programs, it is not certain that these are all.
func oldCopies(old func(version string) bool) (apps []string, certain bool) {
	if runtime.GOOS == "windows" {
		return nil, false
	}
	list := func(what string) map[int]string {
		cmd := exec.Command("ps", "-axo", "pid=,"+what+"=")
		cmd.Env = append(os.Environ(), "LC_ALL="+utf8Locale) // or it garbles 雷 in a path
		out, err := cmd.Output()
		all := map[int]string{}
		for line := range strings.Lines(string(out)) {
			id, rest, _ := strings.Cut(strings.TrimSpace(line), " ")
			if pid, e := strconv.Atoi(id); e == nil && err == nil {
				all[pid] = strings.TrimSpace(rest)
			}
		}
		return all
	}
	args, parents, names := list("args"), list("ppid"), list("comm")
	if len(args) == 0 || len(parents) == 0 || len(names) == 0 {
		return nil, false
	}
	first := Home("app", "dist", "baton.mjs") + " mcp" // how the first version ran
	for _, pid := range slices.Sorted(maps.Keys(args)) {
		a := args[pid] // but not the program that some apps start it with, which has its whole line after --
		if a != program()+" mcp" && (!strings.HasSuffix(a, " "+first) || strings.Contains(a, " -- ")) || !old(versionOf(pid)) {
			continue
		}
		app := "an AI tool"
		for at, n := pid, 0; n < 5; n++ {
			at, _ = strconv.Atoi(parents[at])
			if at <= 1 {
				break
			}
			if name := appName(names[at]); name != "" {
				app = name
				break
			}
		}
		if !slices.ContainsFunc(apps, func(x string) bool { return strings.EqualFold(x, app) }) {
			apps = append(apps, app)
		}
	}
	return apps, true
}

// Each of these systems has it, whatever language the person uses.
var utf8Locale = map[bool]string{true: "en_US.UTF-8", false: "C.UTF-8"}[runtime.GOOS == "darwin"]

// appName is what people call a program: "ChatGPT" for all that is in ChatGPT.app. Shells and the like are not what they look for.
func appName(path string) string {
	for _, part := range strings.Split(path, "/") {
		if name, ok := strings.CutSuffix(part, ".app"); ok {
			return upper(name)
		}
	}
	name := strings.TrimPrefix(filepath.Base(path), "-")
	if slices.Contains([]string{"", ".", "sh", "bash", "zsh", "dash", "fish", "login", "node", "bun", "baton"}, name) {
		return ""
	}
	return upper(name)
}

func upper(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

var errNoTakeover = errors.New("this system cannot do that")
