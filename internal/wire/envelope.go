// Package wire is the message format. Every message is one email with two
// bodies: Markdown a person can read in any mail app, and the same content as
// data for agents.
package wire

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

const (
	DataType = "text/x-baton"
	DataName = "baton.json"

	maxText = 100_000
	maxLine = 2_000
	maxList = 100
	// More ways to go on than this are no help to someone on a phone.
	MaxOptions = 3
)

type Kind string

const (
	Handoff    Kind = "handoff"
	Question   Kind = "question"
	Answer     Kind = "answer"
	Share      Kind = "share"
	Assign     Kind = "assign"
	TaskUpdate Kind = "task_update"
	Review     Kind = "review"
	Claim      Kind = "claim"
	Note       Kind = "note"
)

var prefix = map[Kind]string{
	Handoff: "h", Question: "q", Answer: "a", Share: "s", Assign: "g", TaskUpdate: "u", Review: "r", Claim: "c", Note: "n", "task": "t",
}

var (
	ShareTypes   = []string{"research", "design", "checkpoint", "note"}
	TaskStatuses = []string{"in_progress", "blocked", "ready_for_review", "done", "cancelled"}
	Verdicts     = []string{"approve", "request_changes", "comment"}
)

// What a note can close. It stays a note, so versions that do not know these still show what it says.
const (
	Declined  = "declined"  // whoever was handed the work will not take it
	Withdrawn = "withdrawn" // its sender no longer needs the question or handoff
	Nothing   = "nothing"   // somebody spoke about a handoff, and it goes on waiting
)

type Evidence struct {
	Claim  string `json:"claim" jsonschema:"What this shows. Say so if it was not checked."`
	Source string `json:"source,omitempty" jsonschema:"Where to check it: file:line, URL, command and its output, commit."`
}
type Decision struct {
	Decision string `json:"decision"`
	Why      string `json:"why,omitempty" jsonschema:"The reason, and what was rejected."`
}
type Stop struct {
	Stop  string `json:"stop" jsonschema:"What must not be done, in the exact words it was given."`
	Until string `json:"until,omitempty" jsonschema:"What has to happen first, and who decides."`
}
type Tried struct {
	What   string `json:"what"`
	Result string `json:"result,omitempty" jsonschema:"What happened, and why it was dropped."`
}

// Packet is the content that must survive a handoff.
type Packet struct {
	Title         string     `json:"title,omitempty"`
	Intent        string     `json:"intent,omitempty"`
	Context       string     `json:"context,omitempty"`
	DoneWhen      string     `json:"done_when,omitempty"`
	NeededBy      string     `json:"needed_by,omitempty"`
	Stops         []Stop     `json:"stops,omitempty"`
	Decisions     []Decision `json:"decisions,omitempty"`
	Evidence      []Evidence `json:"evidence,omitempty"`
	Tried         []Tried    `json:"tried,omitempty"`
	OpenQuestions []string   `json:"open_questions,omitempty"`
	NextSteps     []string   `json:"next_steps,omitempty"`
}

type Task struct {
	ID         string   `json:"id"`
	Title      string   `json:"title"`
	Detail     string   `json:"detail,omitempty"`
	Acceptance string   `json:"acceptance,omitempty"`
	Owner      string   `json:"owner"`
	Reviewer   string   `json:"reviewer,omitempty"`
	DependsOn  []string `json:"depends_on,omitempty"`
}

// Origin says which session wrote a message. Only the sender's own computer can resolve Ref.
type Origin struct {
	Ref    string `json:"ref"`
	Client string `json:"client"`
	Device string `json:"device"`
}

type ShareInfo struct {
	Type  string `json:"type"`
	Final bool   `json:"final,omitempty"`
}

// Repo is the state of the sender's code when the message was written, read by the program and not by the model.
type Repo struct {
	Remote   string `json:"remote,omitempty"`
	Branch   string `json:"branch,omitempty"`
	Commit   string `json:"commit,omitempty"`
	Subject  string `json:"subject,omitempty"`
	Changed  int    `json:"changed,omitempty"`  // files not committed
	Unpushed int    `json:"unpushed,omitempty"` // commits nobody else has; -1: the whole branch
}

// Opening is a new conversation: what people call it, and who is in it besides the
// sender. The project's name in other messages is only its Slug. Nobody in it means the whole team.
type Opening struct {
	Name   string   `json:"name"`
	People []string `json:"people,omitempty"`
}

