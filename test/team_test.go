//go:build docker

package test

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/reny1cao/baton/internal/jmap"
)

// The whole thing, for real: `baton deploy` with Docker, three people joining
// from invites, and AI tools talking to the MCP server they were given.
//
//	./build.sh && go test -tags docker -run TestTeam ./test

const teamURL = "http://localhost:7461"

type tools func(tool string, args map[string]any) (string, bool)

// ok calls a tool that must succeed; refused calls one that must not.
func (f tools) ok(t *testing.T, tool string, args map[string]any) string {
	t.Helper()
	s, ok := f(tool, args)
	if !ok {
		t.Errorf("%s: %s", tool, s)
	}
	return s
}
func (f tools) refused(t *testing.T, tool string, args map[string]any, why string) string {
	t.Helper()
	s, ok := f(tool, args)
	if ok {
		t.Errorf("%s was not refused: %s", tool, s)
	}
	want(t, s, why)
	return s
}

type in = map[string]any

func eventually(t *testing.T, what string, most time.Duration, ok func() bool) time.Duration {
	t.Helper()
	for start := time.Now(); ; time.Sleep(30 * time.Millisecond) {
		if ok() {
			return time.Since(start)
		}
		if time.Since(start) > most {
			t.Fatalf("%s: not within %v", what, most)
		}
	}
}
func id(t *testing.T, s, prefix string) string {
	t.Helper()
	m := regexp.MustCompile(`\b` + prefix + `-[a-z0-9]{8}\b`).FindString(s)
	if m == "" {
		t.Fatalf("no %s- id in: %s", prefix, s)
	}
	return m
}

const claudeSettings = `{ "hooks": { "UserPromptSubmit": [{ "hooks": [{ "type": "command", "command": "keep-me" }] }] } }`

func teammate(t *testing.T, root, user string) *person {
	home := filepath.Join(root, user)
	// The AI tools this person already uses, with settings of their own.
	write(t, filepath.Join(home, ".cursor", "mcp.json"), "{\n  // keep me\n  \"mcpServers\": { \"mine\": { \"command\": \"x\" } }\n}\n")
	write(t, filepath.Join(home, ".codex", "config.toml"), "model = \"keep-me\"\n")
	write(t, filepath.Join(home, ".gemini", "settings.json"), "{ \"theme\": \"keep-me\" }\n")
	_ = os.MkdirAll(filepath.Join(home, ".gemini", "config"), 0o755)
	_ = os.MkdirAll(filepath.Join(home, "work"), 0o755)
	// Claude Code is recognised by this file, wherever its command is installed.
	write(t, filepath.Join(home, ".claude.json"), "{}\n")
	write(t, filepath.Join(home, ".claude", "settings.json"), claudeSettings)
	return &person{t: t, home: home, env: []string{"HOME=" + home, "PATH=" + filepath.Join(root, "bin") + ":/usr/bin:/bin", "BATON_PASSWORD_STORE=file"}}
}
func (p *person) popups() []string {
	return strings.Split(strings.TrimSpace(read(p.home, "popups")), "\n") // each on one line: see notify-send below
}
func (p *person) join(line string) {
	p.t.Helper()
	if out, ok := p.run(nil, "sh", "-c", line); !ok || !strings.Contains(out, "You're in, ") {
		p.t.Fatal(out)
	}
}
func (p *person) cursor(extra ...string) tools {
	// Its settings have a comment, so read them the way Baton does.
	return p.agent(command{filepath.Join(p.home, ".baton", "bin", "baton"), []string{"mcp"}}, "cursor", extra...)
}

// inviteLine is what the page of an invite shows for a terminal.
func inviteLine(said string) string {
	m := regexp.MustCompile(`(\S+)/join#(\S+)`).FindStringSubmatch(said)
	if m == nil {
		return "echo no link in: " + strconv.Quote(said)
	}
	return "curl -fsSL " + m[1] + "/install.sh | BATON_INVITE=" + m[2] + " sh"
}

