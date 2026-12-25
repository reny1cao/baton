package client

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	. "github.com/reny1cao/baton/internal/wire"
)

// Saying something in a conversation, for a person who types and for their AI.

// into addresses a message to everyone in a conversation.
func (b *Baton) into(ctx context.Context, board *Board, talk string, env *Envelope) (err error) {
	project, isProject := strings.CutPrefix(talk, "p/")
	few, isFew := strings.CutPrefix(talk, "g/")
	switch {
	case talk == TeamTalk, isProject:
		if project = Slug(project); project == "" && isProject {
			return errors.New("Give the project a name.")
		}
		env.In = Everyone
		if isProject {
			env.Project = project
		}
		env.To, err = b.everyoneElse(ctx)
	case isFew:
		env.In = ""
		who := strings.Split(few, ",")
		if env.To, err = b.stillHere(ctx, who); err != nil {
			return err
		}
		// Without one of them the others would get it in another conversation.
		for _, u := range b.notMe(who) {
			if !slices.Contains(env.To, u) {
				return &Plain{"%s is not on the team any more.", []any{u}}
			}
		}
	case board.room(talk) != nil:
		who := board.room(talk)
		if !slices.Contains(who, b.Me()) {
			return errors.New("There is no such conversation.")
		}
		env.In, env.Project = talk, ""
		env.To, err = b.stillHere(ctx, who)
	default:
		// Exactly this person. Whoever left may have somebody with a similar name after them.
		env.In = ""
		if env.To, err = b.stillHere(ctx, []string{talk}); err == nil && len(env.To) == 0 && talk != b.Me() {
			err = &Plain{"%s is not on the team any more.", []any{talk}}
		}
	}
	if err == nil && len(env.To) == 0 {
		err = errors.New("There is nobody to send this to.")
	}
	return err
}

// intoGroup addresses a message to everyone in a project's conversation.
func (b *Baton) intoGroup(ctx context.Context, board *Board, project string, env *Envelope) error {
	t, err := b.Team(ctx)
	if err != nil {
		return err
	}
	talk, err := board.group(project, b.Me(), t)
	if err != nil {
		return err
	}
	return b.into(ctx, board, talk, env)
}

// few is true for what somebody calls a project among a few people.
func (b *Board) few(project, me string) bool {
	return slices.ContainsFunc(b.Msgs, func(m *Msg) bool {
		o := m.Env.Opens
		return o != nil && (m.Env.ID == project || Slug(o.Name) == Slug(project)) && slices.Contains(b.room(m.Env.ID), me)
	})
}

// stillHere is who of these is on the team now, without this person.
func (b *Baton) stillHere(ctx context.Context, users []string) ([]string, error) {
	t, err := b.Team(ctx)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(b.notMe(users), func(u string) bool {
		return !slices.ContainsFunc(t.Members, func(m Member) bool { return m.User == u })
	}), nil
}

// group is the conversation of a project, by what somebody calls it: one that was opened for a
// few people, or the whole team's, which need not exist yet. It never guesses between two.
func (b *Board) group(project, me string, t *Team) (string, error) {
	if id, ok := strings.CutPrefix(project, "p/"); ok {
		return "p/" + Slug(id), nil
	}
	project = oneLine(project)
	team := "p/" + Slug(project)
	var like, same []string
	found := func(id, name string) {
		if like = append(like, id); strings.EqualFold(name, project) {
			same = append(same, id)
		}
	}
	for _, m := range b.Msgs {
		if o := m.Env.Opens; o != nil && slices.Contains(b.room(m.Env.ID), me) {
			if m.Env.ID == project {
				return project, nil
			}
			if Slug(o.Name) == Slug(project) {
				found(m.Env.ID, o.Name)
			}
		}
	}
	if b.ofTeam(Slug(project)) {
		found(team, b.Called(Slug(project)))
	}
	if len(same) > 0 {
		like = same
	}
	switch len(like) {
	case 0:
		return team, nil
	case 1:
		return like[0], nil
	}
	return "", fmt.Errorf("There are %d projects that this could be. Nothing was done. Ask the user which one, and give its id instead of the name:\n%s", len(like), strings.Join(each(like, func(id string) string {
		who, name := "the whole team", b.Called(strings.TrimPrefix(id, "p/"))
		if in := b.room(id); in != nil {
			who, name = t.names(in), b.ByID[id].Env.Opens.Name
		}
		return fmt.Sprintf("- %s \"%s\": %s", id, unfence(oneLine(name)), who)
	}), "\n"))
}

