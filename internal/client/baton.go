package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/reny1cao/baton/internal/jmap"
	. "github.com/reny1cao/baton/internal/wire"
)

// The team verbs. The MCP tools and the command line both go through here, so
// the same checks apply however a message is written.

const (
	maxFiles = 20
	maxBytes = 20 << 20
	// The hub refuses this name for people, so it can never be someone's.
	recordUser = "team"
	// How many earlier messages go along when work is passed on.
	maxPassed = 100
)

var fileTypes = map[string]string{
	".md": "text/markdown", ".txt": "text/plain", ".json": "application/json", ".csv": "text/csv", ".html": "text/html", ".pdf": "application/pdf",
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp", ".svg": "image/svg+xml", ".patch": "text/x-patch", ".diff": "text/x-patch", ".zip": "application/zip",
}

type sent struct {
	at  time.Time
	env *Envelope
	// The server did not answer, so it may or may not have gone out.
	unsure bool
}

type Baton struct {
	Config  *Config
	Hub     *Hub
	mailbox *Mailbox
	auth    string
	allow   []*regexp.Regexp
	// Who is on the team, and who takes work first, when the hub itself asks. Otherwise the hub is asked.
	directory func() *Team
	claims    func(id, holder string, back bool) error
	begins    func(r Room) error
	// What was said in this person's projects, as the Baton server has it, and a file that came with it.
	past func(ctx context.Context) ([]*Msg, error)
	kept func(ctx context.Context, m *Msg, f File) ([]byte, error)

	mu     sync.Mutex
	recent map[string]sent
	// Handoffs that the agent was asked about when it passed work on.
	offered map[string]bool
}

// Load opens Baton as this computer has joined it.
func Load() (*Baton, error) {
	c, err := LoadConfig()
	if err != nil {
		return nil, err
	}
	p, err := LoadPassword(c.Address)
	if err != nil {
		return nil, err
	}
	return Connect(c, p)
}

func Connect(c *Config, password string) (*Baton, error) {
	b := &Baton{Config: c, auth: jmap.Basic(c.Address, password), recent: map[string]sent{}, offered: map[string]bool{}}
	for _, a := range c.Allow {
		re, err := regexp.Compile(a)
		if err != nil {
			return nil, fmt.Errorf("%s: the pattern %q under \"allow\" does not work: %w", Home("config.json"), a, err)
		}
		b.allow = append(b.allow, re)
	}
	b.Hub = &Hub{c.URL, b.auth}
	b.mailbox = newMailbox(b.mail(c.URL), c.Address, mailPath(), false)
	b.mailbox.pages = c.URL
	r := &record{hub: b.Hub, address: c.Address, path: Home("cache", "record.json")}
	b.past, b.kept = r.sync, r.file
	return b, nil
}
func mailPath() string { return Home("cache", "mail.json") }
func (b *Baton) mail(base string) *jmap.Client {
	return &jmap.Client{Base: base, Auth: b.auth, Using: jmap.MailUsing, HTTP: web}
}

func (b *Baton) Me() string { return b.Config.User }
func (b *Baton) Team(ctx context.Context) (*Team, error) {
	if b.directory != nil {
		return b.directory(), nil
	}
	return b.Hub.Team(ctx)
}
func (b *Baton) Wait(ctx context.Context, d time.Duration) bool {
	return b.mailbox.WaitForChange(ctx, d, nil)
}

// WaitAfter is Wait for whoever did something with what they found: more can
// come while a notification is on its way out, and nothing would tell of it.
func (b *Baton) WaitAfter(ctx context.Context, d time.Duration, found *Board) bool {
	return b.mailbox.WaitForChange(ctx, d, func() bool {
		_, now, err := b.mailbox.look(ctx)
		return err == nil && now != found.At
	})
}

// Board is what this person has, and what was said in their projects before they came.
// Messages from people who have left still count: they are history.
func (b *Baton) Board(ctx context.Context) (*Board, error) {
	type result struct {
		msgs []*Msg
		err  error
	}
	c := make(chan result, 1)
	go func() {
		msgs, err := b.past(ctx)
		c <- result{msgs, err}
	}()
	own, at, err := b.mailbox.look(ctx)
	r := <-c
	t, e := b.Team(ctx)
	if err = errors.Join(err, r.err, e); err != nil {
		return nil, firstError(err)
	}
	all := merge(own, r.msgs, b.Me())
	msgs, early := t.sift(all, b.Me())
	if early && b.directory == nil {
		// Somebody may have added them a moment ago
		if t, err = b.Hub.NewTeam(ctx); err != nil {
			return nil, err
		}
		msgs, _ = t.sift(all, b.Me())
	}
	board := newBoard(msgs, t.Rooms...)
	board.At, board.past = at, map[string]bool{}
	for _, m := range r.msgs {
		board.past[m.Env.ID] = true
	}
	return board, nil
}

// sift leaves out what was said in projects that this person is not in, or by somebody who never
// was. early is true when some of that is so new that the directory may be older.
func (t *Team) sift(all []*Msg, me string) (msgs []*Msg, early bool) {
	msgs = slices.DeleteFunc(slices.Clone(all), func(m *Msg) bool {
		id := RoomOf(&m.Env)
		if r := t.room(id); id == "" || r.Has(me) && r.Had(m.From) {
			return false
		}
		early = early || age(m) < 2*time.Minute
		return true
	})
	return
}

// firstError: both mailboxes usually fail for one reason. Say it once.
func firstError(err error) error {
	var many interface{ Unwrap() []error }
	if errors.As(err, &many) {
		return many.Unwrap()[0]
	}
	return err
}