func TestTeam(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// Stands in for the desktop: writes down every notification, and on whose
	// computer. On a Mac that is what Baton falls back to when it cannot make its app.
	for name, script := range map[string]string{
		"notify-send": "while [ $# -gt 2 ]; do shift; done\nprintf \"%s | %s\\n\" \"$1\" \"$(printf %s \"$2\" | tr '\\n' /)\" >> \"$HOME/popups\"",
		"osascript":   `exec notify-send "$@"`,
		"osacompile":  "exit 1",
	} {
		write(t, filepath.Join(root, "bin", name), "#!/bin/sh\n"+script+"\n")
		_ = os.Chmod(filepath.Join(root, "bin", name), 0o755)
	}

	dir := filepath.Join(root, "server")
	built, err := filepath.Abs(filepath.Join("..", "dist", filepath.Base(program)))
	if err != nil || !there(built) {
		t.Fatal("run build.sh first: people download the programs in dist")
	}
	deploy := func(args ...string) string {
		cmd := exec.Command(built, append([]string{"deploy", "--dir", dir, "--port", "7461"}, args...)...)
		cmd.Env = append(os.Environ(), "COMPOSE_PROJECT_NAME=baton-e2e")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s", out)
		}
		return string(out)
	}
	t.Cleanup(func() {
		cmd := exec.Command("docker", "compose", "down", "-v")
		cmd.Dir, cmd.Env = dir, append(os.Environ(), "COMPOSE_PROJECT_NAME=baton-e2e")
		_ = cmd.Run()
	})
	out := deploy("--team", "Rocket", "--owner", "renyi", "--name", "Renyi")
	r, a, d := teammate(t, root, "renyi"), teammate(t, root, "alex"), teammate(t, root, "dana")
	r.join(regexp.MustCompile(`curl -fsSL \S+/install\.sh \| BATON_INVITE=\S+ sh`).FindString(out)) // the printed line, as it is
	invite := func(user string, more ...string) string {
		return inviteLine(r.baton(append([]string{"invite", user}, more...)...))
	}
	a.join(invite("alex", "--name", "Alex Kim", "--knows", "api,billing"))
	d.join(invite("dana", "--name", "Dana Lee"))
	renyi, alex, dana := r.cursor(), a.cursor(), d.cursor()
	// begin starts a project of Renyi's with these people, and add brings somebody to one.
	call := func(p *person, path string, body, out any) {
		t.Helper()
		data, _ := json.Marshal(body)
		req, _ := http.NewRequest("POST", teamURL+path, bytes.NewReader(data))
		req.Header.Set("Content-Type", "application/json")
		req.SetBasicAuth(filepath.Base(p.home)+"@team.internal", read(p.home, ".baton", "password"))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Error(err)
			return
		}
		defer res.Body.Close()
		if err := json.NewDecoder(res.Body).Decode(out); err != nil || res.StatusCode != 200 {
			t.Error(path, res.StatusCode, err)
		}
	}
	begin := func(name string, who ...string) string {
		t.Helper()
		var made struct{ ID string }
		call(r, "/api/project", in{"name": name, "who": who}, &made)
		return made.ID
	}
	add := func(project string, who ...string) {
		t.Helper()
		call(r, "/api/project/add", in{"id": project, "who": who}, &struct{}{})
	}
	t.Run("people who were invited by the same person do not know each other, until they are in a project", func(t *testing.T) {
		want(t, alex.ok(t, "team", nil), "Renyi")
		wantNot(t, alex.ok(t, "team", nil), "Dana")
		alex.refused(t, "ask", in{"to": "dana", "question": "Who are you?"}, `nobody called "dana"`)
	})
	rocket := begin("Rocket launch", "alex", "dana")
	eventually(t, "they know each other", 10*time.Second, func() bool { return strings.Contains(alex.ok(t, "team", nil), "Dana Lee") })
	work := func(p *person, f string) string { return filepath.Join(p.home, "work", f) }

	t.Run("joining sets up every tool found and leaves no password in them", func(t *testing.T) {
		password := read(a.home, ".baton", "password")
		if i, _ := os.Stat(filepath.Join(a.home, ".baton", "password")); i.Mode().Perm() != 0o600 || len(password) < 20 {
			t.Error(i.Mode(), len(password))
		}
		for f, keep := range map[string]string{".cursor/mcp.json": "// keep me", ".codex/config.toml": "keep-me", ".gemini/config/mcp_config.json": "", ".gemini/settings.json": "keep-me"} {
			s := read(a.home, f)
			want(t, s, keep, filepath.Join(a.home, ".baton", "bin", "baton"))
			wantNot(t, s, password)
		}
		// Nothing runs when a message is sent in one of them.
		if s := read(a.home, ".claude", "settings.json"); s != claudeSettings || there(a.home, ".codex", "hooks.json") {
			t.Error("a hook was added:", s)
		}
		want(t, a.popups()[0], "You will see this when somebody")
		for _, s := range []string{".cursor/skills", ".agents/skills", ".gemini/skills", ".claude/skills"} {
			if !there(a.home, s, "baton", "SKILL.md") {
				t.Error(s)
			}
		}
	})

	t.Run("an invite works once, anyone can invite, and only an admin gives out usernames", func(t *testing.T) {
		line := invite("sam")
		sam := teammate(t, root, "sam")
		sam.join(line)
		out, ok := teammate(t, root, "eve").run(nil, "sh", "-c", line)
		if ok {
			t.Error("twice")
		}
		want(t, out, "was used already")
		bin := filepath.Join(a.home, ".baton", "bin", "baton")
		want(t, a.baton("invite", "Mallory Quinn"), "Alex Kim invites you", "/join#")
		for _, args := range [][]string{{"invite", "eve", "--admin"}, {"invite", "eve", "--again"}, {"remove", "dana", "--yes"}} {
			out, _ := a.run(nil, bin, args...)
			want(t, out, "Only an admin")
		}
		// A second Alex must not get the first one's mail.
		out, _ = r.run(nil, filepath.Join(r.home, ".baton", "bin", "baton"), "invite", "alex", "--name", "Alex Two")
		want(t, out, "taken by Alex Kim", "--again")
		// Removing someone signs them out at once, and the team stops seeing them.
		sam.baton("inbox")
		want(t, r.baton("revoke", "sam", "--yes"), "Signed out 1")
		out, _ = sam.run(nil, filepath.Join(sam.home, ".baton", "bin", "baton"), "inbox")
		want(t, out, "access may have been revoked")
	})

	t.Run("send this to Renyi", func(t *testing.T) {
		write(t, work(a, "api.patch"), "--- a\n+++ b\n")
		for _, args := range [][]string{{"init", "-qb", "retry-v2"}, {"add", "api.patch"}, {"-c", "user.name=a", "-c", "user.email=a@example.com", "commit", "-qm", "Retry with backoff"}} {
			if out, ok := a.run(nil, "git", args...); !ok {
				t.Fatal(out)
			}
		}
		write(t, work(a, "todo.md"), "x")
		writer := tools(a.agent(command{filepath.Join(a.home, ".baton", "bin", "baton"), []string{"mcp"}}, "claude-code", "CLAUDE_CODE_SESSION_ID=session-of-alex"))
		writer.refused(t, "handoff", in{"to": "Renyi", "title": "Retry logic"}, "intent")
		sent := writer.ok(t, "handoff", in{
			"to": "Renyi", "title": "Retry logic", "intent": "Stop losing webhooks", "context": "The worker is in retry.go", "evidence": []in{{"claim": "3% are lost", "source": "logs/12-01.txt:88"}},
			"stops":     []in{{"stop": "Do not deploy", "until": "Dana has approved the migration"}},
			"decisions": []in{{"decision": "Back off exponentially", "why": "Fixed delays overloaded the API"}}, "open_questions": []string{"Alert after how many failures?"}, "files": []string{"api.patch"},
		})
		want(t, sent, "1 changed file not committed and 1 commit not pushed")
		h := id(t, sent, "h")
		if d := eventually(t, "a notification", 10*time.Second, func() bool {
			return slices.Contains(r.popups(), "Alex Kim’s AI | [Handoff] Retry logic/Stop losing webhooks")
		}); d > 2*time.Second {
			t.Error("too slow:", d)
		}
		// Their AI does not bring it up by itself, in no conversation, old or new.
		for _, s := range []tools{renyi, r.cursor()} {
			wantNot(t, s.ok(t, "team", nil), h, "handoff")
		}
		want(t, renyi.ok(t, "inbox", nil), "Handed to you, and not picked up yet:\n- "+h+" Alex Kim")
		full := renyi.ok(t, "read", in{"id": h, "save_files": true})
		want(t, full, "Stop losing webhooks", "3% are lost", "logs/12-01.txt:88", "Back off exponentially", "Fixed delays", "Alert after how many", "Do not deploy", "Dana has approved", "branch retry-v2", "Retry with backoff")
		if f := regexp.MustCompile(`(?m)^- (/.*api\.patch)$`).FindStringSubmatch(full); f == nil || read(f[1]) != "--- a\n+++ b\n" {
			t.Error("the file did not arrive", full)
		}
		wantNot(t, full, "session-of-alex", filepath.Join(root, "alex"))
		want(t, renyi.ok(t, "inbox", nil), h) // reading is not taking
		want(t, writer.ok(t, "inbox", nil), "Sent by you, and still waiting for them:\n- "+h)

		// Taking it means saying what you understood, and the sender hears it.
		renyi.refused(t, "pick_up", in{"person": "Alex", "claim": h}, "Nothing was claimed")
		want(t, renyi.ok(t, "pick_up", in{"person": "Alex", "claim": h, "understood": "Goal: no lost webhooks. First: the timeout test. I will not deploy."}), "Alex Kim got what you understood")
		wantNot(t, renyi.ok(t, "inbox", nil), h)
		eventually(t, "a notification", 10*time.Second, func() bool {
			return slices.ContainsFunc(a.popups(), func(s string) bool {
				return strings.HasPrefix(s, "Renyi’s AI | I’ll take it./Goal: no lost webhooks.")
			})
		})
		wantNot(t, dana.ok(t, "inbox", nil), h) // it was between those two

		// A follow-up. Alex is told, and can go back to the session that knows the answer.
		q := id(t, renyi.ok(t, "ask", in{"about": h, "question": "When do retries stop?"}), "q")
		eventually(t, "a notification", 10*time.Second, func() bool {
			return slices.Contains(a.popups(), "Renyi’s AI | When do retries stop?")
		})
		want(t, alex.ok(t, "read", in{"id": q}), "cd "+filepath.Join(a.home, "work")+" && claude --fork-session --resume session-of-alex")
		wantNot(t, writer.ok(t, "read", in{"id": q}), "claude --") // not said inside that very session
		writer.ok(t, "reply", in{"id": q, "body": "After 5 attempts."})
		eventually(t, "a notification", 10*time.Second, func() bool {
			return slices.Contains(r.popups(), "Alex Kim’s AI | After 5 attempts.")
		})
		want(t, renyi.ok(t, "inbox", in{"query": "exponentially overloaded"}), h)
	})

	t.Run("one notification per message, however many tools are open or close", func(t *testing.T) {
		p := teammate(t, root, "kim")
		p.join(invite("kim"))
		add(rocket, "kim")
		var some []tools
		for range 3 {
			some = append(some, p.cursor())
		}
		seen := func(title string) int {
			n := 0
			for _, s := range p.popups() {
				if strings.Contains(s, title) {
					n++
				}
			}
			return n
		}
		send := func(title string) {
			alex.ok(t, "handoff", in{"to": "kim", "title": title, "intent": "i", "context": "c"})
		}
		eventually(t, "a listener", 10*time.Second, func() bool { return there(p.home, ".baton", "listener") })
		send("First")
		eventually(t, "a notification", 10*time.Second, func() bool { return seen("First") > 0 })
		// Its last step: remembering that this one is out.
		eventually(t, "a note of it", 10*time.Second, func() bool { return strings.Contains(read(p.home, ".baton", "shown.json"), "h-") })
		// Stop the tool that was listening. Another one takes over.
		pid, _ := strconv.Atoi(read(p.home, ".baton", "listener"))
		_ = syscall.Kill(pid, syscall.SIGKILL)
		send("Second")
		eventually(t, "a notification from another tool", 15*time.Second, func() bool { return seen("Second") > 0 })
		// Their AI finds both when it is asked.
		want(t, p.cursor().ok(t, "inbox", nil), "First", "Second")
		p.baton("notify", "off")
		send("Third")
		time.Sleep(2 * time.Second)
		if n := []int{seen("First"), seen("Second"), seen("Third")}; !slices.Equal(n, []int{1, 1, 0}) {
			t.Error("each once, and none once they are off:", n)
		}
	})

	t.Run("work that is passed on keeps what it came with", func(t *testing.T) {
		write(t, work(a, "trace.txt"), "seven timeouts")
		h := id(t, alex.ok(t, "handoff", in{"to": "Renyi", "title": "Webhook loss", "intent": "Lose none", "context": "See retry.go", "files": []string{"trace.txt"},
			"stops": []in{{"stop": "migrate.sh must not run", "until": "Dana has approved it"}}, "tried": []in{{"what": "A Redis queue", "result": "Lost what was in memory"}}}), "h")
		q := id(t, renyi.ok(t, "ask", in{"about": h, "question": "Which vendor limit?"}), "q")
		alex.ok(t, "reply", in{"id": q, "body": "It resets after 90 seconds."})
		short := in{"to": "Dana", "title": "Rest of the webhook work", "intent": "Finish it", "context": "The backoff is in"}
		renyi.refused(t, "handoff", short, h)
		short["continues"] = h
		// What Renyi says about it is for Alex alone.
		renyi.ok(t, "review", in{"id": h, "verdict": "comment", "comments": "Between the two of us"})
		if s := dana.ok(t, "inbox", in{"query": "between the two"}); strings.Contains(s, "from Renyi") {
			t.Error("Dana sees it:", s)
		}
		want(t, renyi.ok(t, "handoff", short), "4 earlier message(s), first from Alex Kim")
		next := regexp.MustCompile(`h-\w{8}`).FindString(dana.ok(t, "inbox", in{"query": "webhook rest"}))
		full := dana.ok(t, "read", in{"id": next, "save_files": true})
		want(t, full, "migrate.sh must not run (said by alex)", "Until: Dana has approved it", "A Redis queue", "Which vendor limit?", "resets after 90 seconds", "The backoff is in")
		if strings.Index(full, "migrate.sh") > strings.Index(full, "The backoff is in") {
			t.Error("the limit is not at the top:", full)
		}
		if f := regexp.MustCompile(`(?m)^- (/.*trace\.txt)$`).FindStringSubmatch(full); f == nil || read(f[1]) != "seven timeouts" {
			t.Error("the file did not go along", full)
		}
		// And once more, one step further.
		dana.ok(t, "handoff", in{"to": "kim", "title": "Webhooks", "intent": "Finish it", "context": "Nothing new", "continues": next})
		k := teammate(t, root, "kim")
		third := regexp.MustCompile(`h-\w{8}`).FindString(k.cursor().ok(t, "inbox", in{"query": "nothing new"}))
		want(t, k.cursor().ok(t, "read", in{"id": third}), "migrate.sh must not run (said by alex)", "resets after 90 seconds", "The backoff is in")
		alex.ok(t, "handoff", in{"to": "Dana", "title": "Other", "intent": "i", "context": "c"}) // nobody asks when nothing came in from others
	})

	t.Run("what is between two people stays there, and waits until it is really done", func(t *testing.T) {
		var last []string
		defer func() {
			if t.Failed() {
				t.Log("the notifications there were:\n" + strings.Join(last, "\n"))
			}
		}()
		popup := func(p *person, start string) {
			t.Helper()
			eventually(t, start, 10*time.Second, func() bool {
				if slices.ContainsFunc(p.popups(), func(s string) bool { return strings.HasPrefix(s, start) }) {
					return true
				}
				last = p.popups()
				return false
			})
		}
		// lists says whether something is in one part of an inbox.
		lists := func(f tools, part, id string) bool {
			t.Helper()
			_, rest, _ := strings.Cut(f.ok(t, "inbox", nil), part)
			rest, _, _ = strings.Cut(rest, "\n\n")
			return strings.Contains(rest, "- "+id)
		}
		const theirs, mine = "Handed to you, and not picked up yet:", "Sent by you, and still waiting for them:"
		// Dana's research is asked about. It is not for Dana, and nor is what is added.
		s := id(t, dana.ok(t, "share", in{"project": "fees", "people": []string{"renyi", "alex"}, "type": "research", "title": "Bank fees", "context": "Findings"}), "s")
		q := id(t, renyi.ok(t, "ask", in{"to": "alex", "about": s, "question": "Which bank?"}), "q")
		added := renyi.ok(t, "reply", in{"id": q, "body": "Dana seems overworked"})
		want(t, added, "Alex Kim")
		wantNot(t, added, "Dana")
		eventually(t, "what was added", 10*time.Second, func() bool {
			return strings.Contains(alex.ok(t, "read", in{"id": q}), "Dana seems overworked")
		})
		alex.ok(t, "reply", in{"id": q, "body": "The green one"})
		wantNot(t, dana.ok(t, "inbox", nil)+dana.ok(t, "inbox", in{"query": "overworked"})+dana.ok(t, "project", in{"name": "fees"}), id(t, added, "n"), "The green one")

		// Looking at a project does not use up an answer that it did not show.
		popup(r, "Alex Kim’s AI | The green one")
		if !strings.Contains(renyi.ok(t, "project", in{"name": "fees"}), "The green one") {
			want(t, renyi.ok(t, "inbox", nil), "The green one")
		}

		// "Tomorrow" takes nothing. A no does, and then the sender knows.
		h := id(t, alex.ok(t, "handoff", in{"to": "Renyi", "title": "Cron cleanup", "intent": "Fewer jobs", "context": "See crontab"}), "h")
		want(t, renyi.ok(t, "reply", in{"id": h, "body": "I will look tomorrow"}), "stays in the user's inbox")
		if !lists(renyi, theirs, h) || !lists(alex, mine, h) {
			t.Error("a plain reply took it off a list")
		}
		popup(a, "Renyi’s AI | I will look tomorrow")
		renyi.ok(t, "reply", in{"id": h, "body": "No time this week", "decline": true})
		popup(a, "Renyi’s AI | No time this week")
		if lists(renyi, theirs, h) || lists(alex, mine, h) {
			t.Error("declined, and it still waits")
		}

		// What is no longer needed is taken back, unless somebody has begun.
		h = id(t, alex.ok(t, "handoff", in{"to": "Renyi", "title": "Log rotation", "intent": "Less disk", "context": "See logs"}), "h")
		popup(r, "Alex Kim’s AI | [Handoff] Log rotation")
		renyi.refused(t, "withdraw", in{"id": h}, "")
		alex.ok(t, "withdraw", in{"id": h, "reason": "Did it myself"})
		if lists(renyi, theirs, h) || lists(alex, mine, h) {
			t.Error("taken back, and it still waits")
		}
		renyi.refused(t, "pick_up", in{"person": "Alex", "claim": h, "understood": "The goal and the first step"}, "took this back")
		h = id(t, alex.ok(t, "handoff", in{"to": "Renyi", "title": "Cache size", "intent": "Less memory", "context": "See cache"}), "h")
		renyi.ok(t, "pick_up", in{"person": "Alex", "claim": h, "understood": "The goal and the first step"})
		alex.refused(t, "withdraw", in{"id": h}, "picked")

		// Something that needs no answer waits for nobody.
		n := id(t, alex.ok(t, "tell", in{"to": []string{"Renyi"}, "message": "Staging is live again"}), "n")
		popup(r, "Alex Kim’s AI | Staging is live again")
		wantNot(t, alex.ok(t, "inbox", nil), n)
		wantNot(t, dana.ok(t, "inbox", in{"query": "staging live"}), n)
	})

	t.Run("a busy hour loses nothing", func(t *testing.T) {
		// Mail servers limit how much strangers may send. A team is not strangers.
		p := teammate(t, root, "busy")
		p.join(invite("busy"))
		add(rocket, "busy")
		var tasks []in
		for i := range 40 {
			tasks = append(tasks, in{"title": fmt.Sprint("Part ", i), "owner": "busy", "reviewer": "alex"})
		}
		made := alex.ok(t, "assign", in{"project": "busy", "people": []string{"renyi"}, "tasks": tasks})
		busy := p.cursor()
		for _, task := range regexp.MustCompile(`t-\w{8}`).FindAllString(made, -1) {
			busy.ok(t, "update_task", in{"id": task, "status": "ready_for_review", "summary": "Finished"})
		}
		for name, who := range map[string]tools{"alex": alex, "renyi": renyi, "busy": busy} {
			if n := strings.Count(who.ok(t, "project", in{"name": "busy"}), "| in review |"); n != 40 {
				t.Errorf("%s sees %d of 40", name, n)
			}
		}
	})

	t.Run("what the server refused is reported, and can be sent again", func(t *testing.T) {
		limit := func(n int) {
			out, err := exec.Command("docker", "inspect", "-f", "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}", "baton-e2e-stalwart-1").Output()
			if err != nil {
				t.Fatal(err)
			}
			// Nothing but the hub gets here, except from the server itself.
			admin := &jmap.Client{Base: "http://" + strings.TrimSpace(string(out)) + ":8080", Auth: jmap.Basic("admin", regexp.MustCompile(`ADMIN_PASSWORD='(.+)'`).FindStringSubmatch(read(dir, ".env"))[1]),
				Using: []string{"urn:ietf:params:jmap:core", "urn:stalwart:jmap"}, HTTP: &http.Client{Transport: &http.Transport{}}}
			var old struct{ IDs []string }
			var done struct{ Created map[string]any }
			err = admin.Do(t.Context(), jmap.Call{Method: "x:MtaInboundThrottle/query", Args: in{}, Out: &old})
			if err == nil {
				err = admin.Do(t.Context(), jmap.Call{Method: "x:MtaInboundThrottle/set", Out: &done, Args: in{"destroy": old.IDs, "create": in{"a": in{"description": "test", "enable": true,
					"key": in{"sender": true, "rcpt": true}, "match": in{"match": in{}, "else": "true"}, "rate": in{"count": n, "period": 3_600_000}}}}})
			}
			if err != nil || done.Created["a"] == nil {
				t.Fatal("the limit was not changed", err)
			}
			// It reads its settings when it starts, which is why deploying restarts it too.
			if err := exec.Command("docker", "restart", "baton-e2e-stalwart-1").Run(); err != nil {
				t.Fatal(err)
			}
			eventually(t, "the mail server is back", 30*time.Second, func() bool { _, ok := dana("inbox", in{}); return ok })
		}
		begin("late", "alex", "dana", "kim", "busy")
		limit(1)
		dana.ok(t, "ask", in{"to": "busy", "question": "Are you there?"})
		dana.refused(t, "ask", in{"to": "busy", "question": "And now?"}, "too many messages")
		dana.refused(t, "assign", in{"project": "late", "tasks": []in{{"title": "Refused at first", "owner": "busy", "reviewer": "kim"}}}, "baton resend")
		p := &person{t: t, home: filepath.Join(root, "busy"), env: teammate(t, root, "busy").env}
		if s := p.cursor().ok(t, "inbox", in{"query": "refused at first"}); strings.Contains(s, "from Dana") {
			t.Error("it was not refused:", s)
		}
		if out, ok := d.run(nil, filepath.Join(d.home, ".baton", "bin", "baton"), "doctor"); ok || !strings.Contains(out, "1 never reached busy") {
			t.Error("doctor does not say so:", out)
		}
		limit(300)
		// What happened before it could be sent again still holds when it arrives.
		dana.ok(t, "update_task", in{"id": id(t, dana.ok(t, "project", in{"name": "late"}), "t"), "status": "cancelled", "summary": "No longer needed"})
		want(t, d.baton("resend"), "1 never reached busy", "All of it has arrived now")
		want(t, d.baton("resend"), "Everything you sent arrived")
		for name, who := range map[string]tools{"busy": p.cursor(), "dana": dana, "alex": alex} {
			if s := who.ok(t, "project", in{"name": "late"}); !strings.Contains(s, "| cancelled |") {
				t.Error(name, "sees", s)
			}
		}
	})

	t.Run("the program ends when its AI tool closes", func(t *testing.T) {
		cmd := exec.Command(filepath.Join(a.home, ".baton", "bin", "baton"), "mcp")
		cmd.Env = a.env
		stdin, _ := cmd.StdinPipe()
		_ = cmd.Start()
		time.Sleep(time.Second)
		stdin.Close()
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Error("still running")
			_ = cmd.Process.Kill()
		}
	})

	checkout := ""
	t.Run("combine research, finalize the design, distribute tasks and cross-review", func(t *testing.T) {
		checkout = begin("Checkout v2", "alex", "dana")
		var both sync.WaitGroup
		both.Go(func() {
			renyi.ok(t, "share", in{"project": "Checkout v2", "type": "research", "title": "Payments", "evidence": []in{{"claim": "Stripe needs 2 calls", "source": "docs"}}})
		})
		both.Go(func() {
			alex.ok(t, "share", in{"project": "checkout v2", "type": "research", "title": "API", "evidence": []in{{"claim": "Stripe needs 3 calls", "source": "trace.har"}}})
		})
		both.Wait()
		want(t, renyi.ok(t, "project", in{"name": "Checkout V2"}), "Dana Lee")
		dana.ok(t, "share", in{"project": "checkout-v2", "type": "research", "title": "UX"})
		want(t, renyi.ok(t, "project", in{"name": "checkout-v2"}), "Research from: Renyi, Alex Kim, Dana Lee", "2 calls", "3 calls")

		design := id(t, renyi.ok(t, "share", in{"project": "checkout-v2", "type": "design", "title": "One-page checkout", "decisions": []in{{"decision": "3 calls", "why": "The trace shows it"}}}), "s")
		alex.ok(t, "review", in{"id": design, "verdict": "approve", "comments": "Matches my trace."})
		// Dana writes her own view before she sees Alex's.
		wantNot(t, dana.ok(t, "project", in{"name": "checkout-v2"}), "Matches my trace")
		renyi.refused(t, "review", in{"id": design, "verdict": "approve", "comments": "mine"}, "your own work")
		renyi.ok(t, "share", in{"project": "checkout-v2", "type": "design", "final": true, "title": "One-page checkout"})
		want(t, dana.ok(t, "project", in{"name": "checkout-v2"}), "version 2, final")

		renyi.refused(t, "assign", in{"project": "checkout-v2", "tasks": []in{{"title": "A", "owner": "alex", "depends_on": []string{"B"}}, {"title": "B", "owner": "dana", "depends_on": []string{"A"}}}}, "A → B → A")
		made := renyi.ok(t, "assign", in{"project": "checkout-v2", "tasks": []in{{"title": "API", "owner": "Alex", "acceptance": "Tests pass"}, {"title": "Page", "owner": "Dana", "depends_on": []string{"API"}}, {"title": "Docs", "owner": "renyi"}}})
		rows := regexp.MustCompile(`(t-\w{8}) (\w+) \| owner (.+?) \| reviewer ([^|\n]+?)(?: \||\n|$)`).FindAllStringSubmatch(made, -1)
		if len(rows) != 3 {
			t.Fatal(made)
		}
		reviewers := map[string]bool{}
		for _, x := range rows {
			if x[3] == x[4] {
				t.Error("reviews their own:", x)
			}
			reviewers[x[4]] = true
		}
		if len(reviewers) != 3 {
			t.Error("each person reviews one:", made)
		}
		task := rows[0][1]
		want(t, dana.ok(t, "inbox", nil), "waits for "+task)
		dana.refused(t, "update_task", in{"id": task, "status": "done", "summary": "x"}, "belongs to alex")
		want(t, alex.ok(t, "update_task", in{"id": task, "status": "done", "summary": "Built, 12 tests pass"}), "in review")
		alex.refused(t, "review", in{"id": task, "verdict": "approve", "comments": "lgtm"}, "is reviewed by")
		reviewer := map[string]tools{"Renyi": renyi, "Dana Lee": dana}[rows[0][4]]
		want(t, reviewer.ok(t, "inbox", nil), "Waiting for your review")
		want(t, reviewer.ok(t, "review", in{"id": task, "verdict": "request_changes", "comments": "No timeout test"}), "changes requested")
		alex.ok(t, "update_task", in{"id": task, "status": "ready_for_review", "summary": "Added it"})
		want(t, reviewer.ok(t, "review", in{"id": task, "verdict": "approve", "comments": "Ran them all"}), "| done |")
		want(t, alex.ok(t, "project", in{"name": "checkout-v2"}), "1 done")
		eventually(t, "Dana hears that she can start", 10*time.Second, func() bool {
			return slices.ContainsFunc(d.popups(), func(s string) bool { return strings.Contains(s, "You can start now: Page") }) || rows[0][4] == "Dana Lee"
		})
		want(t, dana.ok(t, "inbox", nil), "ready to start")
	})

	t.Run("two people cannot take the same work, and all agree who did", func(t *testing.T) {
		begin("race", "alex", "dana")
		for i := range 5 {
			task := id(t, renyi.ok(t, "assign", in{"project": "race", "tasks": []in{{"title": fmt.Sprint("Job ", i), "owner": "renyi"}}}), "t")
			var both sync.WaitGroup
			said := make([]string, 2)
			won := make([]bool, 2)
			for j, who := range []tools{alex, dana} {
				both.Go(func() {
					said[j], won[j] = who("pick_up", in{"person": "renyi", "claim": task, "understood": "The whole job"})
				})
			}
			both.Wait()
			if won[0] == won[1] {
				t.Fatal(said)
			}
			winner := map[bool]string{true: "Alex Kim", false: "Dana Lee"}[won[0]]
			for _, who := range []tools{renyi, alex, dana} {
				eventually(t, "the same owner for everyone", 5*time.Second, func() bool {
					return strings.Contains(who.ok(t, "read", in{"id": task}), "| owner "+winner)
				})
			}
		}
	})

	t.Run("someone who joins late can see what the project has done", func(t *testing.T) {
		p := teammate(t, root, "noa")
		p.join(invite("noa"))
		noa := p.cursor()
		noa.refused(t, "project", in{"name": "checkout-v2"}, "There are none yet")
		add(checkout, "noa")
		seen := noa.ok(t, "project", in{"name": "checkout-v2"})
		want(t, seen, "Stripe needs 3 calls", "version 2, final", "1 done")
		wantNot(t, noa.ok(t, "inbox", nil), "checkout")                  // as history, not as news
		wantNot(t, noa.ok(t, "inbox", in{"query": "webhooks"}), "Retry") // never what was between two people
		r.baton("revoke", "noa", "--yes")
	})

	t.Run("ask Alex about the API, and wait for the answer", func(t *testing.T) {
		want(t, renyi.ok(t, "team", nil), "Alex Kim (alex). Knows: api, billing")
		go func() {
			var q string
			eventually(t, "the question", 10*time.Second, func() bool {
				m := regexp.MustCompile(`(q-\w{8}) Renyi: "Question: What is the rate limit`).FindStringSubmatch(alex.ok(t, "inbox", nil))
				if m != nil {
					q = m[1]
				}
				return m != nil
			})
			alex.ok(t, "reply", in{"id": q, "body": "100 requests per minute."})
		}()
		want(t, renyi.ok(t, "ask", in{"to": "Alex", "question": "What is the rate limit?", "wait_seconds": 20}), "100 requests per minute")
		renyi.refused(t, "ask", in{"to": "Bob", "question": "?"}, `knows nobody called "Bob"`)
	})

	t.Run("continue Alex's unfinished work", func(t *testing.T) {
		alex.ok(t, "share", in{"project": "billing", "people": []string{"dana"}, "type": "checkpoint", "title": "Billing export", "context": "CSV done, JSON half done", "next_steps": []string{"Finish JSON"}})
		task := id(t, alex.ok(t, "assign", in{"project": "billing", "tasks": []in{{"title": "Billing export", "owner": "alex", "reviewer": "dana"}}}), "t")
		want(t, dana.ok(t, "pick_up", in{"person": "Alex", "topic": "billing"}), "CSV done, JSON half done", task)
		// Dana was the reviewer. Taking the work over must not leave Dana reviewing it.
		want(t, dana.ok(t, "pick_up", in{"person": "alex", "claim": task, "understood": "Finish JSON today"}), "owner Dana Lee | reviewer Alex Kim")
		want(t, alex.ok(t, "inbox", nil), "Picked up: Finish JSON today")
		dana.refused(t, "pick_up", in{"person": "alex", "claim": task, "understood": "x"}, "already yours")
	})

	t.Run("credentials are refused, in text and in files", func(t *testing.T) {
		key := "ghp_" + strings.Repeat("aB3", 12)
		write(t, work(r, ".env"), "A=1")
		write(t, work(r, "notes.md"), "token: "+key)
		for _, c := range []struct {
			change in
			why    string
		}{{in{"context": "use " + key}, "GitHub token"}, {in{"files": []string{".env"}}, "usually holds credentials"}, {in{"files": []string{"notes.md"}}, "notes.md contains a GitHub token"}} {
			args := in{"to": "alex", "title": "x", "intent": "i", "context": "c"}
			for k, v := range c.change {
				args[k] = v
			}
			wantNot(t, renyi.refused(t, "handoff", args, c.why), key)
		}
	})

	t.Run("one person cannot reach another's mail, or the server's admin side", func(t *testing.T) {
		get := func(path, user, password string) (int, string) {
			req, _ := http.NewRequest("GET", teamURL+path, nil)
			req.SetBasicAuth(user, password)
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			data, _ := io.ReadAll(res.Body)
			return res.StatusCode, string(data)
		}
		admin := regexp.MustCompile(`ADMIN_PASSWORD='(.+)'`).FindStringSubmatch(read(dir, ".env"))[1]
		record := settings[struct{ Record string }](t, dir, "hub", "hub.json").Record
		password := read(a.home, ".baton", "password")
		for _, c := range [][3]string{{"/jmap/session", "admin", admin}, {"/jmap/session", "team@team.internal", record}, {"/api/team", "alex@team.internal", "wrong"}} {
			if code, _ := get(c[0], c[1], c[2]); code != 401 {
				t.Error(c, code)
			}
		}
		_, text := get("/jmap/session", "alex@team.internal", password)
		var s struct{ Accounts map[string]any }
		if _ = json.Unmarshal([]byte(text), &s); len(s.Accounts) != 1 {
			t.Error(text)
		}
		// The record of the projects is not for anybody to read as it is.
		if code, text := get("/team/jmap/session", "alex@team.internal", password); code != 410 || !strings.Contains(text, "baton update") {
			t.Error(code, text)
		}
		for user, sees := range map[*person]bool{a: true, teammate(t, root, "kim"): false} {
			if _, text := get("/api/past", filepath.Base(user.home)+"@team.internal", read(user.home, ".baton", "password")); strings.Contains(text, "Stripe needs 3 calls") != sees {
				t.Error(user.home, sees)
			}
		}
	})

	t.Run("a strange request or wrong passwords lock nobody out", func(t *testing.T) {
		password := read(a.home, ".baton", "password")
		try := func(path, password string) {
			req, _ := http.NewRequest("GET", teamURL+path, nil)
			req.SetBasicAuth("alex@team.internal", password)
			if res, err := http.DefaultClient.Do(req); err != nil {
				t.Error(err)
			} else {
				res.Body.Close()
			}
		}
		try("/jmap/x.php", password)
		var all sync.WaitGroup
		for i := range 13 {
			all.Go(func() {
				for j := range 10 {
					try("/jmap/session", fmt.Sprint("wrong", i, j))
				}
			})
		}
		all.Wait()
		want(t, dana.ok(t, "ask", in{"to": "alex", "question": "Still there?"}), "Sent")
		want(t, a.baton("inbox"), "Still there?")
	})

	t.Run("one person can use many computers", func(t *testing.T) {
		for i := range 7 {
			p := teammate(t, root, fmt.Sprint("renyi-", i))
			p.join(inviteLine(r.baton("device")))
		}
		if n := strings.Count(r.baton("devices"), " · added "); n != 8 {
			t.Error(n)
		}
	})

	t.Run("a second deploy elsewhere leaves this team alone", func(t *testing.T) {
		cmd := exec.Command(built, "deploy", "--dir", filepath.Join(root, "other"), "--port", "7461", "--owner", "eve")
		cmd.Env = append(os.Environ(), "COMPOSE_PROJECT_NAME=baton-e2e")
		out, err := cmd.CombinedOutput()
		if err == nil {
			t.Error("it went on")
		}
		want(t, string(out), "already has a Baton server, set up in "+dir)
		want(t, renyi.ok(t, "team", nil), "Alex Kim (alex)")
	})

	t.Run("news in a large project reaches everyone", func(t *testing.T) {
		// Mail servers take 100 addresses for one message, unless told otherwise.
		var all sync.WaitGroup
		busy := make(chan bool, 8)
		who := []string{"alex", "dana"}
		for i := range 100 {
			who = append(who, fmt.Sprint("crowd-", i))
		}
		for i := 2; i < len(who); i++ {
			all.Go(func() {
				busy <- true
				defer func() { <-busy }()
				var invite struct{ Link string }
				call(r, "/api/invites", in{"user": who[i]}, &invite)
				_, token, _ := strings.Cut(invite.Link, "#")
				call(r, "/api/join", in{"token": token, "device": "x"}, &struct{}{})
			})
		}
		all.Wait()
		begin("crowd", who...)
		_ = os.Remove(filepath.Join(r.home, ".baton", "team.json"))
		if s := r.cursor().ok(t, "assign", in{"project": "crowd", "tasks": []in{{"title": "Wave", "owner": "alex", "reviewer": "dana"}}}); strings.Contains(s, "did not get it") {
			t.Error(s)
		}
	})

	t.Run("doctor passes, including the forged sender check", func(t *testing.T) {
		want(t, a.baton("doctor"), "forged senders are caught", "the same for everyone")
	})

	t.Run("deploying again keeps people, mail and passwords", func(t *testing.T) {
		// As it was before 0.4, when nobody had written down who is in what: that is found out again.
		type state struct {
			Rooms []struct {
				ID, Name string
				Who      []string
			}
			Ties [][2]string
		}
		was, path := settings[state](t, dir, "hub", "hub.json"), filepath.Join(dir, "hub", "hub.json")
		old := settings[map[string]any](t, dir, "hub", "hub.json")
		for _, k := range []string{"rooms", "ties", "whole"} {
			delete(old, k)
		}
		data, _ := json.Marshal(old)
		write(t, path, string(data))
		want(t, deploy(), "were kept")
		is := settings[state](t, dir, "hub", "hub.json")
		for _, r := range was.Rooms {
			if i := slices.IndexFunc(is.Rooms, func(x struct {
				ID, Name string
				Who      []string
			}) bool {
				return x.ID == r.ID
			}); i < 0 || r.Name == "race" && !slices.Equal(slices.Sorted(slices.Values(r.Who)), is.Rooms[i].Who) {
				t.Error("not there, or not with the same people:", r)
			}
		}
		want(t, a.baton("update"), "already have the version")
		want(t, a.baton("inbox"), "Finish JSON today")
		want(t, renyi.ok(t, "team", nil), "Alex Kim (alex)")
		want(t, dana.ok(t, "project", in{"name": "checkout-v2"}), "version 2, final")
	})

	t.Run("the server follows the tested builds, and goes back from a broken one", func(t *testing.T) {
		if runtime.GOOS != "linux" {
			t.Skip("the script runs on the server, and that is Linux")
		}
		builds, auto := filepath.Join(root, "builds"), filepath.Join(root, "auto")
		publish := func(name, more string) (list string) {
			for _, f := range []string{"linux-amd64", "linux-arm64", "darwin-amd64", "darwin-arm64", "windows-amd64.exe", "windows-arm64.exe"} {
				text := read("..", "dist", "baton-"+f)
				if "baton-"+f == name {
					text = more
				}
				write(t, filepath.Join(builds, "baton-"+f), text)
				list += fmt.Sprintf("%x  baton-%s\n", sha256.Sum256([]byte(text)), f)
			}
			write(t, filepath.Join(builds, "SHA256SUMS"), list)
			return list
		}
		write(t, filepath.Join(auto, "follow.sh"), read("..", "follow.sh"))
		look := func() bool {
			cmd := exec.Command("bash", filepath.Join(auto, "follow.sh"), dir, "file://"+builds)
			cmd.Env = append(os.Environ(), "COMPOSE_PROJECT_NAME=baton-e2e")
			out, err := cmd.CombinedOutput()
			t.Log(string(out), read(auto, "log"))
			return err == nil
		}
		offers := func(list string) {
			t.Helper()
			res, err := http.Get(teamURL + "/dl/SHA256SUMS")
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			got, _ := io.ReadAll(res.Body)
			if string(got) != list {
				t.Errorf("people get\n%s\nand not\n%s", got, list)
			}
			want(t, a.baton("inbox"), "Finish JSON today")
		}
		good := publish("baton-windows-arm64.exe", "another program")
		if !look() {
			t.Fatal("it did not update")
		}
		offers(good)
		saved, _ := filepath.Glob(filepath.Join(auto, "backups", "*", "stalwart-data.tgz"))
		if len(saved) != 1 {
			t.Fatal(saved)
		}
		if out, err := exec.Command("tar", "-tzf", saved[0]).Output(); err != nil || strings.Count(string(out), "\n") < 5 {
			t.Error("the mail is not in the backup", err, string(out))
		}
		publish("baton-linux-"+runtime.GOARCH, "#!/bin/sh\necho broken >\"$3/app/baton\"\ncd \"$3\" && docker compose restart hub\nexit 1\n")
		if look() {
			t.Error("it says that a broken program runs")
		}
		offers(good)
	})

	t.Run("leaving puts this computer back as it was", func(t *testing.T) {
		d.baton("leave", "--yes")
		if there(d.home, ".baton") || there(d.home, ".cursor", "skills", "baton") {
			t.Error("something is left")
		}
		if s := read(d.home, ".codex", "config.toml"); s != "model = \"keep-me\"\n" {
			t.Error(s)
		}
		for _, f := range []string{".cursor/mcp.json", ".claude.json", ".claude/settings.json", ".codex/hooks.json", ".gemini/settings.json"} {
			wantNot(t, read(d.home, f), "baton")
		}
		want(t, read(d.home, ".claude", "settings.json"), "keep-me")
	})
}
