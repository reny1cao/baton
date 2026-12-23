// Package test runs the program itself, the way people do.
package test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/reny1cao/baton/internal/client"
	"github.com/reny1cao/baton/internal/server"
)

// A teammate's first minutes: paste the line from the invite, and use what it
// set up. The mail server is a stand-in, so this runs where Docker cannot, on
// Windows and macOS.

const windows = runtime.GOOS == "windows"

var program string // the one under test

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "baton-program-")
	if err != nil {
		panic(err)
	}
	program = filepath.Join(dir, client.PlatformFile(runtime.GOOS, runtime.GOARCH))
	build := exec.Command("go", "build", "-ldflags", "-s -w", "-o", program, "..")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		panic(string(out))
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

type person struct {
	t    *testing.T
	home string
	env  []string
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte(text), 0o644)); err != nil {
		t.Fatal(err)
	}
}
func read(path ...string) string {
	data, _ := os.ReadFile(filepath.Join(path...))
	return string(data)
}
func there(path ...string) bool { _, err := os.Lstat(filepath.Join(path...)); return err == nil }

// run gives what a command prints, and whether it succeeded.
func (p *person) run(extra []string, name string, args ...string) (string, bool) {
	p.t.Helper()
	ctx, cancel := context.WithTimeout(p.t.Context(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir, cmd.Env = filepath.Join(p.home, "work"), append(p.env[:len(p.env):len(p.env)], extra...)
	out, err := cmd.CombinedOutput()
	return strings.ReplaceAll(string(out), "\r\n", "\n"), err == nil
}
func (p *person) baton(args ...string) string {
	p.t.Helper()
	out, ok := p.run(nil, filepath.Join(p.home, ".baton", "bin", exe("baton")), args...)
	if !ok {
		p.t.Errorf("baton %s failed: %s", strings.Join(args, " "), out)
	}
	return out
}
func exe(s string) string {
	if windows {
		return s + ".exe"
	}
	return s
}

func want(t *testing.T, s string, parts ...string) {
	t.Helper()
	for _, x := range parts {
		if !strings.Contains(s, x) {
			t.Errorf("%q is missing in:\n%s", x, s)
		}
	}
}
func wantNot(t *testing.T, s string, parts ...string) {
	t.Helper()
	for _, x := range parts {
		if strings.Contains(s, x) {
			t.Errorf("%q should not be in:\n%s", x, s)
		}
	}
}

// mailServer knows just enough to let people join and to hold one handoff from Alex.
func mailServer(t *testing.T) *httptest.Server {
	handoff := fmt.Sprintf(`{"v":1,"id":"h-aaaaaaaa","kind":"handoff","at":%q,"from":"alex","to":["lei"],"thread":"h-aaaaaaaa","packet":{"title":"登录页改版","intent":"Only the phone layout is left."}}`, time.Now().UTC().Format(time.RFC3339))
	email, _ := json.Marshal(map[string]any{
		"id": "e1", "receivedAt": time.Now().UTC().Format(time.RFC3339), "keywords": map[string]bool{}, "mailboxIds": map[string]bool{"in": true}, "subject": "x",
		"headers": []any{map[string]string{"name": "Return-Path", "value": "<alex@team.internal>"}}, "textBody": []any{}, "bodyValues": map[string]any{"d": map[string]string{"value": handoff}},
		"attachments": []any{map[string]any{"partId": "d", "blobId": "b", "name": "baton.json", "type": "text/x-baton", "size": 1}},
	})
	answer := func(method string, a struct {
		IDs      []string
		Position int
	}, user string) string {
		switch method {
		case "Mailbox/get":
			return `{"list":[{"id":"d","role":"drafts"},{"id":"s","role":"sent"},{"id":"in","role":"inbox"}]}`
		case "Identity/get":
			return `{"list":[{"id":"i","email":"lei@team.internal"}]}`
		case "Email/get":
			if len(a.IDs) > 0 && user == "lei@team.internal" {
				return `{"state":"1","list":[` + string(email) + `],"notFound":[]}`
			}
			return `{"state":"1","list":[],"notFound":[]}`
		case "Email/query":
			if a.Position == 0 && user == "lei@team.internal" {
				return `{"ids":["e1"]}`
			}
			return `{"ids":[]}`
		case "Email/changes":
			return `{"created":[],"updated":[],"destroyed":[],"newState":"1","hasMoreChanges":false}`
		case "x:Account/query":
			return `{"ids":["a"]}`
		case "x:Account/get":
			return `{"list":[{"id":"a","emailAddress":"lei@team.internal"}]}`
		case "x:AppPassword/set":
			return `{"created":{"p":{"id":"1","secret":"secret-of-lei"}}}`
		case "x:AppPassword/get":
			return `{"list":[]}`
		}
		return `{}`
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, _, _ := r.BasicAuth()
		switch r.URL.Path {
		case "/jmap/session":
			fmt.Fprintf(w, `{"username":%q,"accounts":{"a":{}},"apiUrl":"http://x/jmap","uploadUrl":"http://x/jmap/up","downloadUrl":"http://x/jmap/down","eventSourceUrl":"http://x/jmap/events"}`, user)
		case "/jmap":
			var in struct{ MethodCalls [][3]json.RawMessage }
			_ = json.NewDecoder(r.Body).Decode(&in)
			var out []any
			for _, c := range in.MethodCalls {
				var method string
				var args struct {
					IDs      []string
					Position int
				}
				_, _ = json.Unmarshal(c[0], &method), json.Unmarshal(c[1], &args)
				out = append(out, []any{method, json.RawMessage(answer(method, args, user)), c[2]})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"methodResponses": out})
		case "/jmap/events":
			fmt.Fprint(w, ": hello\n\n")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(func() { s.CloseClientConnections(); s.Close() })
	return s
}

// teamServer is the real hub in front of that mail server.
func teamServer(t *testing.T, version string) (url string, invite func() (unix, windows string)) {
	t.Helper()
	mail := mailServer(t)
	programs := t.TempDir()
	data, _ := os.ReadFile(program)
	name := filepath.Base(program)
	write(t, filepath.Join(programs, name), string(data))
	write(t, filepath.Join(programs, "SHA256SUMS"), fmt.Sprintf("%x  other\n%x  %s\n", 0, sha256.Sum256(data), name))
	s := httptest.NewUnstartedServer(nil)
	url = "http://" + s.Listener.Addr().String()
	hub, err := server.NewHub(server.Options{StalwartURL: mail.URL, AdminPassword: "x", Domain: "team.internal", PublicURL: url, Team: "Team", Data: t.TempDir(), Programs: programs, Version: version})
	if err != nil {
		t.Fatal(err)
	}
	s.Config.Handler = hub
	s.Start()
	t.Cleanup(func() { s.CloseClientConnections(); s.Close() })
	return url, func() (string, string) {
		unix, win, err := hub.InviteLines("lei")
		if err != nil {
			t.Fatal(err)
		}
		return unix, win
	}
}

func newPerson(t *testing.T) *person {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir()) // on macOS it is behind a link
	if err != nil {
		t.Fatal(err)
	}
	// A name with a space, and not in Latin letters: both are common.
	home := filepath.Join(root, "Li 雷")
	for _, d := range []string{".cursor", ".codex", ".claude", "work"} {
		_ = os.MkdirAll(filepath.Join(home, d), 0o755)
	}
	write(t, filepath.Join(home, ".claude.json"), "{}\n")
	p := &person{t: t, home: home}
	if windows {
		for _, kv := range os.Environ() {
			if k, _, _ := strings.Cut(strings.ToUpper(kv), "="); k != "USERPROFILE" && k != "APPDATA" && !strings.HasPrefix(k, "CLAUDE") {
				p.env = append(p.env, kv)
			}
		}
	} else {
		bin := filepath.Join(root, "bin")
		// Real notifications only where nothing else can test them.
		for tool, code := range map[string]string{"notify-send": "0", "osascript": "0", "osacompile": "1"} {
			write(t, filepath.Join(bin, tool), "#!/bin/sh\nexit "+code+"\n")
			_ = os.Chmod(filepath.Join(bin, tool), 0o755)
		}
		path := []string{bin, "/usr/bin", "/bin", "/usr/sbin"}
		if npx, err := exec.LookPath("npx"); err == nil {
			path = append(path, filepath.Dir(npx))
		}
		p.env = []string{"PATH=" + strings.Join(path, ":"), "BATON_PASSWORD_STORE=file"}
	}
	p.env = append(p.env, "HOME="+home, "USERPROFILE="+home, "APPDATA="+filepath.Join(home, "AppData", "Roaming"),
		"npm_config_cache="+filepath.Join(root, "npm"), "npm_config_audit=false", "npm_config_update_notifier=false")
	return p
}

type command struct {
	Command string
	Args    []string
}

func settings[T any](t *testing.T, path ...string) (v T) {
	t.Helper()
	if err := json.Unmarshal([]byte(read(path...)), &v); err != nil {
		t.Fatalf("%v: %v: %s", path, err, read(path...))
	}
	return
}
func (p *person) server(file ...string) command {
	p.t.Helper()
	return settings[struct{ MCPServers map[string]command }](p.t, append([]string{p.home}, file...)...).MCPServers["baton"]
}

// agent starts Baton exactly as an AI tool's settings say to.
func (p *person) agent(c command, name string, extra ...string) func(tool string, args map[string]any) (string, bool) {
	p.t.Helper()
	cmd := exec.Command(c.Command, c.Args...)
	cmd.Dir, cmd.Env = filepath.Join(p.home, "work"), append(p.env[:len(p.env):len(p.env)], extra...)
	s, err := mcp.NewClient(&mcp.Implementation{Name: name, Version: "1"}, nil).Connect(p.t.Context(), &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		p.t.Fatal(err)
	}
	p.t.Cleanup(func() { s.Close() })
	return func(tool string, args map[string]any) (string, bool) {
		p.t.Helper()
		r, err := s.CallTool(p.t.Context(), &mcp.CallToolParams{Name: tool, Arguments: args})
		if err != nil {
			p.t.Fatalf("%s: %v", tool, err)
		}
		var text []string
		for _, c := range r.Content {
			text = append(text, c.(*mcp.TextContent).Text)
		}
		return strings.Join(text, "\n"), !r.IsError
	}
}

type hookSettings struct {
	Hooks map[string][]struct{ Hooks []command }
}

func (p *person) hook(file ...string) command {
	p.t.Helper()
	groups := settings[hookSettings](p.t, append([]string{p.home}, file...)...).Hooks["UserPromptSubmit"]
	if len(groups) != 1 {
		p.t.Fatalf("%d hooks in %v", len(groups), file)
	}
	return groups[0].Hooks[0]
}

func registry() string {
	out, _ := exec.Command("reg", "query", `HKCU\Software\Classes\AppUserModelId\`+client.BundleID).Output()
	return string(out)
}

func TestTheLineFromAnInvite(t *testing.T) {
	p := newPerson(t)
	_, invite := teamServer(t, "")
	unix, win := invite()
	name, args := "/bin/sh", []string{"-c", unix}
	if windows {
		name, args = "powershell.exe", []string{"-NoProfile", "-ExecutionPolicy", "Restricted", "-Command", win}
	}
	out, ok := p.run(nil, name, args...)
	if !ok {
		t.Fatal(out)
	}
	want(t, out, "You're on Team, ", "✓ Claude Code", "✓ Cursor", "✓ Codex", "A test notification should be on your screen now", "Restart ", "Who is on my team?")
	wantNot(t, out, "secret-of-lei", "\x1b[") // colours only where a person looks
	if n, _ := os.ReadDir(filepath.Join(p.home, ".baton", "bin")); len(n) != 1 {
		t.Error("the download was left behind", n)
	}
	if out, ok := p.run(nil, name, args...); ok {
		t.Error("an invite works once", out)
	}
	for _, f := range []string{".cursor/skills", ".agents/skills", ".claude/skills"} {
		want(t, read(p.home, f, "baton", "SKILL.md"), "written-by: baton-team")
	}
	if windows {
		if ok, _ := regexp.MatchString(`DisplayName\s+REG_SZ\s+Baton[\s\S]*IconUri\s+REG_SZ\s+.*\.baton\\baton\.png`, registry()); !ok {
			t.Error(registry())
		}
	}

	t.Run("an AI tool can start Baton and read what is waiting", func(t *testing.T) {
		out, ok := p.agent(p.server(".cursor", "mcp.json"), "cursor")("inbox", nil)
		if !ok {
			t.Error("failed")
		}
		want(t, out, "登录页改版")
	})
	t.Run("hooks mention new mail, once", func(t *testing.T) {
		if c := p.server(".claude.json"); !there(c.Command) {
			t.Error(c)
		}
		os.Remove(filepath.Join(p.home, ".baton", "told.json"))
		h := p.hook(".claude", "settings.json")
		mention := func(extra ...string) string {
			if windows {
				out, _ := p.run(extra, h.Command, h.Args...)
				return out
			}
			out, _ := p.run(extra, "/bin/sh", "-c", h.Command)
			return out
		}
		if (h.Args != nil) != windows {
			t.Error(h)
		}
		if out := mention("CLAUDE_CODE_ENTRYPOINT=sdk-cli"); out != "" {
			t.Error("a scripted run was disturbed:", out)
		}
		want(t, mention(), "New in Baton for the user: 1 handoff from alex.")
		if out := mention(); out != "" {
			t.Error("twice:", out)
		}
		if !windows {
			want(t, p.hook(".codex", "hooks.json").Command, " notice codex")
		}
	})
	t.Run("Claude Code itself can start it", func(t *testing.T) {
		claude := os.Getenv("BATON_TEST_CLAUDE")
		if claude == "" {
			t.Skip("set BATON_TEST_CLAUDE to the path of Claude Code")
		}
		// It starts nothing in a folder the person has not trusted yet, so answer that question for them.
		path, work := filepath.Join(p.home, ".claude.json"), filepath.Join(p.home, "work")
		now := settings[map[string]any](t, path)
		now["projects"] = map[string]any{work: map[string]bool{"hasTrustDialogAccepted": true}, filepath.ToSlash(work): map[string]bool{"hasTrustDialogAccepted": true}}
		data, _ := json.Marshal(now)
		write(t, path, string(data))
		out, _ := p.run(nil, claude, "mcp", "list")
		if ok, _ := regexp.MatchString(`baton:.*Connected`, out); !ok {
			t.Error(out)
		}
	})
	t.Run("joining again replaces the running program", func(t *testing.T) {
		busy := p.agent(p.server(".cursor", "mcp.json"), "cursor")
		unix, win := invite()
		args[len(args)-1] = map[bool]string{true: win, false: unix}[windows]
		if out, ok := p.run(nil, name, args...); !ok {
			t.Error(out)
		}
		if _, ok := busy("inbox", nil); !ok {
			t.Error("the one that was running stopped")
		}
	})
	t.Run("leaving takes everything away again", func(t *testing.T) {
		want(t, p.baton("leave", "--yes"), "Removed from this computer")
		if there(p.home, ".baton") {
			t.Error("the folder is still there")
		}
		for _, f := range []string{".claude/settings.json", ".claude.json", ".cursor/mcp.json", ".codex/config.toml", ".codex/hooks.json"} {
			wantNot(t, read(p.home, f), "baton")
		}
		if windows && registry() != "" {
			t.Error(registry())
		}
	})
}

func TestADamagedDownloadInstallsNothing(t *testing.T) {
	p := newPerson(t)
	_, invite := teamServer(t, "")
	unix, win := invite()
	// The same script, with a list of checksums from elsewhere.
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "SHA256SUMS") {
			fmt.Fprintf(w, "%064d  %s\n", 0, filepath.Base(program))
		} else {
			http.ServeFile(w, r, program)
		}
	}))
	defer bad.Close()
	swap := func(line string) string {
		url := regexp.MustCompile(`http://[^/]+`).FindString(line)
		res, err := http.Get(url + "/install." + map[bool]string{true: "ps1", false: "sh"}[windows])
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b := new(strings.Builder)
		_ = res.Write(b)
		_, script, _ := strings.Cut(b.String(), "\r\n\r\n")
		return strings.ReplaceAll(script, url+"/dl", bad.URL)
	}
	file := filepath.Join(p.home, "work", "install.ps1")
	var out string
	var ok bool
	if windows {
		write(t, file, swap(win))
		out, ok = p.run([]string{"BATON_INVITE=x"}, "powershell.exe", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", file)
	} else {
		write(t, file, swap(unix))
		out, ok = p.run([]string{"BATON_INVITE=x"}, "/bin/sh", file)
	}
	if ok {
		t.Error("it went on")
	}
	want(t, out, "damaged")
	if n, _ := os.ReadDir(filepath.Join(p.home, ".baton", "bin")); len(n) != 0 {
		t.Error("something was left", n)
	}
}

// Someone on the first version, which ran on Node, types `baton update` once.
func TestMovingOverFromTheFirstVersion(t *testing.T) {
	npx, err := exec.LookPath("npx")
	if err != nil {
		t.Skip("needs Node, as that version did")
	}
	p := newPerson(t)
	url, invite := teamServer(t, "")
	unix, _ := invite()
	token := regexp.MustCompile(`BATON_INVITE=(\S+)`).FindStringSubmatch(unix)[1]
	if res, err := http.Post(url+"/api/join", "application/json", strings.NewReader(`{"device":"mac","token":"`+token+`"}`)); err != nil || res.StatusCode != 200 {
		t.Fatal(err, res)
	}
	old := filepath.Join(p.home, ".baton", "app", "dist", "baton.mjs")
	write(t, old, "")
	write(t, filepath.Join(p.home, ".baton", "config.json"), fmt.Sprintf(`{"url":%q,"team":"Team","user":"lei","address":"lei@team.internal","device":"mac","notify":false}`, url))
	write(t, filepath.Join(p.home, ".baton", "password"), "secret-of-lei")
	entry, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"mine": map[string]string{"command": "x"}, "baton": map[string]any{"command": "node", "args": []string{old, "mcp"}}}})
	write(t, filepath.Join(p.home, ".cursor", "mcp.json"), string(entry))
	line, _ := json.Marshal(`"/usr/bin/node" "` + old + `" notice`)
	write(t, filepath.Join(p.home, ".claude", "settings.json"), `{"hooks":{"UserPromptSubmit":[{"hooks":[{"type":"command","command":`+string(line)+`,"timeout":5}]}]}}`)

	// What that version does: ask for the name of the newest package, and run it.
	req, _ := http.NewRequest("GET", url+"/api/team", nil)
	req.SetBasicAuth("lei@team.internal", "secret-of-lei")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var team struct{ Program string }
	_ = json.NewDecoder(res.Body).Decode(&team)
	out, ok := p.run([]string{"BATON_PASSWORD_STORE=file"}, npx, "-y", url+"/"+team.Program, "update")
	if !ok {
		t.Fatal(out)
	}
	want(t, out, "✓ Cursor", "✓ Claude Code", "is ready")
	if there(p.home, ".baton", "app") {
		t.Error("the old program is still there")
	}
	if c := p.server(".cursor", "mcp.json"); !strings.Contains(c.Command, filepath.Join(".baton", "bin")) || len(c.Args) != 1 {
		t.Error(c)
	}
	want(t, read(p.home, ".cursor", "mcp.json"), `"mine"`)
	h := p.hook(".claude", "settings.json")
	wantNot(t, h.Command, "node")
	want(t, p.baton("inbox"), "登录页改版")
}