func (b *Baton) Person(ctx context.Context, who string) (*Member, error) {
	t, err := b.Team(ctx)
	if err != nil {
		return nil, err
	}
	if i := slices.IndexFunc(t.Members, func(m Member) bool { return m.User == who }); i >= 0 {
		return &t.Members[i], nil
	}
	// Someone who joined just now may fit the name better than anyone known.
	if b.directory == nil {
		if t, err = b.Hub.NewTeam(ctx); err != nil {
			return nil, err
		}
	}
	return t.Find(who)
}

// whose finds somebody whose work may go on without them: also one who left the team.
func (b *Baton) whose(ctx context.Context, who string) (m *Member, left bool, err error) {
	m, err = b.Person(ctx, who)
	if err == nil && m.User == who {
		return m, false, nil
	}
	if t, e := b.Team(ctx); e == nil && err != nil && t.gone(who) != nil {
		return t.gone(who), true, nil
	}
	// Of those who left before 0.3 only what they wrote is known. Whoever is called like them is somebody else.
	if board, e := b.Board(ctx); e == nil && slices.ContainsFunc(board.Msgs, func(m *Msg) bool { return m.From == who }) {
		return &Member{User: who, Name: who}, true, nil
	}
	return m, false, err
}

// author is who wrote something, by username. Somebody with a similar name would not know what is meant.
func (b *Baton) author(ctx context.Context, user string) (*Member, error) {
	m, err := b.Person(ctx, user)
	if err == nil && m.User != user {
		t, err := b.Team(ctx)
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("%s is not here any more. Nothing was sent. If somebody else should be asked, give their username. Who the user knows:\n%s", t.Named(user), t.list())
	}
	return m, err
}

// From says where a message was written: in which session, with which files.
type From struct {
	Session *Session
	Files   []string
	// Files that are on the mail server already, from a page.
	Uploads []File
	// Files that go along with work that is passed on.
	Passed []passedFile
	// Add the state of the code in the session's folder.
	Code bool
}

func (b *Baton) attach(paths []string) ([]attachment, error) {
	if len(paths) > maxFiles {
		return nil, fmt.Errorf("At most %d files in one message. Send an archive instead.", maxFiles)
	}
	var out []attachment
	total := 0
	for _, p := range paths {
		if !filepath.IsAbs(p) {
			p = filepath.Join(workDir(), p)
		}
		info, err := os.Stat(p)
		if err != nil || !info.Mode().IsRegular() {
			return nil, fmt.Errorf("Not a file: %s. Nothing was sent.", p)
		}
		name := filepath.Base(p)
		if IsSecretFile(p) {
			return nil, fmt.Errorf("Not sent: %s usually holds credentials.", name)
		}
		if total += int(info.Size()); total > maxBytes {
			return nil, errors.New("The files are over 20 MB together. Share a link instead. Nothing was sent.")
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, fmt.Errorf("%s cannot be read. Nothing was sent.", p)
		}
		if !bytes.Contains(data[:min(len(data), 8000)], []byte{0}) {
			if err := NoSecret(string(data), name, b.allow); err != nil {
				return nil, err
			}
		}
		out = append(out, attachment{name: name, kind: fileType(name), data: data})
	}
	return out, nil
}

func fileType(name string) string {
	return first(fileTypes[strings.ToLower(filepath.Ext(name))], "application/octet-stream")
}

