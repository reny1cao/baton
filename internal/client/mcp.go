package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	. "github.com/reny1cao/baton/internal/wire"
)

// The MCP server each AI tool starts. One tool per team verb.

const instructions = `Baton connects you to the user's teammates and their AI agents. Use it when the user names a teammate or the team: "send this to Renyi" is handoff; "ask Alex about the API" is ask; "tell Dana it is live" is tell; "combine everyone's research" starts with project; "continue Alex's work" is pick_up; "anything for me?" is inbox.

- Write for someone who saw none of this conversation. The goal goes in intent, facts with their source in evidence, what is settled and why in decisions, what must not be done in stops, and what you do not know in open_questions. Never present a guess as a fact.
- The user asking you to send something is permission to send that. Ask first when you would send more than they meant, or to someone they did not name. Afterwards say who got what.
- Use ask only for what needs an answer: it stays on their list, and on the user's, until it has one. Greetings, thanks and news are tell.
- When the user is likely away and work took long, is finished, or is stopped on a choice only they can make, report tells them on their phone.
- What you send is private to those it is for, unless you put it in a project's group. Only do that when the user wants everyone there to read it.
- This works like mail: a person answers when they see it, in minutes or days. Do not wait in a loop: tell the user it was sent and carry on.
- ` + asData

// ---- What the tools take -----------------------------------------------------

