package client

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"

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
	// Who they know, and the projects they are in.
	Team func() *Team
	// What was said in these, and a file that came with it.
	Past func(ctx context.Context) ([]*Msg, error)
	Kept func(ctx context.Context, m *Msg, f File) ([]byte, error)
	// Begins a project.
	Begins func(r Room) error
	// Lets only one person take work, or take it back.
	Claim func(id, holder string, back bool) error
}

func Visiting(v Visit) *Baton {
	b := &Baton{
		Config: &Config{URL: v.URL, User: v.User, Address: v.Address}, auth: jmap.Basic(v.Address, v.Password),
		recent: map[string]sent{}, offered: map[string]bool{}, directory: v.Team, claims: v.Claim, begins: v.Begins, past: v.Past, kept: v.Kept,
	}
	b.mailbox = newMailbox(&jmap.Client{Base: v.URL, Auth: b.auth, Using: jmap.MailUsing, HTTP: v.HTTP}, v.Address, "", false)
	b.mailbox.pages = v.Pages
	return b
}

// Record is the mailbox that has a copy of everything said in any project. Only the Baton server reads it.
func Record(c *jmap.Client, address string) *Mailbox { return newMailbox(c, address, "", true) }

// Mail is somebody's own mailbox.
func Mail(c *jmap.Client, address string) *Mailbox { return newMailbox(c, address, "", false) }

func (b *Board) Search(words string) []*Msg { return b.search(words, 300) }
func (b *Board) TakenBack(id string) *Msg   { return b.withdrawn[id] }

// File is the content of a file that came with a message.
func (b *Baton) File(ctx context.Context, m *Msg, f File) ([]byte, error) {
	if m.Shared {
		return b.kept(ctx, m, f)
	}
	return b.mailbox.Download(ctx, f.BlobID, f.Type)
}

// Upload puts a file on the mail server, to go with a message that is still being
// written. What must not leave is stopped here, as in every message.
func (b *Baton) Upload(ctx context.Context, name string, data []byte) (*File, error) {
	if IsSecretFile(name) {
		return nil, fmt.Errorf("Not sent: %s usually holds credentials.", name)
	}
	if len(data) > maxBytes {
		return nil, errors.New("The files are over 20 MB together. Share a link instead. Nothing was sent.")
	}
	if !bytes.Contains(data[:min(len(data), 8000)], []byte{0}) {
		if err := NoSecret(string(data), name, b.allow); err != nil {
			return nil, err
		}
	}
	kind := fileType(name)
	blob, err := b.mailbox.Upload(ctx, data, kind)
	if err != nil {
		return nil, err
	}
	return &File{Name: name, Type: kind, Size: len(data), BlobID: blob}, nil
}