// known is a project that there is, by what somebody calls it.
func (b *Board) known(project, me string, t *Team) (*Project, error) {
	id, err := b.group(project, me, t)
	if err != nil {
		return nil, err
	}
	p := b.Projects[strings.TrimPrefix(id, "p/")]
	if p == nil {
		return nil, fmt.Errorf("No project %q. Known projects:\n%s", project, b.projectList())
	}
	return p, nil
}

// ofTeam is true for a project in which something was said in front of the whole team.
func (b *Board) ofTeam(slug string) bool {
	return slug != "" && slices.ContainsFunc(b.Msgs, func(m *Msg) bool {
		return m.From != "" && m.Env.Project == slug && public(&m.Env)
	})
}

// among addresses a message to one person in front of the others in a conversation.
func among(env *Envelope, user string) {
	env.Cc = slices.DeleteFunc(env.To, func(u string) bool { return u == user })
	env.To, env.Mentions = []string{user}, []string{user}
}

// follow addresses what is added to a message to whoever it was said to, when
// that was a conversation of several. Otherwise it leaves env as it is.
func (b *Baton) follow(ctx context.Context, board *Board, m *Msg, env *Envelope) (bool, error) {
	switch in := m.Env.In; {
	case in == Everyone:
		to, err := b.everyoneElse(ctx)
		env.In, env.To = in, to
		return true, err
	case slices.Contains(board.room(in), b.Me()):
		to, err := b.stillHere(ctx, board.room(in))
		env.In, env.To = in, to
		return true, err
	}
	return false, nil
}

// Plain is an error that a page can say in the reader's language.
type Plain struct {
	Sentence string
	Args     []any
}

func (p *Plain) Error() string { return fmt.Sprintf(p.Sentence, p.Args...) }

// Said is what a person typed.
type Said struct {
	// Made by the page before it sends, so that trying again never says it twice.
	ID   string
	Talk string
	Text string
	// What they chose to quote, and whom they named.
	Re    string
	Names []string
	Files []File
}

// Say sends it.
func (b *Baton) Say(ctx context.Context, s Said) (*Envelope, error) {
	if !IDFormat.MatchString(s.ID) || !strings.HasPrefix(s.ID, "n-") {
		return nil, errors.New("This message has no id.")
	}
	if strings.TrimSpace(s.Text) == "" && len(s.Files) == 0 {
		return nil, errors.New("Nothing was written.")
	}
	if len([]rune(s.Text)) > 50_000 {
		return nil, &Plain{"This is too long for one message. Send it as a file.", nil}
	}
	board, err := b.Board(ctx)
	if err != nil {
		return nil, err
	}
	if m := board.ByID[s.ID]; m != nil {
		if m.Mine {
			return &m.Env, nil // it did arrive the first time
		}
		return nil, errors.New("This message has no id.")
	}
	env := Envelope{ID: s.ID, Kind: Note, Body: s.Text}
	if err := b.into(ctx, board, s.Talk, &env); err != nil {
		return nil, err
	}
	t, err := b.Team(ctx)
	if err != nil {
		return nil, err
	}
	for _, u := range s.Names {
		if slices.Contains(env.To, u) && !slices.Contains(env.Mentions, u) && len(env.To) > 0 && (env.In != "" || len(env.To) > 1) {
			env.Mentions = append(env.Mentions, u)
		}
	}
	// Only what they quote is what they answer. Without that, "yes" may be about lunch, see since.
	re := board.ByID[s.Re]
	env.Quote = re != nil
	if re != nil && board.TalkOf(re, b.Me(), t) == s.Talk {
		env.Re, env.Thread, env.Project = re.Env.ID, re.Env.Thread, first(env.Project, re.Env.Project)
		if re.Env.Kind == Question && !re.Mine && slices.Contains(re.Env.To, b.Me()) {
			env.Kind = Answer
		}
	}
	return b.send(ctx, env, From{Uploads: s.Files})
}