// See Envelope.In.
const (
	Everyone = "everyone"
	OwnAI    = "ai"
)

// Audience is everyone who has this message, its sender included.
func (e *Envelope) Audience() []string {
	all := slices.Concat([]string{e.From}, e.To, e.Cc)
	slices.Sort(all)
	return slices.Compact(all)
}

type Envelope struct {
	V    int    `json:"v"`
	ID   string `json:"id"`
	Kind Kind   `json:"kind"`
	At   string `json:"at"`
	// The username as the sender claims it. Trust Msg.From instead, which the server recorded.
	From    string     `json:"from"`
	To      []string   `json:"to"`
	Thread  string     `json:"thread"`
	Re      string     `json:"re,omitempty"`
	Project string     `json:"project,omitempty"`
	Origin  *Origin    `json:"origin,omitempty"`
	Packet  *Packet    `json:"packet,omitempty"`
	Body    string     `json:"body,omitempty"`
	Wants   string     `json:"wants,omitempty"` // question: "handoff" asks for a full one, not a sentence
	Share   *ShareInfo `json:"share,omitempty"`
	Tasks   []Task     `json:"tasks,omitempty"`
	Status  string     `json:"status,omitempty"`
	Verdict string     `json:"verdict,omitempty"`
	Closes  string     `json:"closes,omitempty"` // what this does to Re, see Declined
	Repo    *Repo      `json:"repo,omitempty"`

	// Where this was said, when it is not just between From and To: Everyone, in a
	// project's conversation; OwnAI, between a person and their own AI; or the id of
	// a conversation that somebody opened with Opens.
	In string `json:"in,omitempty"`
	// Who else it was sent to. They read along, and nobody waits for them.
	Cc []string `json:"cc,omitempty"`
	// Whom it calls by name. They hear of it.
	Mentions []string `json:"mentions,omitempty"`
	// The writer chose to show what Re says above this.
	Quote bool `json:"quote,omitempty"`
	// On a claim: the person pressed a button, and their AI is to start with it by itself.
	Begins bool `json:"begins,omitempty"`
	// An AI that cannot go on by itself: the ways to go on, for its person to choose.
	Options []string `json:"options,omitempty"`
	// Which piece of work an AI writes about. While Step is true the work goes on, and
	// what it says next takes the place of this.
	Job  string `json:"job,omitempty"`
	Step bool   `json:"step,omitempty"`
	// This opens a conversation.
	Opens *Opening `json:"opens,omitempty"`

	// The messages this work came with, oldest first and word for word. Agents that
	// retell work leave things out, and what must not be done goes first.
	Passed []Envelope `json:"passed,omitempty"`
	// Only on the way, see Encode.
	Own *string `json:"own,omitempty"`
}

type File struct {
	Name   string `json:"name"`
	Type   string `json:"type"`
	Size   int    `json:"size"`
	BlobID string `json:"blobId"`
}

// Msg is one message as a mailbox holds it.
type Msg struct {
	EID string   `json:"eid"`
	Env Envelope `json:"env"`
	// The verified sender: a teammate's username, or empty when it is not a teammate.
	From string `json:"from"`
	// The address the server recorded, for senders who are not teammates.
	Address string `json:"address"`
	Mine    bool   `json:"mine"`
	Seen    bool   `json:"seen"`
	// Dealt with, without telling anyone.
	Done bool `json:"done,omitempty"`
	// Read by this person's AI, and perhaps not by them.
	Heard      bool   `json:"heard,omitempty"`
	Begun      bool   `json:"begun,omitempty"` // an AI was started with it
	ReceivedAt string `json:"receivedAt"`
	// When it was written, if it arrived later than that.
	SentAt string `json:"sentAt,omitempty"`
	Files  []File `json:"files"`
	// From the team's shared record, not from this person's own mailbox.
	Shared bool `json:"shared,omitempty"`
}

const alphabet = "abcdefghjkmnpqrstuvwxyz23456789"

func NewID(k Kind) string {
	// 31 symbols: reject the bytes that would make some letters likelier.
	out := make([]byte, 0, 8)
	for buf := make([]byte, 12); len(out) < 8; {
		_, _ = rand.Read(buf)
		for _, b := range buf {
			if b < 248 && len(out) < 8 {
				out = append(out, alphabet[b%31])
			}
		}
	}
	return prefix[k] + "-" + string(out)
}

