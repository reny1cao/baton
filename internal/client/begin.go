package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	. "github.com/reny1cao/baton/internal/wire"
)

// A press on "Let my AI go on with it", or words written to one's AI while none listens,
// starts Claude Code on this person's computer, in the background and with the rights
// they gave it there. Nothing that somebody else writes can do that, and their words
// are not in what it is started with: it reads them as it reads all messages.

const begunKeyword = "baton-begun"

// Patience is how long an AI that is at work has to hear what was written to it.
const beginAfter, beginUntil = 20 * time.Second, 3 * 24 * time.Hour

// Begins is what an AI should start with now or in a moment, the oldest first.
func (b *Board) Begins() (out []*Msg) {
	for _, m := range b.Msgs {
		if !m.Mine || m.Env.Origin != nil || m.Begun || m.Hidden() || b.withdrawn[m.Env.ID] != nil || time.Since(m.Time()) > beginUntil {
			continue
		}
		switch e := &m.Env; {
		case e.In == OwnAI && !m.Heard:
			out = append(out, m)
		case e.Kind == Claim && e.Begins && !slices.ContainsFunc(b.thread(e.Re), func(o *Msg) bool {
			return o.Mine && o.Env.Origin != nil && o.Place() > m.Place()
		}):
			out = append(out, m)
		}
	}
	return
}

// work is how Claude Code is started: where, going on with which session, and with which words.
type work struct {
	dir, session, words string
}

// beginning finds that on this computer. It is nil where the work belongs to another
// computer, or Claude Code was never used with Baton.
func (b *Board) beginning(m *Msg, all []Session) *work {
	all = slices.DeleteFunc(slices.Clone(all), func(s Session) bool { return s.Agent != "claude" || !exists(s.Cwd) })
	if len(all) == 0 {
		return nil
	}
	newest := all[len(all)-1]
	if m.Env.Kind == Claim {
		h := b.ByID[m.Env.Re]
		if h == nil {
			return nil
		}
		w := &work{dir: newest.Cwd, words: fmt.Sprintf("The user pressed “Let my AI go on with it” in Baton, on handoff %s from %s. It is taken already. Read it with Baton's read tool, tell the user in a sentence or two what you will do with its report tool, and do it. The user is not in front of this conversation: say how far you are, that it is finished, and what only they can decide with report, and nowhere else. If this folder is not the one that the work is about, find the right one, or ask.", h.Env.ID, h.From)}
		if s := b.sessionOf(h.Env.Project, all); s != nil {
			w.dir = s.Cwd
		}
		if r := h.Env.Repo; r != nil && r.Remote != "" {
			tried := map[string]bool{}
			for _, s := range slices.Backward(all) {
				if !tried[s.Cwd] && len(tried) < 12 {
					tried[s.Cwd] = true
					if own := readRepo(s.Cwd); own != nil && sameRemote(own.Remote, r.Remote) {
						w.dir = s.Cwd
						break
					}
				}
			}
		}
		return w
	}
	w := &work{dir: newest.Cwd, words: "The user wrote to you in Baton. Read it with Baton's inbox tool, and do what they ask. They are not in front of this conversation: answer with Baton's report tool, and nowhere else."}
	about := b.ByID[m.Env.Re]
	if about == nil || about.Env.Origin == nil || about.Env.In != OwnAI {
		// It goes on with what the AI last spoke about, as in any conversation.
		for _, o := range b.Msgs {
			if o.Mine && o.Env.In == OwnAI && o.Env.Origin != nil && o.Env.Origin.Client != deskClient && o.Place() < m.Place() && m.Time().Sub(o.Time()) < beginUntil {
				about = o
			}
		}
	}
	if about != nil && about.Env.Origin != nil {
		i := slices.IndexFunc(all, func(s Session) bool { return s.Ref == about.Env.Origin.Ref && s.Session != "" })
		if i < 0 {
			return nil // that was on another computer, or in another tool
		}
		w.dir, w.session = all[i].Cwd, all[i].Session
	}
	return w
}

// sessionOf is the last session here that had to do with a project.
func (b *Board) sessionOf(project string, all []Session) *Session {
	if project == "" {
		return nil
	}
	for _, m := range slices.Backward(b.Msgs) {
		if m.Mine && m.Env.Project == project && m.Env.Origin != nil {
			if i := slices.IndexFunc(all, func(s Session) bool { return s.Ref == m.Env.Origin.Ref }); i >= 0 {
				return &all[i]
			}
		}
	}
	return nil
}

var remoteParts = regexp.MustCompile(`^(?:\w+://)?(?:[^@/]+@)?([^:/]+)(?::\d+)?[:/]+(.+?)(?:\.git)?/?$`)

// sameRemote: git@host:a/b.git and https://host/a/b are the same.
func sameRemote(a, b string) bool {
	return a != "" && strings.EqualFold(remoteParts.ReplaceAllString(a, "$1/$2"), remoteParts.ReplaceAllString(b, "$1/$2"))
}

// What it may do without asking: read, and speak to the user. All else asks as always.
var beginTools = []string{"read", "inbox", "team", "project", "report"}

func (w *work) args() []string {
	var may []string
	for _, t := range beginTools {
		may = append(may, "mcp__"+entryName+"__"+t)
	}
	args := []string{"--allowedTools", strings.Join(may, ",")}
	if w.session != "" {
		args = append(args, "--resume", w.session)
	}
	return append(args, "--bg", w.words)
}