// Begin starts a project's conversation: with the whole team, whoever that is at any time, or
// with just these people.
func (b *Baton) Begin(ctx context.Context, name string, whole bool, people []string) (string, error) {
	name = oneLine(name)
	if Slug(name) == "" {
		return "", errors.New("Give the project a name.")
	}
	board, err := b.Board(ctx)
	if err != nil {
		return "", err
	}
	all, err := b.everyoneElse(ctx)
	if err != nil {
		return "", err
	}
	people = b.notMe(people)
	if !whole && (len(people) == 0 || slices.ContainsFunc(people, func(u string) bool { return !slices.Contains(all, u) })) {
		return "", errors.New("Choose who is in it.")
	}
	if t, err := b.Team(ctx); err != nil {
		return "", err
	} else if slices.ContainsFunc(board.Talks(b.Me(), t), func(x *Talk) bool { return x.Kind == Group && strings.EqualFold(x.Name, name) }) {
		return "", &Plain{"There is a project called %s already.", []any{name}}
	}
	had := "p/" + Slug(name)
	if whole && board.ofTeam(Slug(name)) { // it may be written another way, such as C++ and C#
		return "", &Plain{"There is a project called %s already.", []any{board.Called(Slug(name))}}
	}
	env := Envelope{Kind: Note, Opens: &Opening{Name: name}, Body: "New project: " + name}
	if whole {
		if err := b.into(ctx, board, had, &env); err != nil {
			return "", err
		}
		_, err = b.send(ctx, env, From{})
		return had, err
	}
	env.ID = NewID(Note)
	env.In, env.To, env.Opens.People = env.ID, people, append(people, b.Me())
	_, err = b.send(ctx, env, From{})
	return env.ID, err
}

// Unsay takes back something that this person or their AI said.
func (b *Baton) Unsay(ctx context.Context, id string) (*Envelope, error) {
	f, err := b.find(ctx, id)
	if err != nil {
		return nil, err
	}
	t, err := b.Team(ctx)
	if err != nil {
		return nil, err
	}
	m := f.msg
	switch {
	case !m.Mine:
		return nil, errors.New("Only who sent this can take it back.")
	case f.withdrawn[id] != nil:
		return &f.withdrawn[id].Env, nil
	case !CanUnsay(m):
		return nil, errors.New("This changed a task, so it cannot be taken back. Write what is different now.")
	case m.Env.Kind == Handoff:
		if by := f.taken[id]; by != nil && by.From != b.Me() {
			return nil, &Plain{"%s already picked this up. Write to them instead.", []any{t.Named(by.From)}}
		}
		// Someone may be picking it up at this moment. The hub lets one of the two through.
		if err := b.settle(ctx, id, b.Me(), true); err != nil {
			return nil, err
		}
	}
	return b.send(ctx, takenBack(m, "This was taken back."), From{})
}

// CanUnsay is false for what changed something for others that taking back would not undo.
func CanUnsay(m *Msg) bool {
	return m.Mine && m.Env.Opens == nil && !slices.Contains([]Kind{Assign, TaskUpdate, Claim, Review}, m.Env.Kind)
}

// Saw marks what this person has seen with their own eyes.
func (b *Baton) Saw(ctx context.Context, m []*Msg) error { return b.mailbox.Mark(ctx, m, "$seen") }