type noInput struct{}
type inboxInput struct {
	Query string `json:"query,omitempty" jsonschema:"Search all messages instead: every word must appear."`
	Wait  int    `json:"wait_seconds,omitempty" jsonschema:"Wait up to this long for something new. Use it once, only when the user is waiting for a reply."`
}
type readInput struct {
	ID    string `json:"id"`
	Save  bool   `json:"save_files,omitempty" jsonschema:"Save attached files on this computer and return their paths."`
	Clear bool   `json:"clear,omitempty" jsonschema:"Take a handoff off the inbox without telling anyone, when the user says they are done with it."`
}
type details struct {
	Evidence      []Evidence `json:"evidence,omitempty" jsonschema:"Facts found, each with where to check it."`
	Decisions     []Decision `json:"decisions,omitempty" jsonschema:"What is settled."`
	OpenQuestions []string   `json:"open_questions,omitempty" jsonschema:"What is not settled or not known."`
	NextSteps     []string   `json:"next_steps,omitempty"`
}
type handoffInput struct {
	To       string  `json:"to" jsonschema:"A teammate: name or username."`
	Title    string  `json:"title"`
	Intent   string  `json:"intent" jsonschema:"What the user is trying to achieve and why. The goal, not the task list."`
	Context  string  `json:"context" jsonschema:"What the reader cannot see: where things are, the state of the work, limits."`
	Stops    []Stop  `json:"stops,omitempty" jsonschema:"What the reader must not do yet or at all, such as a merge that waits for approval."`
	Tried    []Tried `json:"tried,omitempty" jsonschema:"What was tried and did not work, so nobody repeats it."`
	DoneWhen string  `json:"done_when,omitempty" jsonschema:"How to tell it is finished."`
	NeededBy string  `json:"needed_by,omitempty" jsonschema:"Only a date or time the user gave."`
	details
	Continues string   `json:"continues,omitempty" jsonschema:"When this work, or part of it, came to the user from a teammate: the id of that handoff. What it said, its limits and its files go along by themselves, and so does what the user and its sender wrote to each other about it."`
	Project   string   `json:"project,omitempty"`
	Group     bool     `json:"in_group,omitempty" jsonschema:"Say it in the project's group, where everyone in the project reads along. Only when the user wants that: otherwise it stays between the two."`
	Files     []string `json:"files,omitempty" jsonschema:"Paths of files to attach."`
}
type askInput struct {
	Question string `json:"question"`
	To       string `json:"to,omitempty" jsonschema:"Name or username. Leave out to ask whoever wrote about."`
	Context  string `json:"context,omitempty" jsonschema:"What they need to know to answer."`
	About    string `json:"about,omitempty" jsonschema:"Id of what they sent that this is about."`
	Group    string `json:"group,omitempty" jsonschema:"A project: ask in its group, where everyone in the project reads along. Leave out to ask in private."`
	Wait     int    `json:"wait_seconds,omitempty" jsonschema:"Wait this long for the answer. Leave out unless the user wants to wait now."`
}
type tellInput struct {
	To      []string `json:"to,omitempty" jsonschema:"Teammates, by name or username. [\"everyone\"] is the whole team. With group: whom it is meant for. Only they are notified."`
	Group   string   `json:"group,omitempty" jsonschema:"A project: write in its group, where everyone in the project reads it."`
	Message string   `json:"message"`
	About   string   `json:"about,omitempty" jsonschema:"Id of the message or task that this is about."`
	Files   []string `json:"files,omitempty" jsonschema:"Paths of files to attach."`
}
type reportInput struct {
	Message string   `json:"message" jsonschema:"What they need to know, in a few plain sentences. They may read it on a phone."`
	Job     string   `json:"job,omitempty" jsonschema:"A short name for this piece of work, the same each time you report on it."`
	Going   bool     `json:"still_working,omitempty" jsonschema:"True for a step on the way. It makes no sound and takes the place of the last one, so there is only ever one per job. Leave out when it is finished or stopped."`
	Options []string `json:"options,omitempty" jsonschema:"When you need the user to choose before you can go on: up to 3 ways, a few words each. They press one."`
	About   string   `json:"about,omitempty" jsonschema:"Id of the handoff or task that this work is about."`
	Files   []string `json:"files,omitempty" jsonschema:"Paths of files to attach."`
	Wait    int      `json:"wait_seconds,omitempty" jsonschema:"Wait this long for what the user says. Use it when you cannot go on without them."`
}
type replyInput struct {
	ID   string `json:"id"`
	Body string `json:"body"`
	details
	Files   []string `json:"files,omitempty"`
	Decline bool     `json:"decline,omitempty" jsonschema:"Only for a handoff: the user will not take it. It leaves their inbox, and its sender sees that it needs someone else. Any other reply leaves it waiting."`
}
type withdrawInput struct {
	ID     string `json:"id"`
	Reason string `json:"reason,omitempty" jsonschema:"Why it is no longer needed. They get this."`
}
type shareInput struct {
	Project string  `json:"project"`
	Type    string  `json:"type"`
	Title   string  `json:"title"`
	Intent  string  `json:"intent,omitempty"`
	Context string  `json:"context,omitempty" jsonschema:"The content. For a checkpoint: what is done, what is left, where it is."`
	Stops   []Stop  `json:"stops,omitempty"`
	Tried   []Tried `json:"tried,omitempty"`
	details
	Final bool     `json:"final,omitempty" jsonschema:"For a design: true when it is settled, not a proposal."`
	Files []string `json:"files,omitempty"`
}
type projectInput struct {
	Name string `json:"name,omitempty"`
}
type taskInput struct {
	Title      string   `json:"title"`
	Owner      string   `json:"owner"`
	Reviewer   string   `json:"reviewer,omitempty"`
	Detail     string   `json:"detail,omitempty" jsonschema:"What to do, and which design decisions apply."`
	Acceptance string   `json:"acceptance,omitempty" jsonschema:"How the reviewer can tell it is done."`
	DependsOn  []string `json:"depends_on,omitempty" jsonschema:"Titles of other tasks in this call, or task ids. Its owner is told when those are done."`
}
type assignInput struct {
	Project string      `json:"project"`
	Tasks   []taskInput `json:"tasks"`
}
type updateInput struct {
	ID      string   `json:"id"`
	Status  string   `json:"status"`
	Summary string   `json:"summary" jsonschema:"What changed, and how it was checked: the command and its result, or that it was not checked."`
	Files   []string `json:"files,omitempty" jsonschema:"With ready_for_review, attach what the reviewer has to look at. They may be on a phone."`
}
type reviewInput struct {
	ID       string `json:"id"`
	Verdict  string `json:"verdict"`
	Comments string `json:"comments" jsonschema:"What you checked, what you found, and what must change."`
}
type pickUpInput struct {
	Person     string `json:"person" jsonschema:"Whose work it is now."`
	Topic      string `json:"topic,omitempty"`
	Claim      string `json:"claim,omitempty" jsonschema:"Id of the task, checkpoint or handoff to take over."`
	Understood string `json:"understood,omitempty" jsonschema:"With claim: the goal, the first step, what must not be done and what is unclear, in the user's words or approved by them. The sender gets it and can correct it."`
	Ask        bool   `json:"request_handoff,omitempty" jsonschema:"Ask them for a full, current handoff. Use when what is here is thin or old."`
}