// shellNoise is what a shell without a terminal complains about.
var shellNoise = regexp.MustCompile(`(?m)^.*(?:job control|terminal process group|can't set tty pgrp).*$`)

// claude runs Claude Code as it would run in the person's terminal: an app has not
// heard of what their shell sets up.
func claude(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "claude", args...)
	if runtime.GOOS != "windows" {
		shell := os.Getenv("SHELL")
		if name := filepath.Base(shell); name != "zsh" && name != "bash" {
			shell = map[bool]string{true: "/bin/zsh", false: "/bin/sh"}[runtime.GOOS == "darwin"]
		}
		cmd = exec.CommandContext(ctx, shell, append([]string{"-lic", `PATH="$PATH:$HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin"; exec claude "$@"`, "baton"}, args...)...)
	}
	hideWindow(cmd)
	cmd.Dir, cmd.WaitDelay = dir, 3*time.Second // what goes on in the background may keep hold of the output
	out, err := cmd.Output()
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil
	}
	if failed := (*exec.ExitError)(nil); errors.As(err, &failed) {
		lines := strings.Split(strings.TrimSpace(shellNoise.ReplaceAllString(string(out)+"\n"+string(failed.Stderr), "")), "\n")
		err = errors.New(first(lines[len(lines)-1], err.Error()))
	}
	return string(out), err
}

// deskClient is who says in the conversation with one's AI what went wrong with starting it.
const deskClient = "baton-desk"

func (b *Baton) aiSays(ctx context.Context, job, text string) {
	_, _ = b.report(ctx, report{text: text, job: job}, From{Session: &Session{Client: deskClient, Ref: deskClient}})
}

var backgrounded = regexp.MustCompile(`backgrounded\W+([0-9a-f]{6,})`)

// begin starts what waits, unless another computer does. It gives what runs now, by its id in Claude Code.
func (d *deskApp) begin(ctx context.Context) (runs []string) {
	board, err := d.b.Board(ctx)
	if err != nil {
		return nil
	}
	var all []Session
	_ = readJSON(sessionsPath(), &all)
	for _, m := range board.Begins() {
		if m.Env.In == OwnAI && time.Since(m.Time()) < beginAfter {
			continue
		}
		w := board.beginning(m, all)
		if w == nil {
			continue
		}
		var mine struct{ Yours bool }
		if err := d.b.Hub.Call(ctx, "POST", "/api/begin", map[string]string{"id": m.Env.ID}, &mine); err != nil || !mine.Yours {
			continue
		}
		if err := d.b.mailbox.Mark(ctx, []*Msg{m}, begunKeyword); err != nil {
			continue
		}
		soon, cancel := context.WithTimeout(ctx, time.Minute)
		out, err := claude(soon, w.dir, w.args()...)
		cancel()
		if err != nil {
			d.b.aiSays(ctx, m.Env.ID, fmt.Sprintf(d.say("I could not start on this computer. Claude Code says: %s", "我在这台电脑上没能开工。Claude Code 说：%s"), Cut(oneLine(err.Error()), 200)))
			continue
		}
		if id := backgrounded.FindStringSubmatch(out); id != nil {
			runs = append(runs, id[1])
		}
	}
	return
}

// job is one of what "claude agents --json" lists, after whatever the shell had to say.
type job struct{ ID, State, WaitingFor string }

var jobList = regexp.MustCompile(`(?s)\[\s*(?:\{.*\}\s*)?\]\s*$`)

// stuck tells the person when what was started waits for a permission. It can ask them
// anything else itself, and only this has to be done at the computer.
func (d *deskApp) stuck(ctx context.Context, runs map[string]bool) {
	soon, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	out, err := claude(soon, Home(), "agents", "--json", "--all")
	var all []job
	if err != nil || json.Unmarshal(jobList.Find([]byte(out)), &all) != nil {
		return
	}
	for id, told := range runs {
		i := slices.IndexFunc(all, func(j job) bool { return j.ID == id })
		switch {
		case i < 0 || all[i].State == "done" || all[i].State == "stopped":
			delete(runs, id)
		case all[i].State == "failed":
			delete(runs, id)
			d.b.aiSays(ctx, id, d.say("I had to stop: something went wrong in Claude Code. On the computer, “claude agents” shows what.", "我停下了：Claude Code 出了问题。在电脑上用 claude agents 可以看到原因。"))
		case all[i].State == "blocked" && all[i].WaitingFor != "" && all[i].WaitingFor != "input needed":
			if runs[id] = true; !told {
				d.b.aiSays(ctx, id, d.say("I need your permission to go on. On the computer, “claude agents” shows for what.", "我需要你允许一步才能继续。在电脑上用 claude agents 可以看到是什么。"))
			}
		default:
			runs[id] = false
		}
	}
}

// startAIs does that for as long as the app runs. news says that something may wait.
func (d *deskApp) startAIs(ctx context.Context, news <-chan bool) {
	runs := map[string]bool{} // whether the person knows that it waits
	again := time.NewTicker(30 * time.Second)
	defer again.Stop()
	for soon := (<-chan time.Time)(nil); ; {
		select {
		case <-ctx.Done():
			return
		case <-news: // a press starts at once
			soon = time.After(beginAfter + time.Second) // for what an open AI may still hear by itself
		case <-soon:
			soon = nil
		case <-again.C:
			if len(runs) > 0 {
				d.stuck(ctx, runs)
			}
			continue
		}
		for _, id := range d.begin(ctx) {
			runs[id] = false
		}
	}
}