// send is what every outgoing message passes through.
func (b *Baton) send(ctx context.Context, env Envelope, f From) (*Envelope, error) {
	own := env.ID != "" // a page gives its messages an id before it knows whether they arrive
	if !own {
		env.ID = NewID(env.Kind)
	}
	env.V, env.From, env.At = version(&env), b.Me(), time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	if env.Thread == "" {
		env.Thread = env.ID
	}
	if len(env.To) == 0 {
		return nil, errors.New("There is nobody to send this to.")
	}
	if err := Check(&env); err != nil {
		return nil, fmt.Errorf("%w. Nothing was sent.", err)
	}
	if f.Session != nil {
		env.Origin = &Origin{Ref: f.Session.Ref, Client: f.Session.Client, Device: b.Config.Device}
		if f.Code {
			env.Repo = readRepo(f.Session.Cwd)
		}
	}
	if others := b.notMe(env.Audience()); f.Session != nil && len(others) > 1 {
		t, err := b.Team(ctx)
		if err != nil {
			return nil, err
		}
		own := env
		own.Passed = nil
		for _, u := range t.calledIn(own.Render(), others) {
			if !slices.Contains(env.Mentions, u) {
				env.Mentions = append(env.Mentions, u)
			}
		}
	}
	files, err := b.attach(f.Files)
	if err != nil {
		return nil, err
	}
	total := 0
	for _, x := range files {
		total += len(x.data)
	}
	for _, x := range f.Uploads {
		files = append(files, attachment{name: x.Name, kind: x.Type, blob: x.BlobID})
		total += x.Size
	}
	if len(files) > maxFiles {
		return nil, &Plain{"At most %d files fit in one message.", []any{maxFiles}}
	}
	if total > maxBytes {
		return nil, errors.New("The files are over 20 MB together. Share a link instead. Nothing was sent.")
	}
	var left []string
	for _, x := range f.Passed {
		if total+x.Size > maxBytes || len(files) >= maxFiles {
			left = append(left, x.Name+" (from "+x.from+")")
			continue
		}
		total += x.Size
		file := attachment{name: x.Name, kind: x.Type, blob: x.BlobID}
		if x.m.Shared {
			// The Baton server has it, and only what is in one's own mailbox can be attached.
			if file.data, err = b.File(ctx, x.m, x.File); err != nil {
				return nil, err
			}
			file.blob = ""
		}
		files = append(files, file)
	}
	if left != nil {
		env.Body = Join("\n\n", env.Body, "These files that came with the work did not fit in one message, so they are not here. Ask for them: "+strings.Join(left, ", ")+".")
	}
	if err := NoSecret(env.Render()+"\n"+env.Subject(), "the message", b.allow); err != nil {
		return nil, err
	}
	if env.Closes == "" && strings.HasPrefix(env.Re, "h-") && (env.Kind == Note || env.Kind == Review) {
		env.Closes = Nothing
	}
	// An agent that retries after a slow reply must not send twice.
	tasks := slices.Clone(env.Tasks)
	for i := range tasks {
		tasks[i].ID, tasks[i].DependsOn = "", nil
	}
	data, _ := json.Marshal([]any{env.Kind, env.To, env.In, env.Re, env.Project, env.Body, env.Packet, env.Status, env.Verdict, env.Share, tasks, f.Files, env.Passed, env.Closes})
	b.mu.Lock()
	defer b.mu.Unlock()
	old, again := b.recent[string(data)]
	switch {
	case own: // nothing here is a second try by mistake
	case again && !old.unsure && time.Since(old.at) < time.Minute:
		return old.env, nil
	case again && old.unsure && time.Since(old.at) < time.Hour:
		if _, err := b.mailbox.Sync(ctx); err != nil {
			return nil, err
		}
		if b.mailbox.has(old.env.ID) {
			b.recent[string(data)] = sent{at: time.Now(), env: old.env}
			return old.env, nil
		}
		at := env.At
		env = *old.env // under the same id, so that nobody sees it twice
		env.At = at
	}
	err = b.mailbox.Send(ctx, &env, files)
	if jmap.Is(err, "unreachable") || jmap.Is(err, "http-502") || jmap.Is(err, "http-504") {
		b.recent[string(data)] = sent{time.Now(), &env, true}
		return nil, fmt.Errorf("%w It is not certain whether this was sent. Trying again with the same words is safe: nobody gets it twice.", err)
	}
	if err != nil && !jmap.Is(err, "partly") {
		return nil, err
	}
	if some := (*jmap.Error)(nil); errors.As(err, &some) && b.directory == nil {
		// Or the pages would say that they have it. One that is older than this does not want to know.
		_ = b.Hub.Call(ctx, "POST", "/api/missed", map[string]any{"id": env.ID, "who": some.Missed}, nil)
	}
	// What was said about the same thing before this is no longer the last word: saying it again is news.
	// Neither is what was taken back: whoever asks it again wants to know after all.
	maps.DeleteFunc(b.recent, func(_ string, s sent) bool {
		return env.Re != "" && (s.env.Re == env.Re || env.Closes == Withdrawn && s.env.ID == env.Re)
	})
	b.recent[string(data)] = sent{at: time.Now(), env: &env}
	return &env, err
}

// work is what changes something for everyone in a project.
func work(k Kind) bool {
	return k == Share || k == Assign || k == TaskUpdate || k == Review || k == Claim
}

// version is 2 for work in a project that has an id. Versions before 0.3 would answer it
// in front of others, so to them it is a text and nothing to act on.
func version(e *Envelope) int {
	if e.In != "" && e.In != Everyone && work(e.Kind) {
		return 2
	}
	return 1
}

// private is true for a message between a few people, which only they may see news about.
func private(ids ...string) bool {
	return slices.ContainsFunc(ids, func(id string) bool {
		kind, _, _ := strings.Cut(id, "-")
		return slices.Contains([]string{"h", "q", "a", "n", "m"}, kind)
	})
}

// forAll is true for work from before 0.3, which was for the whole team without saying so.
func forAll(e *Envelope) bool {
	return e.In == "" && work(e.Kind) && !private(e.Re, e.Thread)
}

type found struct {
	msg  *Msg
	task *TaskNow
	*Board
}

func (b *Baton) find(ctx context.Context, id string) (*found, error) {
	board, err := b.Board(ctx)
	if err != nil {
		return nil, err
	}
	f := &found{board.ByID[id], board.Tasks[id], board}
	if f.msg == nil && f.task != nil {
		f.msg = f.task.History[0]
	}
	if f.msg == nil {
		return nil, fmt.Errorf("There is no message or task %s in your mailbox. Use inbox or project to see ids.", id)
	}
	return f, nil
}

func (b *Baton) handoff(ctx context.Context, to string, p Packet, project string, group bool, continues string, outside bool, f From) (*Envelope, *Member, error) {
	m, err := b.Person(ctx, to)
	if err != nil {
		return nil, nil, err
	}
	if m.User == b.Me() {
		return nil, nil, errors.New("That is you. To save progress for yourself, use share with type \"checkpoint\".")
	}
	f.Code = true
	env := Envelope{Kind: Handoff, To: []string{m.User}, Packet: &p, Project: Slug(strings.TrimPrefix(project, "p/"))}
	if env.Passed, f.Passed, err = b.passOn(ctx, continues, m, outside); err != nil {
		return nil, nil, err
	}
	if group {
		if env.Project == "" {
			return nil, nil, errors.New("Say which project's group this belongs in. Nothing was sent.")
		}
		if err := b.inGroup(ctx, project, m.User, &env); err != nil {
			return nil, nil, err
		}
	} else if board, err := b.Board(ctx); err != nil {
		return nil, nil, err
	} else if !board.rooms["p/"+env.Project].Has(m.User) {
		env.Project = "" // whoever is not in it does not hear its name
	}
	e, err := b.send(ctx, env, f)
	return e, m, err
}