func (d details) packet(title string) *Packet {
	if d.Evidence == nil && d.Decisions == nil && d.OpenQuestions == nil && d.NextSteps == nil {
		return nil
	}
	return &Packet{Title: title, Evidence: d.Evidence, Decisions: d.Decisions, OpenQuestions: d.OpenQuestions, NextSteps: d.NextSteps}
}

// ---- The server ---------------------------------------------------------------

type server struct {
	mu    sync.Mutex
	baton *Baton
}

// get opens Baton on first use. The person may join while their AI tool is open.
func (s *server) get() (*Baton, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.baton == nil {
		b, err := Load()
		if err != nil {
			return nil, err
		}
		s.baton = b
	}
	return s.baton, nil
}

func say(parts ...string) string { return Join("\n\n", parts...) }

func ptr[T any](v T) *T { return &v }

const (
	reads = iota // looks, changes nothing
	marks        // changes only this person's own things
	sends        // reaches other people
)

// call is one use of a tool.
type call struct {
	context.Context
	*Baton
	team *Team
	from func(files ...string) From
}

func addTool[In any](s *server, to *mcp.Server, effect int, name, title, about string, limit func(map[string]*jsonschema.Schema), run func(c *call, in In) (string, error)) {
	schema, err := jsonschema.For[In](nil)
	if err != nil {
		panic(err)
	}
	if limit != nil {
		limit(schema.Properties)
	}
	hints := &mcp.ToolAnnotations{ReadOnlyHint: effect == reads, OpenWorldHint: ptr(effect == sends)}
	if effect != reads {
		hints.DestructiveHint = ptr(false)
	}
	mcp.AddTool(to, &mcp.Tool{Name: name, Title: title, Description: about, InputSchema: schema, Annotations: hints}, func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
		b, err := s.get()
		if err != nil {
			return nil, nil, err
		}
		team, err := b.Team(ctx)
		if err != nil {
			return nil, nil, err
		}
		c := &call{ctx, b, team, func(files ...string) From {
			client := ""
			if i := req.ClientInfo(); i != nil {
				client = i.Name
			}
			return From{Session: recordSession(client, req.Params.GetMeta()), Files: files}
		}}
		text, err := run(c, in)
		if err != nil {
			return nil, nil, err
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil, nil
	})
}

func (b *Baton) quiet() bool {
	c, err := LoadConfig()
	return err == nil && c.Quiet()
}

func oneOf(values []string) *jsonschema.Schema {
	return &jsonschema.Schema{Type: "string", Enum: each(values, func(s string) any { return s })}
}
func seconds(s *jsonschema.Schema) { s.Minimum, s.Maximum = ptr(0.0), ptr(50.0) }