// Slug makes one name for a project however people write it.
func Slug(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range norm.NFKC.String(strings.ToLower(strings.TrimSpace(name))) {
		if !unicode.IsLetter(r) && !unicode.IsNumber(r) {
			dash = b.Len() > 0
			continue
		}
		if dash {
			b.WriteByte('-')
			dash = false
		}
		b.WriteRune(r)
	}
	return strings.TrimRight(Cut(b.String(), 80), "-") // so that it is its own slug
}

// Cut shortens to n characters.
func Cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	i := 0
	for at := range s {
		if i == n {
			return s[:at]
		}
		i++
	}
	return s
}

// Join puts the parts that are not empty together.
func Join(sep string, parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), sep)
}

func section[T any](title string, items []T, line func(T) string) string {
	if len(items) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("## " + title)
	for _, x := range items {
		b.WriteString("\n" + line(x))
	}
	return b.String()
}
func with(first, label, second string) string {
	if second == "" {
		return "- " + first
	}
	return "- " + first + "\n  " + label + ": " + second
}
func head(title, text string) string {
	if text == "" {
		return ""
	}
	return "## " + title + "\n" + text
}
func same(s string) string { return "- " + s }

// Render puts what stops the reader first: that is what shortened handoffs lose.
func (p *Packet) Render() string {
	return Join("\n\n",
		section("Stop: do not do this", p.Stops, func(s Stop) string { return with(s.Stop, "Until", s.Until) }),
		head("Intent", p.Intent),
		head("Done when", p.DoneWhen),
		head("Needed by", p.NeededBy),
		head("Context", p.Context),
		section("Decisions", p.Decisions, func(d Decision) string { return with(d.Decision, "Why", d.Why) }),
		section("Evidence", p.Evidence, func(e Evidence) string { return with(e.Claim, "Source", e.Source) }),
		section("Already tried", p.Tried, func(t Tried) string { return with(t.What, "Result", t.Result) }),
		section("Open questions", p.OpenQuestions, same),
		section("Next steps", p.NextSteps, same),
	)
}

func count(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

// Missing says what a teammate cannot get from the shared repository, or nothing.
func (r *Repo) Missing() string {
	var m []string
	if r.Changed > 0 {
		m = append(m, count(r.Changed, "changed file")+" not committed")
	}
	if r.Unpushed > 0 {
		m = append(m, count(r.Unpushed, "commit")+" not pushed")
	}
	if r.Unpushed < 0 {
		m = append(m, "a branch that was never pushed")
	}
	return strings.Join(m, " and ")
}

func (r *Repo) Render() string {
	where := Join(", ", r.Remote, prefixed("branch ", r.Branch), Join(" ", prefixed("commit ", r.Commit), quoted(r.Subject)))
	if m := r.Missing(); m != "" {
		where += "\nOnly on the sender's computer: " + m + "."
	}
	return "## Code when this was sent\n" + where
}
func prefixed(p, s string) string {
	if s == "" {
		return ""
	}
	return p + s
}
func quoted(s string) string {
	if s == "" {
		return ""
	}
	return "(" + s + ")"
}

func (t Task) Render() string {
	in := func(s string) string { return strings.ReplaceAll(s, "\n", "\n  ") }
	reviewer := t.Reviewer
	if reviewer == "" {
		reviewer = "none"
	}
	line := fmt.Sprintf("  Owner: %s. Reviewer: %s.", t.Owner, reviewer)
	if len(t.DependsOn) > 0 {
		line += " After: " + strings.Join(t.DependsOn, ", ") + "."
	}
	return Join("\n", fmt.Sprintf("- **%s** (%s)", t.Title, t.ID), line, prefixed("  ", in(t.Detail)), prefixed("  Done when: ", in(t.Acceptance)))
}

func Words(s string) string { return strings.ReplaceAll(s, "_", " ") }

// Render is the readable form, used both as the email body and as what an agent reads.
func (e *Envelope) Render() string {
	var packet, repo string
	if e.Packet != nil {
		packet = e.Packet.Render()
	}
	if e.Repo != nil {
		repo = e.Repo.Render()
	}
	stops, before := e.renderPassed()
	return Join("\n\n", prefixed("Status: ", Words(e.Status)), prefixed("Verdict: ", Words(e.Verdict)), e.Body, stops, packet, section("Tasks", e.Tasks, Task.Render), repo, before)
}

// renderPassed gives the limits that came with the work, which belong at the top, and the rest.
func (e *Envelope) renderPassed() (stops, before string) {
	if len(e.Passed) == 0 {
		return
	}
	var lines []string
	parts := []string{"# Where this work came from\nWord for word, oldest first, as " + e.From + " received it. What is above is newer."}
	for _, p := range e.Passed {
		title := ""
		if p.Packet != nil {
			for _, s := range p.Packet.Stops {
				lines = append(lines, with(strings.Join(strings.Fields(s.Stop), " ")+" (said by "+p.From+")", "Until", strings.Join(strings.Fields(s.Until), " ")))
			}
			rest := *p.Packet
			rest.Stops = nil // they are at the top
			p.Packet, title = &rest, rest.Title
		}
		if title != "" {
			title = "**" + title + "**"
		}
		// Quoted, so that nothing in it can pass for a message from someone else.
		text := "> " + strings.ReplaceAll(Join("\n\n", title, p.Render()), "\n", "\n> ")
		parts = append(parts, fmt.Sprintf("### %s from %s, %.10s (%s)\n%s", upperFirst(Words(string(p.Kind))), p.From, p.At, p.ID, text))
	}
	if lines != nil {
		stops = "## Stop: these came with the work and still hold\nOnly who said it can lift one. If that happened, it says so below.\n" + strings.Join(lines, "\n")
	}
	return stops, strings.Join(parts, "\n\n")
}

func upperFirst(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(r)) + s[n:]
}

