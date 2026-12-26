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
	few, isFew := strings.CutPrefix(talk, "g/")
	switch r := board.rooms[talk]; {
	case r.Has(b.Me()):
		env.In, env.Project, env.To = talk, "", b.notMe(r.Who)
		if talk == TeamTalk || strings.HasPrefix(talk, "p/") { // as everyone before 0.4 has them
			env.In, env.Project = Everyone, strings.TrimPrefix(strings.TrimPrefix(talk, TeamTalk), "p/")
		}
		if len(env.To) == 0 {
			env.To = []string{b.Me()} // alone in it so far. Whoever comes later reads it
		}
	case isProject(talk):
		err = errors.New("You are not in this project.")
	case isFew:
		env.In = ""
		who := strings.Split(few, ",")
		if env.To, err = b.stillHere(ctx, who); err != nil {
			return err
		}
		// Without one of them the others would get it in another conversation.
		for _, u := range b.notMe(who) {
			if !slices.Contains(env.To, u) {
				return &Plain{"%s is not here any more.", []any{u}}
			}
		}
	default:
		// Exactly this person. Whoever left may have somebody with a similar name after them.
		env.In = ""
		if env.To, err = b.stillHere(ctx, []string{talk}); err == nil && len(env.To) == 0 && talk != b.Me() {
			err = &Plain{"%s is not here any more.", []any{talk}}
		}
	}
	if err == nil && len(env.To) == 0 {
		err = errors.New("There is nobody to send this to.")
	}
	return err
}

// noProject is that there is none of that name.
type noProject struct {
	say string
	// One is called almost like that.
	like bool
}

func (n *noProject) Error() string { return n.say }

// intoGroup addresses a message to everyone in a project that there is.
func (b *Baton) intoGroup(ctx context.Context, board *Board, project string, env *Envelope) error {
	board, talk, err := b.group(ctx, board, project)
	if err != nil {
		return err
	}
	return b.into(ctx, board, talk, env)
}

// intoProject is intoGroup for work, which may begin a new project with these people. sure is
// when they were named for that, so that it is not only a name written wrong.
func (b *Baton) intoProject(ctx context.Context, board *Board, project string, people []string, sure bool, env *Envelope) error {
	board, talk, err := b.group(ctx, board, project)
	if no := (*noProject)(nil); errors.As(err, &no) && len(b.notMe(people)) > 0 && (sure || !no.like) {
		if talk, err = b.Begin(ctx, project, people); talk != "" {
			// It is there, also when its first message did not reach everybody
			board, err = b.Board(ctx)
		}
	}
	if err != nil {
		return err
	}
	t, err := b.Team(ctx)
	if err != nil {
		return err
	}
	for _, u := range people {
		if r := board.rooms[talk]; r != nil && !r.Has(u) {
			return fmt.Errorf("%s is not in the project %s. Nothing was sent. Anybody in it can add them, in the app: the project, then \"Add people\".", t.Named(u), r.Name)
		}
	}
	return b.into(ctx, board, talk, env)
}

// people finds each of these.
func (b *Baton) people(ctx context.Context, names []string) (users []string, err error) {
	for _, who := range names {
		m, err := b.Person(ctx, who)
		if err != nil {
			return nil, err
		}
		users = append(users, m.User)
	}
	return users, nil
}

// stillHere is who of these this person can write to, without themselves.
func (b *Baton) stillHere(ctx context.Context, users []string) ([]string, error) {
	t, err := b.Team(ctx)
	if err != nil {
		return nil, err
	}
	all := b.notMe(users)
	here := t.here(all)
	if len(here) < len(all) && b.directory == nil {
		// Somebody may have come back since this was asked for last
		if t, err := b.Hub.NewTeam(ctx); err == nil {
			return t.here(all), nil
		}
	}
	return here, nil
}

// group is Board.group, which looks again when there is none: somebody may have added them just now.
func (b *Baton) group(ctx context.Context, board *Board, project string) (*Board, string, error) {
	t, err := b.Team(ctx)
	if err != nil {
		return board, "", err
	}
	talk, err := board.group(project, b.Me(), t)
	if err == nil || b.directory != nil {
		return board, talk, err
	}
	if t, no := b.Hub.NewTeam(ctx); no == nil {
		if again, no := b.Board(ctx); no == nil {
			board = again
			talk, err = board.group(project, b.Me(), t)
		}
	}
	return board, talk, err
}

// known is a project that there is, by what somebody calls it.
func (b *Baton) known(ctx context.Context, board *Board, project string) (*Board, *Project, error) {
	board, id, err := b.group(ctx, board, project)
	if err != nil {
		return board, nil, err
	}
	return board, board.project(projectOf(id)), nil
}