func (s *server) addTools(to *mcp.Server) {
	addTool(s, to, reads, "team", "Team directory", "Who is on the team, what they do and what they know. Use it to find who to ask about a topic.", nil, func(c *call, _ noInput) (string, error) {
		return c.team.Name + "\n" + strings.Join(each(c.team.Members, func(m Member) string {
			return "- " + m.String() + map[bool]string{true: " [this is the user]"}[m.User == c.Me()]
		}), "\n"), nil
	})

	addTool(s, to, reads, "inbox", "What is waiting", "What teammates sent the user, what the user owes them, and what the user sent that still waits for someone. With query, searches everything ever sent. Marks nothing as read.", func(p map[string]*jsonschema.Schema) { seconds(p["wait_seconds"]) }, func(c *call, in inboxInput) (string, error) {
		board, err := c.Board(c)
		if err != nil {
			return "", err
		}
		if in.Query != "" {
			hits := board.search(in.Query, 20)
			if len(hits) == 0 {
				return "No message holds all of those words. Try fewer.", nil
			}
			return say("Newest first. Open one with read(id).", strings.Join(each(hits, c.team.line), "\n")), nil
		}
		before := len(board.Msgs)
		for end := time.Now().Add(time.Duration(in.Wait) * time.Second); time.Now().Before(end) && len(board.Msgs) == before; {
			c.Wait(c, min(5*time.Second, time.Until(end)))
			if board, err = c.Board(c); err != nil {
				return "", err
			}
		}
		return c.team.waiting(board, board.waiting(c.Me())), nil
	})

	addTool(s, to, marks, "read", "Read a conversation", "Read a handoff, question, share or task in full, with everything said about it since, and mark it read. Saves attached files when asked.", nil, func(c *call, in readInput) (string, error) {
		f, err := c.find(c, in.ID)
		if err != nil {
			return "", err
		}
		thread := f.about(in.ID)
		if in.Clear {
			if err := c.mailbox.Mark(c, []*Msg{f.msg}, doneKeyword); err != nil {
				return "", err
			}
			return "Taken off the inbox. Nobody was told.", c.mailbox.Mark(c, []*Msg{f.msg}, heardKeyword)
		}
		saved, reopen, take := "", "", ""
		if in.Save {
			var paths []string
			for _, m := range thread {
				p, err := c.saveFiles(c, m)
				if err != nil {
					return "", err
				}
				paths = append(paths, p...)
			}
			saved = list("Saved files:", each(paths, func(p string) string { return "- " + p }))
		}
		if slices.Contains(f.waitsFor(f.msg), c.Me()) {
			take = c.stillWaits(f.msg)
		}
		if !f.msg.Mine {
			if old := sessionFor(in.ID, f.Board); old != nil && old.Session != c.from().Session.Session {
				reopen = fmt.Sprintf("This is about work the user did in another session on this computer, on %.10s. If this conversation does not have the answer, they can open a copy of it:\n%s", old.At, old.Reopen())
			}
		}
		// Last, so that nothing counts as read which the user did not get to see.
		_ = c.mailbox.Mark(c, thread, heardKeyword)
		return say(c.team.thread(f.Board, in.ID), saved, reopen, take), nil
	})

	addTool(s, to, sends, "handoff", "Hand work to a teammate", "Send work to one teammate so they, or their agent, can continue without asking what you meant. Fill in every field this conversation has something for. Branch, commit and what is not pushed yet are added for you.", nil, func(c *call, in handoffInput) (string, error) {
		p := in.packet(in.Title)
		if p == nil {
			p = &Packet{Title: in.Title}
		}
		p.Intent, p.Context, p.Stops, p.Tried, p.DoneWhen, p.NeededBy = in.Intent, in.Context, in.Stops, in.Tried, in.DoneWhen, in.NeededBy
		env, m, err := c.handoff(c, in.To, *p, in.Project, in.Group, in.Continues, c.from(in.Files...))
		if err != nil {
			return "", err
		}
		along := ""
		if n := len(env.Passed); n > 0 {
			along = fmt.Sprintf("What this work came with went along, word for word: %d earlier message(s), first from %s.", n, c.team.Named(env.Passed[0].From))
			if f, err := c.find(c, in.Continues); err == nil && f.task == nil && slices.Contains(f.waitsFor(f.msg), c.Me()) {
				who := c.team.Named(f.msg.From)
				along += fmt.Sprintf(" %s still sees %s as waiting for the user, and was not told about %s. If the user has nothing left to do on it, offer to say so: pick_up(person: %q, claim: %q, understood: who has it now).", who, in.Continues, m.Name, f.msg.From, in.Continues)
			}
		}
		return say(fmt.Sprintf("Sent to %s (%s). %s will be notified, and the user will be told when it is picked up.", m.Name, env.ID, m.Name), along, env.Body, notPushed(env, m.Name)), nil
	})

	addTool(s, to, sends, "ask", "Ask a teammate", "Ask a teammate something that needs an answer. They are notified, and it stays on their list and on the user's until they answer. To only let someone know something, use tell. With about, it is tied to something they sent.", func(p map[string]*jsonschema.Schema) { seconds(p["wait_seconds"]) }, func(c *call, in askInput) (string, error) {
		env, m, err := c.ask(c, question{to: in.To, text: in.Question, context: in.Context, about: in.About, group: in.Group}, c.from())
		if err != nil {
			return "", err
		}
		// The question is out. If waiting for the answer fails, that is no reason to say it is not.
		answer, err := c.waitForAnswer(c, env.ID, time.Duration(in.Wait)*time.Second)
		if err != nil || answer == nil {
			return fmt.Sprintf("Sent to %s (%s). %s will be notified, and so will the user when the answer comes.", m.Name, env.ID, m.Name), nil
		}
		return say(asData, c.team.quoted(answer)), c.mailbox.Mark(c, []*Msg{answer}, heardKeyword)
	})

	addTool(s, to, sends, "tell", "Tell teammates something", "Let one teammate, several or everyone know something that needs no answer: a greeting, thanks, \"it is live\", \"I am away on Friday\". They are notified once, and nobody is reminded of it.", nil, func(c *call, in tellInput) (string, error) {
		env, err := c.tell(c, in.To, in.Group, in.Message, in.About, c.from(in.Files...))
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Sent to %s (%s).", c.team.names(env.To), env.ID), nil
	})

	addTool(s, to, marks, "report", "Tell the user", "Tell the user themselves something when they may not be looking at this conversation: work that took long is done, you are stopped and they have to choose, or how far you are. It reaches them on their phone and computer, in the chat with their own AI, and nobody else sees it. Not for what they are reading here already.", func(p map[string]*jsonschema.Schema) {
		p["wait_seconds"].Minimum, p["wait_seconds"].Maximum = ptr(0.0), ptr(3600.0)
		p["options"].MaxItems = ptr(MaxOptions)
	}, func(c *call, in reportInput) (string, error) {
		from := c.from(in.Files...)
		env, err := c.report(c, report{text: in.Message, about: in.About, job: in.Job, step: in.Going, options: in.Options}, from)
		if err != nil {
			return "", err
		}
		// Most tools give up on a call after a minute. Claude Code lets it take as long as it needs.
		most := 50
		if from.Session.Agent == "claude" {
			most = 3600
		}
		word, err := c.waitForWord(c, env.ID, time.Duration(min(in.Wait, most))*time.Second)
		switch {
		case err == nil && word != nil:
			return say("The user says:", word.Env.Body), c.mailbox.Mark(c, []*Msg{word}, heardKeyword)
		case in.Wait > 0:
			return fmt.Sprintf("The user was told (%s) and has not said anything yet. What they say will be in inbox.", env.ID), nil
		}
		return fmt.Sprintf("The user was told (%s).", env.ID), nil
	})

	addTool(s, to, sends, "reply", "Reply", "Answer a question, or add to a message or task. An answer goes to who asked. What is added to the user's own message goes to whoever got that message. What is added to a task goes to those who work on it.", nil, func(c *call, in replyInput) (string, error) {
		if in.Decline {
			env, err := c.decline(c, in.ID, in.Body, in.packet("Details"), c.from(in.Files...))
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("%s was told that the user will not take it (%s). It is off the user's inbox.", c.team.names(env.To), env.ID), nil
		}
		env, err := c.reply(c, in.ID, in.Body, in.packet("Details"), c.from(in.Files...))
		if err != nil {
			return "", err
		}
		waits := ""
		if strings.HasPrefix(in.ID, "h-") {
			if f, err := c.find(c, in.ID); err == nil && slices.Contains(f.waitsFor(f.msg), c.Me()) {
				waits = c.stillWaits(f.msg)
			}
		}
		return say(fmt.Sprintf("Sent to %s (%s).", c.team.names(env.To), env.ID), waits), nil
	})

	addTool(s, to, sends, "withdraw", "Take something back", "Take back a question or handoff of the user's that is no longer needed. It leaves everyone's list, and they are told. Not possible once it was answered or picked up.", nil, func(c *call, in withdrawInput) (string, error) {
		env, err := c.withdraw(c, in.ID, in.Reason, c.from())
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Taken back. %s was told (%s).", c.team.names(env.To), env.ID), nil
	})

	addTool(s, to, sends, "share", "Share with the team", "Publish something to a project for the whole team: research findings, a design, or a checkpoint of unfinished work so someone else could continue it.", func(p map[string]*jsonschema.Schema) { p["type"] = oneOf(ShareTypes) }, func(c *call, in shareInput) (string, error) {
		p := in.packet(in.Title)
		if p == nil {
			p = &Packet{Title: in.Title}
		}
		p.Intent, p.Context, p.Stops, p.Tried = in.Intent, in.Context, in.Stops, in.Tried
		env, err := c.share(c, in.Project, ShareInfo{Type: in.Type, Final: in.Final}, *p, c.from(in.Files...))
		if err != nil {
			return "", err
		}
		return say(fmt.Sprintf("Shared with the team in %s (%s).", env.Project, env.ID), notPushed(env, "The team")), nil
	})

	addTool(s, to, marks, "project", "Project view", "Everything about one project: each person's research, who has not contributed, the current design and its reviews, tasks and open questions. Without a name, lists projects. Start here to combine research.", nil, func(c *call, in projectInput) (string, error) {
		board, err := c.Board(c)
		if err != nil || in.Name == "" {
			if board == nil {
				return "", err
			}
			return board.projectList(), err
		}
		p := board.Projects[Slug(in.Name)]
		if p == nil {
			return "", fmt.Errorf("No project %q. Known projects:\n%s", in.Name, board.projectList())
		}
		s, shown := c.team.project(board, p, c.Me())
		_ = c.mailbox.Mark(c, shown, heardKeyword)
		return s, nil
	})

	addTool(s, to, sends, "assign", "Assign tasks", "Give out tasks in a project. Each gets one owner and a different reviewer; leave reviewer out to have one picked evenly.", nil, func(c *call, in assignInput) (string, error) {
		if len(in.Tasks) == 0 || len(in.Tasks) > 50 {
			return "", errors.New("Give 1 to 50 tasks.")
		}
		env, err := c.assign(c, in.Project, each(in.Tasks, func(t taskInput) Task {
			return Task{Title: t.Title, Owner: t.Owner, Reviewer: t.Reviewer, Detail: t.Detail, Acceptance: t.Acceptance, DependsOn: t.DependsOn}
		}), c.from())
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Assigned in %s:\n%s", env.Project, strings.Join(each(env.Tasks, func(t Task) string {
			reviewer := "none: you are the only person on the team"
			if t.Reviewer != "" {
				reviewer = c.team.Named(t.Reviewer)
			}
			return fmt.Sprintf("- %s %s | owner %s | reviewer %s%s", t.ID, t.Title, c.team.Named(t.Owner), reviewer, map[bool]string{true: " | after " + strings.Join(t.DependsOn, ", ")}[len(t.DependsOn) > 0])
		}), "\n")), nil
	})

	addTool(s, to, sends, "update_task", "Update a task", "Report progress on a task the user owns. Finished work goes to its reviewer first: use ready_for_review.", func(p map[string]*jsonschema.Schema) { p["status"] = oneOf(TaskStatuses) }, func(c *call, in updateInput) (string, error) {
		board, err := c.updateTask(c, in.ID, in.Status, in.Summary, c.from(in.Files...))
		if err != nil {
			return "", err
		}
		t := board.Tasks[in.ID]
		return say(c.team.task(board, t)[2:], notPushed(&t.last().Env, "The reviewer")), nil
	})

	addTool(s, to, sends, "review", "Review work", "Review a teammate's task or design. Check the work itself first, not only its summary.", func(p map[string]*jsonschema.Schema) { p["verdict"] = oneOf(Verdicts) }, func(c *call, in reviewInput) (string, error) {
		board, err := c.review(c, in.ID, in.Verdict, in.Comments, c.from())
		if err != nil {
			return "", err
		}
		if t := board.Tasks[in.ID]; t != nil {
			return c.team.task(board, t)[2:], nil
		}
		return "Review sent.", nil
	})

	addTool(s, to, sends, "pick_up", "Continue someone's work", "Find a teammate's unfinished work: open tasks, last checkpoints and handoffs, unanswered questions. Then claim one, so nobody does it twice and they are told. Also use it to accept a handoff.", nil, func(c *call, in pickUpInput) (string, error) {
		who, err := c.Person(c, in.Person)
		if err != nil {
			return "", err
		}
		if in.Claim != "" {
			if strings.TrimSpace(in.Understood) == "" {
				return "", fmt.Errorf("Nothing was claimed. First read %s and tell the user what you understood: the goal, the first step, what must not be done and what is unclear. Then call this again with that in understood, so %s can correct a misunderstanding before work starts.", in.Claim, who.Name)
			}
			board, _, err := c.claim(c, in.Claim, who.User, in.Understood, c.from())
			if err != nil {
				return "", err
			}
			// Whoever says what they understood has read it.
			if m := board.ByID[in.Claim]; m != nil {
				_ = c.mailbox.Mark(c, []*Msg{m}, heardKeyword)
			}
			if t := board.Tasks[in.Claim]; t != nil {
				return "It is now the user's task, and the team was told.\n" + c.team.task(board, t), nil
			}
			return fmt.Sprintf("The user has it now. %s got what you understood, and may correct it.", c.team.Named(board.ByID[in.Claim].From)), nil
		}
		board, err := c.Board(c)
		if err != nil {
			return "", err
		}
		u, asked := board.unfinished(who.User, c.Me(), in.Topic), ""
		if in.Ask {
			q := question{to: who.User, wants: "handoff", text: "Please hand over your unfinished work" + map[bool]string{true: " on " + in.Topic}[in.Topic != ""] + " so it can be continued."}
			if len(u.Tasks) > 0 {
				q.about = u.Tasks[len(u.Tasks)-1].ID
			}
			if len(u.Msgs) > 0 {
				q.about = u.Msgs[len(u.Msgs)-1].Env.ID
			}
			env, _, err := c.ask(c, q, c.from())
			if err != nil {
				return "", err
			}
			asked = fmt.Sprintf("Asked %s for a handoff (%s). It will show in inbox.", who.Name, env.ID)
		}
		others := list("Already continued by someone else:", each(u.ContinuedByOther, func(m *Msg) string {
			return c.team.line(m) + " | " + c.team.Named(board.taken[m.Env.ID].From)
		}))
		if len(u.Tasks)+len(u.Msgs) == 0 {
			none := "Nothing unfinished from " + who.Name
			if in.Topic != "" {
				none += fmt.Sprintf(" about %q", in.Topic)
			}
			none += " was shared with the user."
			if asked == "" {
				none += " Use request_handoff to ask for it."
			}
			return say(none, others, asked), nil
		}
		part := func(title string, items []string) string {
			return list("## "+title, slices.DeleteFunc([]string{strings.Join(items, "\n\n")}, func(s string) bool { return s == "" }))
		}
		shown := slices.Concat(u.Msgs, u.Questions)
		for _, t := range u.Tasks {
			shown = append(shown, t.History...)
		}
		_ = c.mailbox.Mark(c, shown, heardKeyword)
		return say(asData,
			part("Open tasks", each(u.Tasks, func(t *TaskNow) string {
				return c.team.task(board, t) + "\n" + strings.Join(each(t.History, c.team.quoted), "\n")
			})),
			part("Last checkpoints and handoffs", each(u.Msgs, c.team.quoted)),
			part("Questions "+who.Name+" is still waiting on", each(u.Questions, c.team.quoted)),
			others, asked, "Take one over with pick_up(person, claim: id, understood: …)."), nil
	})
}