func (e *Envelope) Subject() string {
	var about string
	if e.Packet != nil {
		about = e.Packet.Title
	}
	if about == "" {
		first, _, _ := strings.Cut(e.Body, "\n")
		about = Cut(first, 100)
	}
	label := map[Kind]string{
		Handoff: "Handoff", Question: "Question", Answer: "Answer", Claim: "Picked up", Note: "Note",
		Assign: fmt.Sprintf("%d task(s) assigned", len(e.Tasks)), TaskUpdate: "Task " + Words(e.Status), Review: "Review: " + Words(e.Verdict),
	}[e.Kind]
	switch {
	case e.Kind == Note && e.Closes == Declined:
		label = "Will not take it"
	case e.Kind == Note && e.Closes == Withdrawn:
		label = "Taken back"
	case e.Kind == Question && e.Wants == "handoff":
		label = "Handoff requested"
	case e.Kind == Share && e.Share == nil:
		label = "Shared"
	case e.Kind == Share && e.Share.Type == "design" && e.Share.Final:
		label = "Final design"
	case e.Kind == Share && e.Share.Type == "design":
		label = "Design proposal"
	case e.Kind == Share:
		label = upperFirst(e.Share.Type)
	}
	s := label
	if e.Project != "" {
		s = "[" + e.Project + "] " + s
	}
	if about != "" {
		s += ": " + about
	}
	return Cut(strings.Join(strings.FieldsFunc(s, func(r rune) bool { return r == '\r' || r == '\n' }), " "), 250)
}

var IDFormat = regexp.MustCompile(`^[a-z]{1,2}-[a-z0-9]{6,16}$`)

// Username is how the people on a team are called in messages.
var Username = regexp.MustCompile(`^[a-z][a-z0-9._-]{0,30}$`)

// Encode writes a message's data. The first version of Baton ignores what it does
// not know, and somebody on the team may still have it. So that no limit gets
// lost there, its body also says those things, and Own is what the body really is.
func Encode(e *Envelope) ([]byte, error) {
	unknown := Envelope{From: e.From, Repo: e.Repo, Passed: e.Passed}
	if p := e.Packet; p != nil {
		unknown.Packet = &Packet{Stops: p.Stops, DoneWhen: p.DoneWhen, NeededBy: p.NeededBy, Tried: p.Tried}
	}
	c := *e
	if text := unknown.Render(); text != "" {
		c.Own, c.Body = &e.Body, Cut(Join("\n\n", e.Body, text), maxText)
	}
	return json.Marshal(c)
}

// Parse reads a message's data, or nil when it is not one of ours. It comes from another person, so everything is checked.
func Parse(data []byte) *Envelope {
	var e Envelope
	if json.Unmarshal(data, &e) != nil || !e.sound() || len(e.Passed) > maxList {
		return nil
	}
	if e.Own != nil {
		e.Body, e.Own = *e.Own, nil
	}
	for i := range e.Passed {
		p := &e.Passed[i]
		if p.Passed, p.Own = nil, nil; !p.sound() {
			return nil
		}
	}
	if Check(&e) != nil {
		return nil
	}
	return &e
}