// group is the conversation of a project, by what somebody calls it. It never guesses: not between
// two, and not what is meant by a name that is only like another. What was meant for some would be
// in front of others then.
func (b *Board) group(project, me string, t *Team) (string, error) {
	project = oneLine(project)
	all := slices.DeleteFunc(slices.Clone(t.Rooms), func(r Room) bool { return r.ID == TeamTalk || !r.Has(me) })
	of := func(yes func(r Room) bool) []Room {
		return slices.DeleteFunc(slices.Clone(all), func(r Room) bool { return !yes(r) })
	}
	listed := func(some []Room) string {
		return strings.Join(each(some, func(r Room) string {
			return fmt.Sprintf("- %s \"%s\": %s", r.ID, unfence(oneLine(r.Name)), t.names(r.Who))
		}), "\n")
	}
	if len(of(func(r Room) bool { return r.ID == project })) > 0 {
		return project, nil
	}
	name := strings.TrimPrefix(project, "p/")
	slug := Slug(name)
	if slug == "" {
		return "", errors.New("Give the project a name.")
	}
	// Spaces, dashes and capitals are not what tells two names apart. Other signs may be, as in C++ and C#.
	bare := func(s string) string {
		body := strings.TrimRight(s, "-") // as in A-
		return strings.NewReplacer(" ", "", "-", "", "_", "").Replace(strings.ToLower(body)) + s[len(body):]
	}
	same := of(func(r Room) bool { return strings.EqualFold(oneLine(r.Name), name) })
	if len(same) == 0 {
		same = of(func(r Room) bool {
			// One that a share began has no name but its slug, which has no signs
			return bare(oneLine(r.Name)) == bare(name) || r.ID == "p/"+slug && r.Name == slug
		})
	}
	if len(same) == 1 {
		return same[0].ID, nil
	}
	if len(same) > 1 {
		return "", fmt.Errorf("There are %d projects that this could be. Nothing was done. Ask the user which one, and give its id instead of the name:\n%s", len(same), listed(same))
	}
	if isProject(project) {
		return "", fmt.Errorf("The user is in no project %q. Nothing was done.", project)
	}
	const begin = "\nIf the user wants a new one, ask who should be in it, and share or assign with these in people."
	if like := of(func(r Room) bool { return alike(Slug(r.Name), slug) }); len(like) > 0 {
		return "", &noProject{fmt.Sprintf("No project is called %q. Nothing was done. If the user means one of these, give its id instead of the name:\n%s%s", project, listed(like), begin), true}
	}
	if len(all) == 0 {
		return "", &noProject{fmt.Sprintf("No project %q. There are none yet. Nothing was done.%s", project, begin), false}
	}
	return "", &noProject{fmt.Sprintf("No project %q. Nothing was done. Known projects:\n%s%s", project, listed(all), begin), false}
}

// alike is true for two names of which one is in the other.
func alike(a, b string) bool {
	if len(a) < len(b) {
		a, b = b, a
	}
	if b == "" {
		return false
	}
	// Chinese has no spaces between its words
	return strings.Contains("-"+a+"-", "-"+b+"-") || len(b) > len([]rune(b)) && len([]rune(b)) > 1 && strings.Contains(a, b)
}

// among addresses a message to one person in front of the others in a conversation.
func among(env *Envelope, user string) {
	env.Cc = slices.DeleteFunc(env.To, func(u string) bool { return u == user })
	env.To, env.Mentions = []string{user}, []string{user}
}

// follow addresses what is added to a message to whoever it was said to, when
// that was a conversation of several. Otherwise it leaves env as it is.
func (b *Baton) follow(ctx context.Context, board *Board, m *Msg, env *Envelope) (bool, error) {
	t, err := b.Team(ctx)
	if err != nil {
		return false, err
	}
	talk := board.TalkOf(m, b.Me(), t)
	switch {
	case board.rooms[talk] != nil:
		return true, b.into(ctx, board, talk, env)
	case strings.HasPrefix(talk, "g/") && m.Env.In == "" && m.From != "":
		// Between a few people. Without one of them the others would get it in another conversation.
		all := b.notMe(m.Env.Audience())
		to, err := b.stillHere(ctx, all)
		if err != nil || len(to) < len(all) || len(to) < 2 {
			return false, err
		}
		env.To = to
		return true, nil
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

// Begin starts a project with these people.
func (b *Baton) Begin(ctx context.Context, name string, people []string) (string, error) {
	name = oneLine(name)
	if Slug(name) == "" {
		return "", errors.New("Give the project a name.")
	}
	t, err := b.Team(ctx)
	if err != nil {
		return "", err
	}
	people = b.notMe(people)
	if len(people) == 0 || len(t.here(people)) < len(people) {
		return "", errors.New("Choose who is in it.")
	}
	if slices.ContainsFunc(t.Rooms, func(r Room) bool { return r.ID != TeamTalk && strings.EqualFold(oneLine(r.Name), name) }) {
		return "", &Plain{"There is a project called %s already.", []any{name}}
	}
	id := NewID(Note)
	env := Envelope{ID: id, Kind: Note, In: id, To: people, Opens: &Opening{Name: name, People: append(slices.Clone(people), b.Me())}, Body: "New project: " + name}
	if err := Check(&env); err != nil {
		return "", fmt.Errorf("%w. Nothing was sent.", err)
	}
	room := Room{ID: id, Name: name, Who: env.Opens.People}
	if b.begins != nil {
		err = b.begins(room)
	} else if err = b.Hub.Call(ctx, "POST", "/api/rooms", room, nil); err == nil {
		_, err = b.Hub.NewTeam(ctx)
	}
	if err != nil {
		return "", err
	}
	_, err = b.send(ctx, env, From{})
	return id, err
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
