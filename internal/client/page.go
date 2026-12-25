package client

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/reny1cao/baton/internal/jmap"
	. "github.com/reny1cao/baton/internal/wire"
)

// What the pages of the hub need. They show the same board, worked out by the
// same code, as the AI tools on a person's computer.

// Visit is Baton for someone who looks at it in a browser. It keeps nothing on disk.
type Visit struct {
	// Where the mail server answers, and how each request gets there.
	URL  string
	HTTP *http.Client
	// Where people read the pages.
	Pages string
	// The person, and the password of the device they look with.
	User, Address, Password string
	// The login for the team's shared record, or empty.
	Record string
	Team   func() *Team
	// Lets only one person take work, or take it back.
	Claim func(id, holder string, back bool) error
}

func Visiting(v Visit) *Baton {
	b := &Baton{
		Config: &Config{URL: v.URL, User: v.User, Address: v.Address}, auth: jmap.Basic(v.Address, v.Password),
		recent: map[string]sent{}, offered: map[string]bool{}, directory: v.Team, claims: v.Claim,
	}
	box := func(auth string, shared bool) *Mailbox {
		return newMailbox(&jmap.Client{Base: v.URL, Auth: auth, Using: jmap.MailUsing, HTTP: v.HTTP}, v.Address, "", shared)
	}
	b.mailbox = box(b.auth, false)
	b.mailbox.pages = v.Pages
	if v.Record != "" {
		b.record = box(v.Record, true)
	}
	return b
}

// For is what this person should look at.
func (b *Board) For(me string) Waiting { return b.waiting(me) }

// News is what they have not read.
func (b *Board) News(me string) []*Msg { return b.news(me) }

// About is a message or a task with everything said about it.
func (b *Board) About(id string) []*Msg { return b.about(id) }

func (b *Board) Search(words string) []*Msg               { return b.search(words, 50) }
func (b *Board) Open(q *Msg) bool                         { return b.open(q) }
func (b *Board) TakenBack(id string) *Msg                 { return b.withdrawn[id] }
func (b *Board) Declined(id, user string) bool            { return slices.Contains(b.declined[id], user) }
func (b *Board) WaitsFor(m *Msg) []string                 { return b.waitsFor(m) }
func (b *Board) PickedUp(id string) *Msg                  { return b.taken[id] }
func (b *Board) AllProjects() []*Project                  { return b.projects }
func (b *Board) AllTasks() []*TaskNow                     { return b.tasks }
func (b *Baton) Read(ctx context.Context, m []*Msg) error { return b.mailbox.Mark(ctx, m, "$seen") }

// Handled takes something off a person's list. Nobody is told.
func (b *Baton) Handled(ctx context.Context, m *Msg) error {
	return b.mailbox.Mark(ctx, []*Msg{m}, doneKeyword)
}

// NotHandled puts it back.
func (b *Baton) NotHandled(ctx context.Context, m *Msg) error {
	return b.mailbox.mark(ctx, []*Msg{m}, doneKeyword, false)
}

// Write is a reply typed by the person: an answer when id is a question.
func (b *Baton) Write(ctx context.Context, id, text string) error {
	if strings.TrimSpace(text) == "" {
		return errors.New("Nothing was written.")
	}
	_, err := b.reply(ctx, id, text, nil, From{})
	return err
}

// Decline says that this person will not take a handoff.
func (b *Baton) Decline(ctx context.Context, m *Msg, text string) error {
	_, err := b.decline(ctx, m.Env.ID, text, nil, From{})
	if err == nil || jmap.Is(err, "partly") {
		// Versions before 0.2.2 on their computers do not know what a no is, but they know this.
		_ = b.Handled(ctx, m)
	}
	return err
}

// TakeBack takes back a question or handoff of theirs.
func (b *Baton) TakeBack(ctx context.Context, id, text string) error {
	_, err := b.withdraw(ctx, id, text, From{})
	return err
}

// Judge is a review typed by the person.
func (b *Baton) Judge(ctx context.Context, id, verdict, text string) error {
	if !slices.Contains(Verdicts, verdict) {
		return errors.New("Say approve or request_changes.")
	}
	_, err := b.review(ctx, id, verdict, text, From{})
	return err
}

// File is the content of a file that came with a message.
func (b *Baton) File(ctx context.Context, m *Msg, f File) ([]byte, error) {
	return b.box(m).Download(ctx, f.BlobID, f.Type)
}

// Late is what this person sent that nobody has reacted to for days.
func (b *Board) Late(me string) []*Msg { return b.late(me) }

// Silent is who has not reacted to it.
func (b *Board) Silent(m *Msg) []string {
	who, _ := b.silent(m)
	return who
}

// Heard is one notification for these messages, in the reader's words.
func Heard(msgs []*Msg, t *Team, b *Board, me string, say Say) (title, body string) {
	return popupText(msgs, t, b, me, say)
}