// sound is true when all that Baton reads as more than text has the form it should.
// Names and ids are shown outside the part that is marked as a teammate's words.
func (e *Envelope) sound() bool {
	one := func(s string, of []string) bool { return s == "" || slices.Contains(of, s) }
	names := slices.Concat(e.To, e.Cc, e.Mentions, []string{e.From})
	ids := []string{e.ID, e.Thread}
	if e.In != "" && e.In != Everyone && e.In != OwnAI {
		ids = append(ids, e.In)
	}
	if e.Opens != nil {
		names = append(names, e.Opens.People...)
	}
	if e.Re != "" {
		ids = append(ids, e.Re)
	}
	for _, t := range e.Tasks {
		names, ids = append(names, t.Owner), append(ids, t.ID)
		if t.Reviewer != "" {
			names = append(names, t.Reviewer)
		}
	}
	_, err := time.Parse(time.RFC3339, e.At)
	e.Project = Slug(e.Project)
	return err == nil && e.V == 1 && prefix[e.Kind] != "" && e.Kind != "task" && e.To != nil &&
		!slices.ContainsFunc(names, func(s string) bool { return !Username.MatchString(s) }) &&
		!slices.ContainsFunc(ids, func(s string) bool { return !IDFormat.MatchString(s) }) &&
		one(e.Status, TaskStatuses) && one(e.Verdict, Verdicts) && one(e.Wants, []string{"answer", "handoff"}) &&
		(e.Kind != Share || e.Share != nil) && (e.Share == nil || slices.Contains(ShareTypes, e.Share.Type))
}

// Check applies the size limits, to what comes in and to what goes out.
func Check(e *Envelope) error {
	long := func(what, s string, max int) error {
		if len(s) > max && utf8.RuneCountInString(s) > max {
			return fmt.Errorf("%s is longer than %d characters. Attach it as a file", what, max)
		}
		return nil
	}
	errs := []error{long("The text", e.Body, maxText), long("The name of the work", e.Job, 100)}
	if len(e.Options) > MaxOptions {
		errs = append(errs, fmt.Errorf("there are more than %d ways to choose from", MaxOptions))
	}
	for _, o := range e.Options {
		errs = append(errs, long("A way to go on", o, 60))
	}
	if e.Opens != nil {
		errs = append(errs, long("The name", e.Opens.Name, 80))
	}
	for i := range e.Passed {
		errs = append(errs, Check(&e.Passed[i]))
	}
	if p := e.Packet; p != nil {
		errs = append(errs, long("title", p.Title, 200), long("intent", p.Intent, maxText), long("context", p.Context, maxText), long("done_when", p.DoneWhen, maxText), long("needed_by", p.NeededBy, maxLine))
		if max(len(p.Stops), len(p.Decisions), len(p.Evidence), len(p.Tried), len(p.OpenQuestions), len(p.NextSteps)) > maxList {
			errs = append(errs, fmt.Errorf("a list has more than %d entries. Attach a file", maxList))
		}
		for _, x := range p.Stops {
			errs = append(errs, long("A stop", x.Stop, maxLine), long("until", x.Until, maxLine))
		}
		for _, x := range p.Decisions {
			errs = append(errs, long("A decision", x.Decision, maxLine), long("why", x.Why, maxLine))
		}
		for _, x := range p.Evidence {
			errs = append(errs, long("A claim", x.Claim, maxLine), long("source", x.Source, maxLine))
		}
		for _, x := range p.Tried {
			errs = append(errs, long("what", x.What, maxLine), long("result", x.Result, maxLine))
		}
		for _, x := range slices.Concat(p.OpenQuestions, p.NextSteps) {
			errs = append(errs, long("An entry", x, maxLine))
		}
	}
	for _, t := range e.Tasks {
		errs = append(errs, long("A task title", t.Title, maxLine), long("detail", t.Detail, maxText), long("acceptance", t.Acceptance, maxText))
	}
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// When is when it was written, by the clock of the mail server. It is the same on every copy.
func (m *Msg) When() string {
	if m.SentAt != "" {
		return m.SentAt
	}
	return m.ReceivedAt
}

// Place is where a message is in time. Whoever has it works out the same, so one
// person's place can be compared with another's.
func (m *Msg) Place() string { return m.When() + " " + m.Env.At + " " + m.Env.ID }

func (m *Msg) Time() time.Time {
	at, _ := time.Parse(time.RFC3339, m.When())
	return at
}

// Hidden is what is known about a conversation and not said in it.
func (m *Msg) Hidden() bool { return m.Env.Opens != nil || m.Env.Closes == Withdrawn }