type passedFile struct {
	File
	from string
	m    *Msg // which it came with
}

// passOn collects what came with work that is now passed on: the messages as
// they were written, and their files. Asked to retell a handoff, agents drop
// most of it, so this does not depend on them. outside is that the user said yes
// to showing it to somebody who is not in the project that it is from.
func (b *Baton) passOn(ctx context.Context, id string, to *Member, outside bool) ([]Envelope, []passedFile, error) {
	t, err := b.Team(ctx)
	if err != nil {
		return nil, nil, err
	}
	if id == "" || id == "none" {
		board, err := b.Board(ctx)
		if err != nil {
			return nil, nil, err
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		var from []*Msg
		for _, m := range board.Msgs {
			// "none" counts only from someone who has seen which ones there are. Agents say it without looking.
			if m.Env.Kind == Handoff && !m.Mine && !m.Done && board.withdrawn[m.Env.ID] == nil && !slices.Contains(board.declined[m.Env.ID], b.Me()) && m.From != "" && m.From != to.User && age(m) < recent && !(id == "none" && b.offered[m.Env.ID]) {
				from = append(from, m)
			}
		}
		from = from[max(0, len(from)-30):]
		for _, m := range from {
			b.offered[m.Env.ID] = true
		}
		if from == nil {
			return nil, nil, nil
		}
		return nil, nil, fmt.Errorf("Nothing was sent yet. Did this work, or a part of it, reach the user in one of these?\n%s\nThen call this again with its id in continues: what it said, its limits and its files go along word for word. If it did not, use continues: \"none\".", strings.Join(each(from, t.line(board)), "\n"))
	}
	f, err := b.find(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	// What was said between the two who had the work goes on with it. What I asked
	// someone else about it does not, and nor does what others wrote to me about
	// work that I shared with everyone.
	var with []string
	if !f.msg.Mine {
		with = []string{f.msg.From}
	} else if RoomOf(&f.msg.Env) == "" {
		with = f.msg.Env.To
	}
	var out []Envelope
	var files []passedFile
	for _, m := range f.about(id) {
		if m.From == "" {
			continue // no teammate wrote it
		}
		if m != f.msg && RoomOf(&m.Env) == "" && !(f.task != nil && f.task.toldAll(m, t)) && !slices.ContainsFunc(with, func(u string) bool { return m.From == u || slices.Contains(m.Env.To, u) }) {
			continue
		}
		e := m.Env
		e.V, e.From, e.Origin, e.Passed = 1, m.From, nil, nil
		if f.task != nil && e.Kind == Assign {
			// The other tasks in the plan are not part of this work.
			e.Tasks = []Task{f.task.Task}
		}
		for _, p := range append(slices.Clone(m.Env.Passed), e) {
			// The same message can arrive along two ways.
			if !slices.ContainsFunc(out, func(x Envelope) bool { return x.ID == p.ID }) {
				out = append(out, p)
			}
		}
		for _, x := range m.Files {
			if !slices.ContainsFunc(files, func(y passedFile) bool { return x.Name == y.Name && x.Size == y.Size }) {
				files = append(files, passedFile{x, m.From, m})
			}
		}
	}
	if !outside {
		var from []string
		for _, e := range out {
			id, name := RoomOf(&e), "another project"
			r := f.rooms[id]
			if r != nil {
				name = r.Name
			}
			if id != "" && !r.Has(to.User) && !slices.Contains(from, name) {
				from = append(from, name)
			}
		}
		if from != nil {
			return nil, nil, fmt.Errorf("Nothing was sent yet. This work comes from %s, and %s is not in it. %d message(s) and %d file(s) of it would go along, word for word. Ask the user whether %s may have all of that. If they say yes, call this again with outside_project: true. If not, leave out continues, and write only what %s may know.", unfence(strings.Join(from, " and ")), to.Name, len(out), len(files), to.Name, to.Name)
		}
	}
	// Far more than any real conversation has. What must not be done goes last.
	for len(out) > maxPassed {
		i := slices.IndexFunc(out, func(e Envelope) bool { return e.Packet == nil || e.Packet.Stops == nil })
		out = slices.Delete(out, max(0, i), max(0, i)+1)
	}
	return out, files, nil
}

type question struct {
	to, text, context, about, wants string
	// The project whose group this is asked in, or "" to ask in private.
	group string
}

func (b *Baton) ask(ctx context.Context, q question, f From) (*Envelope, *Member, error) {
	env, find := Envelope{Kind: Question, Body: q.text, Wants: first(q.wants, "answer")}, b.Person
	if q.about != "" {
		about, err := b.find(ctx, q.about)
		if err != nil {
			return nil, nil, err
		}
		env.Re, env.Thread, env.Project = q.about, about.msg.Env.Thread, about.msg.Env.Project
		if q.to == "" {
			q.to, find = about.msg.From, b.author
			if about.task != nil {
				q.to = first(about.task.Owner, q.to)
			}
		}
	}
	if q.to == "" {
		return nil, nil, errors.New("Say who to ask.")
	}
	m, err := find(ctx, q.to)
	if err != nil {
		return nil, nil, err
	}
	if m.User == b.Me() {
		return nil, nil, errors.New("That is your own work: you can answer this yourself.")
	}
	if q.context != "" {
		env.Packet = &Packet{Context: q.context}
	}
	env.To = []string{m.User}
	if err := b.inGroup(ctx, q.group, m.User, &env); err != nil {
		return nil, nil, err
	}
	e, err := b.send(ctx, env, f)
	return e, m, err
}

// inGroup says something to one person in front of everyone in a project, if there is one.
func (b *Baton) inGroup(ctx context.Context, project, user string, env *Envelope) error {
	if project == "" {
		return nil
	}
	board, err := b.Board(ctx)
	if err != nil {
		return err
	}
	if err := b.intoGroup(ctx, board, project, env); err != nil {
		return err
	}
	if !slices.Contains(env.To, user) {
		return fmt.Errorf("%s is not in the conversation about %s. Nothing was sent.", user, project)
	}
	among(env, user)
	return nil
}

// waitForAnswer waits for an answer to one of my questions, or for words that may be one, see
// since. The board is the one that has either, or nil when nothing came.
func (b *Baton) waitForAnswer(ctx context.Context, id string, d time.Duration) (*Board, *Msg, error) {
	t, err := b.Team(ctx)
	if err != nil {
		return nil, nil, err
	}
	for end := time.Now().Add(d); ; {
		board, err := b.Board(ctx)
		if err != nil {
			return nil, nil, err
		}
		for _, m := range board.Msgs {
			if m.Env.Kind == Answer && m.Env.Re == id && m.From != "" && !m.Mine && !board.Blank(m) && !board.open(board.ByID[id]) {
				return board, m, nil
			}
		}
		if q := board.ByID[id]; q != nil && board.open(q) && board.since(q, b.Me(), t, 1).Words != nil {
			return board, nil, nil
		}
		left := time.Until(end)
		if left <= 0 {
			return nil, nil, ctx.Err()
		}
		b.Wait(ctx, min(left, 5*time.Second))
	}
}

func (b *Baton) reply(ctx context.Context, id, body string, p *Packet, f From) (*Envelope, error) {
	about, err := b.find(ctx, id)
	if err != nil {
		return nil, err
	}
	if about.task == nil && about.msg.From == "" {
		return nil, errors.New("This came from outside Baton. Answer it from your mail app.")
	}
	to, err := b.Hears(ctx, about.Board, id)
	if err != nil {
		return nil, err
	}
	if len(to) == 0 {
		return nil, errors.New("Nobody else has to do with this yet. Say who should hear it, and use tell.")
	}
	here, err := b.stillHere(ctx, to)
	if err != nil {
		return nil, err
	}
	if len(here) == 0 {
		t, err := b.Team(ctx)
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("Not here any more: %s. Nothing was sent. If somebody else should hear it, use tell.", t.names(to))
	}
	to = here
	env := Envelope{Kind: Note, To: to, Re: id, Thread: about.msg.Env.Thread, Project: about.msg.Env.Project, Body: body, Packet: p}
	if about.msg.Env.Kind == Question && slices.Contains(about.msg.Env.To, b.Me()) {
		env.Kind = Answer
	}
	if _, err := b.follow(ctx, about.Board, about.msg, &env); err != nil {
		return nil, err
	}
	return b.send(ctx, env, f)
}

// Hears is who gets what I add to a message or a task.
func (b *Baton) Hears(ctx context.Context, board *Board, id string) ([]string, error) {
	m, t := board.ByID[id], board.Tasks[id]
	if m == nil && t != nil {
		m = t.History[0]
	}
	if m != nil {
		var env Envelope
		if some, err := b.follow(ctx, board, m, &env); some || err != nil {
			return b.notMe(env.To), err
		}
	}
	switch {
	case t != nil:
		return b.notMe(t.involved()), nil
	case m == nil:
		return nil, nil
	case !m.Mine:
		return b.notMe([]string{m.From}), nil
	}
	return b.between(board, id), nil
}

// between is everyone but me that a message is between: who wrote it, who got it
// and who replied to it. Others in the same thread do not count. They may know
// nothing of it: a private question about what someone shared is in the thread of
// that, and so are the questions of everybody else.
func (b *Baton) between(board *Board, id string) []string {
	m := board.ByID[id]
	if m == nil { // a task, which is in one
		return nil
	}
	return b.notMe(slices.Concat([]string{m.From}, m.Env.To, board.replied[id]))
}

func (b *Baton) notMe(users []string) (out []string) {
	for _, u := range users {
		if u != "" && u != b.Me() && !slices.Contains(out, u) {
			out = append(out, u)
		}
	}
	return
}

// everyone is what the user says for all of a project, or of what was one team.
const everyone = "everyone"

// tell says something that needs no answer, so nobody is seen as owing one.
func (b *Baton) tell(ctx context.Context, to []string, group, text, id string, f From) (*Envelope, error) {
	if strings.TrimSpace(text) == "" {
		return nil, errors.New("Say what they should hear.")
	}
	env := Envelope{Kind: Note, Body: text}
	if id != "" {
		about, err := b.find(ctx, id)
		if err != nil {
			return nil, err
		}
		env.Re, env.Thread, env.Project = id, about.msg.Env.Thread, about.msg.Env.Project
	}
	if group != "" {
		board, err := b.Board(ctx)
		if err != nil {
			return nil, err
		}
		// They are looked up first: that also finds someone who joined just now.
		var named []*Member
		all := false
		for _, who := range to {
			if strings.EqualFold(strings.TrimSpace(who), everyone) {
				all = true
				continue
			}
			m, err := b.Person(ctx, who)
			if err != nil {
				return nil, err
			}
			named = append(named, m)
		}
		if err := b.intoGroup(ctx, board, group, &env); err != nil {
			return nil, err
		}
		for _, m := range named {
			if !slices.Contains(env.To, m.User) {
				return nil, fmt.Errorf("%s is not in the conversation about %s. Nothing was sent.", m.Name, group)
			}
			env.Mentions = append(env.Mentions, m.User)
		}
		if all {
			env.Mentions = slices.Clone(env.To)
		}
		return b.send(ctx, env, f)
	}
	for _, who := range to {
		if strings.EqualFold(strings.TrimSpace(who), everyone) {
			board, err := b.Board(ctx)
			if err != nil {
				return nil, err
			}
			if len(to) > 1 || !board.rooms[TeamTalk].Has(b.Me()) {
				return nil, errors.New("Nothing was sent. There is no group with everyone in it. Ask the user whom they mean: name these people, or give a project in group.")
			}
			if err := b.into(ctx, board, TeamTalk, &env); err != nil {
				return nil, err
			}
			// The user named them all, so it is meant for each of them.
			env.Mentions = b.notMe(env.To)
			return b.send(ctx, env, f)
		}
		m, err := b.Person(ctx, who)
		if err != nil {
			return nil, err
		}
		if m.User == b.Me() {
			return nil, fmt.Errorf("%s is you. Nothing was sent.", m.Name)
		}
		env.To = append(env.To, m.User)
	}
	if env.To = b.notMe(env.To); len(env.To) == 0 {
		return nil, errors.New("There is nobody to tell yet.")
	}
	e, err := b.send(ctx, env, f)
	if !jmap.Is(err, Strangers) {
		return e, err
	}
	// They do not all know each other, so nobody hears of the others.
	var ids []string
	for _, u := range env.To {
		one := env
		one.To = []string{u}
		if e, err = b.send(ctx, one, f); err != nil {
			if len(ids) > 0 {
				err = fmt.Errorf("%w Only these got it: %s.", err, strings.Join(env.To[:len(ids)], ", "))
			}
			return nil, err
		}
		ids = append(ids, e.ID)
	}
	all := *e
	all.To, all.ID = env.To, strings.Join(ids, ", ")
	return &all, nil
}

// Strangers is the type of the refusal when a message would show people to each other who do not know each other.
const Strangers = "strangers"

// decline says that I will not take a handoff. It leaves my list, and its sender sees that it needs someone else.
func (b *Baton) decline(ctx context.Context, id, why string, p *Packet, f From) (*Envelope, error) {
	about, err := b.find(ctx, id)
	if err != nil {
		return nil, err
	}
	m := about.msg
	switch {
	case about.task != nil || m.Env.Kind != Handoff:
		return nil, errors.New("Only a handoff can be declined. Nothing was sent.")
	case !slices.Contains(about.waitsFor(m), b.Me()):
		return nil, errors.New("This handoff does not wait for you any more. Nothing was sent.")
	}
	env := Envelope{Kind: Note, Closes: Declined, To: []string{m.From}, Re: id, Thread: m.Env.Thread, Project: m.Env.Project, Body: first(strings.TrimSpace(why), "I cannot take this."), Packet: p}
	if _, err := b.follow(ctx, about.Board, m, &env); err != nil {
		return nil, err
	}
	return b.send(ctx, env, f)
}

// withdraw takes back a question or a handoff that nobody has dealt with yet.
func (b *Baton) withdraw(ctx context.Context, id, why string, f From) (*Envelope, error) {
	about, err := b.find(ctx, id)
	if err != nil {
		return nil, err
	}
	m := about.msg
	switch by := about.taken[id]; {
	case about.task != nil:
		return nil, errors.New("A task is not taken back, but cancelled: update_task with status \"cancelled\".")
	case !m.Mine:
		return nil, errors.New("Only who sent this can take it back.")
	case about.withdrawn[id] != nil:
		return nil, errors.New("You already took this back.")
	case !CanUnsay(m):
		return nil, errors.New("This changed a task, so it cannot be taken back. Write to them instead.")
	case about.answered[id]:
		return nil, errors.New("This was answered already, so nobody is waiting for anything.")
	case by != nil && by.From != b.Me():
		return nil, fmt.Errorf("%s already picked this up on %s. Write to them instead.", by.From, when(by.ReceivedAt))
	}
	if m.Env.Kind == Handoff {
		// Someone may be picking it up at this moment. The hub lets one of the two through.
		if err := NoSecret(why, "the message", b.allow); err != nil {
			return nil, err // before the hub tells others that it was taken back
		}
		if err := b.settle(ctx, id, b.Me(), true); err != nil {
			return nil, err
		}
	}
	return b.send(ctx, takenBack(m, first(strings.TrimSpace(why), "This is no longer needed.")), f)
}

// takenBack goes to everyone who has what it takes back.
func takenBack(m *Msg, why string) Envelope {
	env := Envelope{Kind: Note, Closes: Withdrawn, In: m.Env.In, To: m.Env.To, Cc: m.Env.Cc, Re: m.Env.ID, Thread: m.Env.Thread, Project: m.Env.Project, Body: why}
	if forAll(&m.Env) {
		env.In = Everyone
	}
	return env
}

// settle asks the hub to let only one person through: whoever takes the work, or whoever takes it back.
func (b *Baton) settle(ctx context.Context, id, holder string, back bool) error {
	if b.claims != nil {
		return b.claims(id, holder, back)
	}
	var refused *HubError
	err := b.Hub.Call(ctx, "POST", "/api/claims", map[string]any{"id": id, "holder": holder, "back": back}, nil)
	if errors.As(err, &refused) && refused.Status == 404 {
		return nil // a server from before this existed
	}
	return err
}

func (b *Baton) share(ctx context.Context, project string, people []string, s ShareInfo, p Packet, f From) (*Envelope, error) {
	board, err := b.Board(ctx)
	if err != nil {
		return nil, err
	}
	env := Envelope{Kind: Share, Share: &s, Packet: &p}
	who, err := b.people(ctx, people)
	if err != nil {
		return nil, err
	}
	if err := NoSecret((&env).Render()+"\n"+env.Subject(), "the message", b.allow); err != nil {
		return nil, err // before there is a new project with nothing in it
	}
	if err := b.intoProject(ctx, board, project, who, len(who) > 0, &env); err != nil {
		return nil, err
	}
	f.Code = s.Type == "checkpoint"
	return b.send(ctx, env, f)
}

func (b *Baton) assign(ctx context.Context, project string, people []string, plan []Task, f From) (*Envelope, error) {
	board, err := b.Board(ctx)
	if err != nil {
		return nil, err
	}
	env := Envelope{Kind: Assign}
	who, err := b.people(ctx, people)
	if err != nil {
		return nil, err
	}
	named := len(who) > 0
	tasks, load := slices.Clone(plan), map[string]int{}
	for i := range tasks {
		x := &tasks[i]
		x.ID = NewID("task")
		owner, err := b.Person(ctx, x.Owner)
		if err != nil {
			return nil, err
		}
		x.Owner = owner.User
		who = append(who, x.Owner)
		// Settle named reviewers first, so automatic picks balance around them.
		if x.Reviewer != "" {
			r, err := b.Person(ctx, x.Reviewer)
			if err != nil {
				return nil, err
			}
			if x.Reviewer = r.User; r.User == x.Owner {
				return nil, fmt.Errorf("%q: %s cannot review their own work. Pick someone else, or leave the reviewer out. Nothing was sent.", x.Title, x.Owner)
			}
			who = append(who, x.Reviewer)
			load[r.User]++
		}
	}
	for i := range tasks {
		x := &tasks[i]
		after := x.DependsOn
		x.DependsOn = nil
		for _, d := range after {
			// Tasks made in the same call have no id yet, so they are named by title.
			j := slices.IndexFunc(plan, func(p Task) bool { return p.Title == d })
			if j == i || (j < 0 && board.Tasks[d] == nil) {
				return nil, fmt.Errorf("%q depends on %q, which is not another task here. Use an exact title or a task id. Nothing was sent.", x.Title, d)
			}
			if j >= 0 {
				d = tasks[j].ID
			}
			x.DependsOn = append(x.DependsOn, d)
		}
	}
	if circle := findCircle(tasks); circle != "" {
		return nil, fmt.Errorf("These tasks wait for each other, so none could ever start: %s. Nothing was sent.", circle)
	}
	env.Tasks = tasks
	if err := NoSecret(env.Render(), "the message", b.allow); err != nil {
		return nil, err // before there is a new project with nothing in it
	}
	if err := b.intoProject(ctx, board, project, who, named, &env); err != nil {
		return nil, err
	}
	t, err := b.Team(ctx)
	if err != nil {
		return nil, err
	}
	inside := slices.DeleteFunc(each(t.Members, func(m Member) string { return m.User }), func(u string) bool { return u != b.Me() && !slices.Contains(env.To, u) })
	for i := range tasks {
		if x := &tasks[i]; x.Reviewer == "" {
			x.Reviewer = pickReviewer(x.Owner, inside, load)
		}
	}
	return b.send(ctx, env, f)
}

// findCircle names tasks that wait for each other, or returns "".
func findCircle(tasks []Task) string {
	byID, fine := map[string]Task{}, map[string]bool{}
	for _, t := range tasks {
		byID[t.ID] = t
	}
	var walk func(t Task, path []string) string
	walk = func(t Task, path []string) string {
		if at := slices.Index(path, t.Title); at >= 0 {
			return strings.Join(append(path[at:], t.Title), " → ")
		}
		for _, id := range t.DependsOn {
			if d, ok := byID[id]; ok && !fine[id] {
				if s := walk(d, append(slices.Clone(path), t.Title)); s != "" {
					return s
				}
			}
		}
		fine[t.ID] = true
		return ""
	}
	for _, t := range tasks {
		if s := walk(t, nil); s != "" {
			return s
		}
	}
	return ""
}

func (b *Baton) updateTask(ctx context.Context, id, status, summary string, f From) (*Board, error) {
	about, err := b.find(ctx, id)
	if err != nil {
		return nil, err
	}
	t := about.task
	if t == nil {
		return nil, fmt.Errorf("%s is not a task.", id)
	}
	if t.Owner != b.Me() && !(status == "cancelled" && t.AssignedBy == b.Me()) {
		return nil, fmt.Errorf("%s belongs to %s. To take it over, use pick_up.", t.Title, t.Owner)
	}
	if !t.IsOpen() {
		return nil, fmt.Errorf("%s is already %s.", t.Title, t.State)
	}
	f.Code = status == "ready_for_review" || status == "done"
	say := Envelope{Kind: TaskUpdate, To: b.notMe(t.involved()), Re: id, Thread: about.msg.Env.Thread, Project: about.msg.Env.Project, Status: status, Body: summary}
	if _, err := b.follow(ctx, about.Board, about.msg, &say); err != nil {
		return nil, err
	}
	env, err := b.send(ctx, say, f)
	if err != nil {
		return nil, err
	}
	return b.after(ctx, env)
}

func (b *Baton) review(ctx context.Context, id, verdict, body string, f From) (*Board, error) {
	about, err := b.find(ctx, id)
	if err != nil {
		return nil, err
	}
	t := about.task
	if t != nil && verdict != "comment" {
		if t.Reviewer != b.Me() {
			return nil, fmt.Errorf("%s is reviewed by %s. Use verdict \"comment\" to add your view.", t.Title, first(t.Reviewer, "nobody"))
		}
		if t.State != InReview {
			return nil, fmt.Errorf("%s is not ready for review: it is %s.", t.Title, Words(string(t.State)))
		}
	}
	if t == nil && about.msg.Mine && verdict != "comment" {
		return nil, errors.New("That is your own work. Somebody else has to review it.")
	}
	to := b.between(about.Board, id)
	if t != nil {
		to = b.notMe(t.involved())
	}
	say := Envelope{Kind: Review, To: to, Re: id, Thread: about.msg.Env.Thread, Project: about.msg.Env.Project, Verdict: verdict, Body: body}
	if _, err := b.follow(ctx, about.Board, about.msg, &say); err != nil {
		return nil, err
	}
	env, err := b.send(ctx, say, f)
	if err != nil {
		return nil, err
	}
	return b.after(ctx, env)
}

// claim takes over a task, a checkpoint or a handoff. A task only from whoever the user thinks has it.
func (b *Baton) claim(ctx context.Context, id, from, plan string, f From) (*Board, []string, error) {
	about, err := b.find(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	t, m := about.task, about.msg
	holder := m.From
	switch by := about.taken[id]; {
	case t != nil && !t.IsOpen():
		return nil, nil, fmt.Errorf("%s is already %s.", t.Title, t.State)
	case t != nil && t.Owner == b.Me():
		return nil, nil, fmt.Errorf("%s is already yours.", t.Title)
	case t != nil && t.Owner != from:
		// Someone may have been a moment faster. Taking it from them would tell both that it is theirs.
		return nil, nil, fmt.Errorf("%s is with %s now, not with %s. Nothing was claimed. Ask them before you start on it too. If the user wants to take it over from %s, name %s as the person.", t.Title, t.Owner, from, t.Owner, t.Owner)
	case t != nil:
		holder = t.Owner
	case by != nil && by.From == b.Me():
		return nil, nil, errors.New("You already picked this up.")
	case by != nil:
		return nil, nil, fmt.Errorf("%s already picked this up on %s. Ask them before you start on it too.", by.From, when(by.ReceivedAt))
	case m.Mine:
		return nil, nil, errors.New("That is your own message. Carry on with it, there is nothing to pick up.")
	case about.withdrawn[id] != nil:
		return nil, nil, fmt.Errorf("%s took this back on %s, so there is nothing to pick up.", m.From, when(about.withdrawn[id].ReceivedAt))
	}
	if err := NoSecret(plan, "the message", b.allow); err != nil {
		return nil, nil, err // before the hub tells others that it is taken
	}
	// Two people may do this at the same moment.
	if err := b.settle(ctx, id, holder, false); err != nil {
		return nil, nil, err
	}
	to := b.between(about.Board, id)
	if t != nil {
		to = b.notMe(t.involved())
	}
	say := Envelope{Kind: Claim, To: to, Re: id, Thread: m.Env.Thread, Project: m.Env.Project, Body: plan}
	if _, err := b.follow(ctx, about.Board, m, &say); err != nil {
		return nil, nil, err
	}
	if len(say.To) == 0 {
		say.To = []string{b.Me()} // whoever handed it over left, and only the user has to know
	}
	env, err := b.send(ctx, say, f)
	if err != nil {
		return nil, nil, err
	}
	board, err := b.after(ctx, env)
	return board, env.To, err
}

// after is the board once it includes a message just sent.
func (b *Baton) after(ctx context.Context, env *Envelope) (*Board, error) {
	for i := 0; ; i++ {
		board, err := b.Board(ctx)
		if err != nil {
			return nil, fmt.Errorf("This went out as %s, so do not send it again. What changed cannot be shown: %w", env.ID, err)
		}
		// The order in a project is that of the Baton server, which is the same for everyone.
		if board.past[env.ID] || RoomOf(env) == "" && board.ByID[env.ID] != nil || i > 20 {
			return board, nil
		}
		time.Sleep(50 * time.Millisecond)
	}
}
func (b *Mailbox) has(id string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, m := range b.msgs {
		if m.Env.ID == id {
			return true
		}
	}
	return false
}

var leadingDots = regexp.MustCompile(`^\.+`)

// saveFiles puts a message's files outside the project, never over an existing file.
func (b *Baton) saveFiles(ctx context.Context, m *Msg) ([]string, error) {
	if len(m.Files) == 0 {
		return nil, nil
	}
	dir := Home("files", m.Env.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	var out []string
	for _, f := range m.Files {
		// The sender chose the name: keep it inside the folder and off dotfiles.
		safe := []rune(leadingDots.ReplaceAllString(strings.Map(func(r rune) rune {
			if unicode.IsControl(r) || strings.ContainsRune(`/\:*?"<>|`, r) {
				return '_'
			}
			return r
		}, f.Name), ""))
		name := string(safe[max(0, len(safe)-150):])
		if name == "" {
			name = "file"
		}
		ext := filepath.Ext(name)
		path := filepath.Join(dir, name)
		for n := 2; slices.Contains(out, path); n++ {
			path = filepath.Join(dir, fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(name, ext), n, ext))
		}
		out = append(out, path)
		if exists(path) {
			continue
		}
		data, err := b.File(ctx, m, f)
		if err != nil {
			return nil, err
		}
		if err := writePrivate(path, data); err != nil {
			return nil, err
		}
	}
	return out, nil
}