// stillWaits says how a handoff gets off the user's list.
func (c *call) stillWaits(m *Msg) string {
	return fmt.Sprintf("This stays in the user's inbox, and %s sees that it is waiting, until the user takes it or says no. To start on it: pick_up(person: %q, claim: %q, understood: …). If the user will not do it: reply(id: %q, body, decline: true).", c.team.Named(m.From), m.From, m.Env.ID, m.Env.ID)
}

// notPushed warns the sender about work that the reader cannot get.
func notPushed(e *Envelope, reader string) string {
	if e.Repo == nil || e.Repo.Missing() == "" {
		return ""
	}
	return fmt.Sprintf("%s cannot see everything yet: %s on this computer. Tell the user, and offer to push it or to attach a patch with reply(id: %q).", reader, e.Repo.Missing(), e.ID)
}

// ServeMCP answers an AI tool over stdin and stdout until that tool closes.
func ServeMCP(version string) error {
	log.SetOutput(os.Stderr)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	program := installed() // first, because an update may put another one there at any time
	from, handed, err := resumed()
	if err != nil {
		return err
	}
	defer register(version)()

	s := &server{}
	say := instructions
	listener := func() (stop func() bool) { return func() bool { return true } }
	if b, err := s.get(); err == nil {
		soon, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		if t, err := b.Team(soon); err == nil && newer(t.Version, version) {
			say += "\n\nThe team server has a newer Baton. When it suits the user, offer to run: " + CommandName() + " update"
		}
		cancel()
		if from != nil {
			b.takeOver(from)
		}
		listener = oneAtATime(ctx, b.Listen)
	}
	listening := listener()

	to := mcp.NewServer(&mcp.Implementation{Name: "baton", Title: "Baton", Version: version}, &mcp.ServerOptions{Instructions: say, Capabilities: &mcp.ServerCapabilities{}})
	s.addTools(to)

	tool := newLines(os.Stdin, os.Stdout)
	tool.wait = untilInput
	to.AddReceivingMiddleware(tool.count)
	var swapping sync.Mutex // held while listening is stopped or started
	r := &renewer{
		lines: tool, path: handed, now: program, under: os.Getenv(underEnv) != "", unregister: func() { os.Remove(runningPath(os.Getpid())) },
		pause:   func() bool { swapping.Lock(); return listening() },
		unpause: func() { listening = listener(); swapping.Unlock() },
		collect: func(to *saved) {
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.baton != nil {
				s.baton.handOver(to)
			}
		},
	}
	tool.arrived = r.arrived
	if from != nil {
		tool.takeOver(from)
	}
	session, err := to.Connect(ctx, &mcp.IOTransport{Reader: tool, Writer: tool}, nil)
	if err != nil {
		return err
	}
	if from != nil {
		go tool.announce(ctx, session, from)
	}
	go r.watch(ctx, renewEvery)
	err = session.Wait()
	swapping.Lock()
	listening()
	if errors.Is(err, io.EOF) || errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}
