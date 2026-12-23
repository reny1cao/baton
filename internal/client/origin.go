package client

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	. "github.com/reny1cao/baton/internal/wire"
)

// Remembers which session wrote a message, so that when a teammate asks about
// it, the person can go back there with everything still in it. Teammates only
// ever see a random reference: the session id and folder stay here.

type Session struct {
	Ref     string `json:"ref"`
	Agent   string `json:"agent"` // claude, codex or other
	Client  string `json:"client"`
	Session string `json:"session,omitempty"`
	Cwd     string `json:"cwd"`
	At      string `json:"at"`
}

func sessionsPath() string { return Home("sessions.json") }

func claudeHome() string {
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		return d
	}
	return userHome(".claude")
}

var notWord = regexp.MustCompile(`[^a-zA-Z0-9]`)

// claudeSession: Claude Code sets the session id when it starts this server,
// but /clear and /resume change it without a restart. The transcript that holds
// this very tool call is the right one, so look for it first.
func claudeSession(cwd, toolUse string) string {
	started := os.Getenv("CLAUDE_CODE_SESSION_ID")
	dir := filepath.Join(claudeHome(), "projects", notWord.ReplaceAllString(cwd, "-"))
	entries, err := os.ReadDir(dir)
	if toolUse == "" || err != nil {
		return started
	}
	type file struct {
		id string
		at time.Time
	}
	var files []file
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".jsonl")
		if i, err := e.Info(); ok && err == nil && time.Since(i.ModTime()) < 10*time.Minute {
			files = append(files, file{id, i.ModTime()})
		}
	}
	slices.SortFunc(files, func(a, b file) int { return b.at.Compare(a.at) })
	for _, f := range files[:min(5, len(files))] {
		if data, err := os.ReadFile(filepath.Join(dir, f.id+".jsonl")); err == nil && bytes.Contains(data, []byte(toolUse)) {
			return f.id
		}
	}
	return started
}

func codexSession(meta map[string]any) string {
	turn, _ := meta["x-codex-turn-metadata"].(map[string]any)
	if s, ok := meta["x-codex-turn-metadata"].(string); ok {
		_ = json.Unmarshal([]byte(s), &turn)
	}
	for _, v := range []any{turn["thread_id"], turn["session_id"], meta["threadId"], os.Getenv("CODEX_THREAD_ID")} {
		if s, _ := v.(string); s != "" {
			return s
		}
	}
	return ""
}

// workDir is the folder the person is working in.
func workDir() string {
	if d := os.Getenv("CLAUDE_PROJECT_DIR"); d != "" {
		return d
	}
	d, _ := os.Getwd()
	return d
}

// recordSession notes the session making this call.
func recordSession(client string, meta map[string]any) *Session {
	s := &Session{Agent: "other", Client: client, Cwd: workDir(), At: time.Now().UTC().Format(time.RFC3339)}
	if s.Client == "" {
		s.Client = "unknown"
	}
	if os.Getenv("CLAUDE_CODE_SESSION_ID") != "" || strings.Contains(strings.ToLower(client), "claude-code") {
		s.Agent = "claude"
		use, _ := meta["claudecode/toolUseId"].(string)
		s.Session = claudeSession(s.Cwd, use)
	} else if strings.Contains(strings.ToLower(client), "codex") {
		s.Agent = "codex"
		s.Session = codexSession(meta)
	}
	var all []Session
	_ = readJSON(sessionsPath(), &all)
	at := slices.IndexFunc(all, func(o Session) bool {
		if s.Session != "" {
			return o.Session == s.Session
		}
		return o.Session == "" && o.Cwd == s.Cwd && o.Client == s.Client
	})
	if at >= 0 {
		s.Ref = all[at].Ref
		all = slices.Delete(all, at, at+1)
	} else {
		b := make([]byte, 9)
		_, _ = rand.Read(b)
		s.Ref = base64.RawURLEncoding.EncodeToString(b)
	}
	all = append(all, *s)
	data, _ := json.Marshal(all[max(0, len(all)-500):])
	_ = writePrivate(sessionsPath(), data)
	return s
}

// sessionFor is the session of mine that a teammate's message is about.
func sessionFor(id string, b *Board) *Session {
	var all []Session
	if readJSON(sessionsPath(), &all) != nil {
		return nil
	}
	var msgs []*Msg
	if m := b.ByID[id]; m != nil {
		if about := b.ByID[m.Env.Re]; about != nil {
			msgs = append(msgs, about)
		}
		if t := b.Tasks[m.Env.Re]; t != nil {
			msgs = append(msgs, reversed(t.History)...)
		}
	}
	for _, m := range append(msgs, reversed(b.thread(id))...) {
		if !m.Mine || m.Env.Origin == nil {
			continue
		}
		for _, s := range all {
			if s.Ref == m.Env.Origin.Ref && s.Session != "" && exists(s.Cwd) {
				return &s
			}
		}
	}
	return nil
}

func reversed(m []*Msg) []*Msg {
	m = slices.Clone(m)
	slices.Reverse(m)
	return m
}

// reopen is the command that goes back to a session, for the person to run. It
// opens a copy, so answering a question does not change the work itself.
func (s *Session) reopen(system string) string {
	resume := "claude --fork-session --resume " + s.Session
	if s.Agent == "codex" {
		resume = "codex fork " + s.Session
	}
	// Two lines on Windows: its own PowerShell has no &&, and pushd changes the drive in both of its shells.
	if system == "windows" {
		return "pushd \"" + s.Cwd + "\"\n" + resume
	}
	return "cd " + shellQuote(s.Cwd) + " && " + resume
}

func (s *Session) Reopen() string { return s.reopen(runtime.GOOS) }

var plainPath = regexp.MustCompile(`^[\w@%+=:,./-]+$`)

func shellQuote(s string) string {
	if plainPath.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
