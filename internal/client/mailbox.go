package client

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/reny1cao/baton/internal/jmap"
	. "github.com/reny1cao/baton/internal/wire"
)

// A Mailbox reads mail into messages and sends new ones. There are two: this
// person's own, and the team's shared record, which can only be read.

const cacheVersion = 5

// doneKeyword marks a handoff the person has dealt with, on all their computers.
const doneKeyword = "baton-done"

// heardKeyword marks what the person's AI has read. That does not mean that they
// have seen it themselves, and nobody is told so.
const heardKeyword = "baton-heard"

var emailProperties = []string{"id", "receivedAt", "sentAt", "keywords", "mailboxIds", "from", "subject", "messageId", "inReplyTo", "references", "headers", "textBody", "attachments", "bodyValues"}

type part struct {
	PartID string `json:"partId"`
	BlobID string `json:"blobId"`
	Name   string `json:"name"`
	Type   string `json:"type"`
	Size   int    `json:"size"`
}
type header struct{ Name, Value string }
type email struct {
	ID          string                            `json:"id"`
	ReceivedAt  string                            `json:"receivedAt"`
	SentAt      string                            `json:"sentAt"`
	Keywords    map[string]bool                   `json:"keywords"`
	MailboxIDs  map[string]bool                   `json:"mailboxIds"`
	Subject     string                            `json:"subject"`
	InReplyTo   []string                          `json:"inReplyTo"`
	References  []string                          `json:"references"`
	Headers     []header                          `json:"headers"`
	TextBody    []part                            `json:"textBody"`
	Attachments []part                            `json:"attachments"`
	BodyValues  map[string]struct{ Value string } `json:"bodyValues"`
}
type folders struct{ drafts, sent, trash string }

// verifiedSender is who really sent this. A teammate can put any address in
// From:, so only the Return-Path counts: the hub's setup makes the server stamp
// one on every message, from the login it was submitted with. A second one means
// the sender added their own, and the message is treated as nobody's. A message
// in Sent has none and is ours.
func verifiedSender(e *email, sent, me string) string {
	var paths []string
	for _, h := range e.Headers {
		if strings.EqualFold(h.Name, "return-path") {
			paths = append(paths, h.Value)
		}
	}
	if len(paths) == 1 {
		return strings.ToLower(strings.Trim(strings.TrimSpace(paths[0]), "<>"))
	}
	if len(paths) == 0 && sent != "" && e.MailboxIDs[sent] {
		return strings.ToLower(me)
	}
	return ""
}

func toMsg(e *email, sent, me string) *Msg {
	_, domain, _ := strings.Cut(me, "@")
	address := verifiedSender(e, sent, me)
	local, d, _ := strings.Cut(address, "@")
	from := ""
	if d == domain {
		from, _, _ = strings.Cut(local, "+")
	}
	m := &Msg{EID: e.ID, From: from, Address: address, Mine: address == strings.ToLower(me), ReceivedAt: e.ReceivedAt, Done: e.Keywords[doneKeyword], Heard: e.Keywords[heardKeyword], Begun: e.Keywords[begunKeyword]}
	m.Seen = m.Mine || e.Keywords["$seen"]
	// The mail server puts its own time on a message when it is written, and that is the same on every copy.
	if at, err := time.Parse(time.RFC3339, e.SentAt); err == nil {
		if at := at.UTC().Format(time.RFC3339); at < m.ReceivedAt {
			m.SentAt = at
		}
	}
	var env *Envelope
	for _, p := range e.Attachments {
		if p.Type == DataType && env == nil && p.PartID != "" {
			// The recorded sender and the claimed one must agree, or it is just mail.
			if env = Parse([]byte(e.BodyValues[p.PartID].Value)); env != nil && env.From != from {
				env = nil
			}
			continue
		}
		if p.BlobID != "" {
			if p.Name == "" {
				p.Name = "file"
			}
			m.Files = append(m.Files, File{Name: p.Name, Type: p.Type, Size: p.Size, BlobID: p.BlobID})
		}
	}
	if env == nil {
		env = plainMail(e, first(from, address), domain)
	}
	m.Env = *env
	if env.In == OwnAI && env.Origin != nil {
		m.Seen = e.Keywords["$seen"] // their AI wrote it, and not they
	}
	return m
}

var notID = regexp.MustCompile(`[^a-z0-9]`)

// plainMail is what someone wrote in an ordinary mail app. It stays in the conversation it answers.
func plainMail(e *email, from, domain string) *Envelope {
	id := notID.ReplaceAllString(strings.ToLower(e.ID), "")
	id = "m-" + strings.Repeat("0", max(0, 6-len(id))) + id[max(0, len(id)-12):]
	env := &Envelope{V: 1, ID: id, Kind: Note, At: e.ReceivedAt, From: from, To: []string{}, Thread: id}
	for _, m := range slices.Concat(e.InReplyTo, e.References) {
		if ref, ok := strings.CutSuffix(m, "@"+domain); ok && IDFormat.MatchString(ref) {
			env.Re, env.Thread = ref, ref
			if strings.HasPrefix(ref, "q-") {
				env.Kind = Answer
			}
			break
		}
	}
	title := Cut(e.Subject, 200)
	if title == "" {
		title = "(no subject)"
	}
	env.Packet = &Packet{Title: title}
	var body []string
	for _, p := range e.TextBody {
		body = append(body, e.BodyValues[p.PartID].Value)
	}
	env.Body = Cut(strings.TrimSpace(strings.Join(body, "\n")), 100_000)
	return env
}

type mailCache struct {
	V       int    `json:"v"`
	Address string `json:"address"`
	State   string `json:"state"`
	Msgs    []*Msg `json:"msgs"`
}

// cached is a mailbox as this computer last saw it, without asking the server.
func cached(path, address string) *mailCache {
	var c mailCache
	if readJSON(path, &c) != nil || c.V != cacheVersion || c.Address != address {
		return &mailCache{V: cacheVersion, Address: address}
	}
	return &c
}

type Mailbox struct {
	*jmap.Client
	address string // of the person reading, also in the shared record
	shared  bool
	path    string

	mu       sync.Mutex
	state    string
	msgs     map[string]*Msg
	folders  *folders
	identity string
	pages    string // where people read this in a browser
}

func newMailbox(c *jmap.Client, address, path string, shared bool) *Mailbox {
	b := &Mailbox{Client: c, address: address, path: path, shared: shared, msgs: map[string]*Msg{}}
	// The copy on disk is only a speed-up: delete it any time and it is rebuilt from the server.
	saved := cached(path, address)
	b.state = saved.State
	for _, m := range saved.Msgs {
		b.msgs[m.EID] = m
	}
	return b
}

// link is where a mail program can send its reader for the whole story, and to answer.
func (b *Mailbox) link(id string) string {
	if b.pages == "" {
		return ""
	}
	return "Read and answer: " + b.pages + "/m/" + id
}

func (b *Mailbox) setup(ctx context.Context) error {
	if b.folders != nil {
		return nil
	}
	if b.shared {
		b.folders = &folders{}
		return nil
	}
	var boxes struct{ List []struct{ ID, Role string } }
	var ids struct{ List []struct{ ID, Email string } }
	if err := b.Do(ctx, jmap.Call{Method: "Mailbox/get", Args: map[string]any{"ids": nil}, Out: &boxes}, jmap.Call{Method: "Identity/get", Args: map[string]any{"ids": nil}, Out: &ids}); err != nil {
		return err
	}
	role := map[string]string{}
	for _, x := range boxes.List {
		role[x.Role] = x.ID
	}
	for _, x := range ids.List {
		if strings.EqualFold(x.Email, b.address) {
			b.identity = x.ID
		}
	}
	f := &folders{role["drafts"], role["sent"], role["trash"]}
	if f.drafts == "" || f.sent == "" || b.identity == "" {
		return fmt.Errorf("The mailbox for %s has no Drafts or Sent folder, or cannot send.", b.address)
	}
	b.folders = f
	return nil
}

// Sync asks the server what changed and returns every message.
func (b *Mailbox) Sync(ctx context.Context) ([]*Msg, error) {
	msgs, _, err := b.look(ctx)
	return msgs, err
}

// look is Sync that also names the state of the mailbox at that moment.
func (b *Mailbox) look(ctx context.Context) ([]*Msg, string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.setup(ctx); err != nil {
		return nil, "", err
	}
	before := b.state
	for more := b.state != ""; more; {
		var c struct {
			Created, Updated, Destroyed []string
			NewState                    string
			HasMoreChanges              bool
		}
		err := b.Do(ctx, jmap.Call{Method: "Email/changes", Args: map[string]any{"sinceState": b.state}, Out: &c})
		if jmap.Is(err, "cannotCalculateChanges") {
			b.state = ""
			break
		}
		if err != nil {
			return nil, "", err
		}
		for _, id := range c.Destroyed {
			delete(b.msgs, id)
		}
		ids := slices.Concat(c.Created, c.Updated)
		slices.Sort(ids)
		if err := b.load(ctx, slices.Compact(ids)); err != nil {
			return nil, "", err
		}
		b.state, more = c.NewState, c.HasMoreChanges
	}
	if b.state == "" {
		clear(b.msgs)
		// Taken before listing, so mail arriving meanwhile is picked up next time.
		var now struct{ State string }
		if err := b.Do(ctx, jmap.Call{Method: "Email/get", Args: map[string]any{"ids": []string{}}, Out: &now}); err != nil {
			return nil, "", err
		}
		for at := 0; ; {
			var q struct{ IDs []string }
			if err := b.Do(ctx, jmap.Call{Method: "Email/query", Args: map[string]any{"sort": []any{map[string]any{"property": "receivedAt", "isAscending": true}}, "position": at, "limit": 200}, Out: &q}); err != nil {
				return nil, "", err
			}
			if len(q.IDs) == 0 {
				break
			}
			if err := b.load(ctx, q.IDs); err != nil {
				return nil, "", err
			}
			at += len(q.IDs)
		}
		b.state = now.State
	}
	if b.state != before {
		b.save()
	}
	return b.list(), b.state, nil
}

func (b *Mailbox) list() []*Msg {
	out := make([]*Msg, 0, len(b.msgs))
	for _, m := range b.msgs {
		out = append(out, m)
	}
	return out
}

func (b *Mailbox) load(ctx context.Context, ids []string) error {
	for some := range slices.Chunk(ids, 100) {
		var r struct {
			List     []*email
			NotFound []string
		}
		if err := b.Do(ctx, jmap.Call{Method: "Email/get", Args: map[string]any{"ids": some, "properties": emailProperties, "fetchAllBodyValues": true}, Out: &r}); err != nil {
			return err
		}
		for _, e := range r.List {
			if f := b.folders; (f.drafts != "" && e.MailboxIDs[f.drafts]) || (f.trash != "" && e.MailboxIDs[f.trash]) {
				delete(b.msgs, e.ID)
				continue
			}
			m := toMsg(e, b.folders.sent, b.address)
			m.Shared = b.shared
			b.msgs[e.ID] = m
		}
		for _, id := range r.NotFound {
			delete(b.msgs, id)
		}
	}
	return nil
}

func (b *Mailbox) save() {
	if b.path == "" {
		return // a browser's visit
	}
	data, _ := json.Marshal(mailCache{cacheVersion, b.address, b.state, b.list()})
	_ = writePrivate(b.path, data)
}

type attachment struct {
	name, kind string
	data       []byte
	blob       string // instead of data: a file that is on the server already
}

// compose makes the mail for a message, in one of the person's folders.
func (b *Mailbox) compose(ctx context.Context, env *Envelope, files []attachment, folder string, keywords map[string]bool) (mail map[string]any, address func([]string) []any, err error) {
	_, domain, _ := strings.Cut(b.address, "@")
	parts := []any{
		map[string]any{"type": "text/plain", "partId": "text"},
		map[string]any{"type": DataType, "partId": "data", "name": DataName, "disposition": "attachment"},
	}
	for _, f := range files {
		blob := f.blob
		if blob == "" {
			if blob, err = b.Upload(ctx, f.data, f.kind); err != nil {
				return nil, nil, err
			}
		}
		parts = append(parts, map[string]any{"type": f.kind, "name": f.name, "disposition": "attachment", "blobId": blob})
	}
	address = func(users []string) (out []any) {
		for _, u := range users {
			out = append(out, map[string]any{"email": u + "@" + domain})
		}
		return
	}
	data, err := Encode(env)
	if err != nil {
		return nil, nil, err
	}
	mail = map[string]any{
		"mailboxIds": map[string]bool{folder: true}, "keywords": keywords,
		"from": []any{map[string]any{"email": b.address}}, "to": address(env.To), "subject": env.Subject(), "messageId": []string{env.ID + "@" + domain},
		"bodyStructure": map[string]any{"type": "multipart/mixed", "subParts": parts},
		"bodyValues":    map[string]any{"text": map[string]any{"value": env.Render() + "\n\n--\n" + Join("\n", b.link(env.ID), "Sent with Baton ("+env.ID+")")}, "data": map[string]any{"value": string(data)}},
	}
	var refs []string
	for _, id := range slices.Compact([]string{env.Thread, env.Re}) {
		if id != "" && id != env.ID {
			refs = append(refs, id+"@"+domain)
		}
	}
	if len(refs) > 0 {
		mail["references"], mail["inReplyTo"] = refs, refs[len(refs)-1:]
	}
	if len(env.Cc) > 0 {
		mail["cc"] = address(env.Cc)
	}
	return mail, address, nil
}

type refusal struct{ Type, Description string }

// Keep puts a message in the person's own mailbox and sends it to nobody: what
// they and their AI tell each other. What it takes the place of goes.
func (b *Mailbox) Keep(ctx context.Context, env *Envelope, files []attachment, instead ...string) error {
	b.mu.Lock()
	err := b.setup(ctx)
	b.mu.Unlock()
	if err != nil {
		return err
	}
	mail, _, err := b.compose(ctx, env, files, b.folders.sent, map[string]bool{"$seen": env.Origin == nil})
	if err != nil {
		return err
	}
	var made struct{ NotCreated map[string]refusal }
	args := map[string]any{"create": map[string]any{"m": mail}}
	if len(instead) > 0 {
		args["destroy"] = instead
	}
	if err := b.Do(ctx, jmap.Call{Method: "Email/set", Args: args, Out: &made}); err != nil {
		return err
	}
	if no, bad := made.NotCreated["m"]; bad {
		return &jmap.Error{Type: no.Type, Message: "Not sent: " + first(no.Description, no.Type)}
	}
	return nil
}

// Send puts a message in Sent and hands it to the server in one request. also
// lists mailboxes that get a copy without being named in it.
func (b *Mailbox) Send(ctx context.Context, env *Envelope, files []attachment, also ...string) error {
	b.mu.Lock()
	err := b.setup(ctx)
	b.mu.Unlock()
	if err != nil {
		return err
	}
	mail, address, err := b.compose(ctx, env, files, b.folders.drafts, map[string]bool{"$draft": true, "$seen": true})
	if err != nil {
		return err
	}
	also = slices.Concat(env.Cc, also)
	var made struct {
		Created    map[string]struct{ ID string }
		NotCreated map[string]refusal
	}
	var sent struct{ NotCreated map[string]refusal }
	var arrived struct {
		List []struct {
			DeliveryStatus map[string]struct{ Delivered, SMTPReply string }
		}
	}
	f := b.folders
	err = b.Do(ctx,
		jmap.Call{Method: "Email/set", Args: map[string]any{"create": map[string]any{"m": mail}}, Out: &made},
		jmap.Call{Method: "EmailSubmission/set", Args: map[string]any{
			"create": map[string]any{"s": map[string]any{"identityId": b.identity, "emailId": "#m", "envelope": map[string]any{
				"mailFrom": map[string]any{"email": b.address}, "rcptTo": address(slices.Concat(env.To, also)),
			}}},
			"onSuccessUpdateEmail": map[string]any{"#s": map[string]any{"mailboxIds/" + f.drafts: nil, "mailboxIds/" + f.sent: true, "keywords/$draft": nil}},
		}, Out: &sent},
		// The server says "created" also when it refused the message for some or all of them.
		jmap.Call{Method: "EmailSubmission/get", Args: map[string]any{"ids": []string{"#s"}, "properties": []string{"deliveryStatus"}}, Out: &arrived})
	if err != nil {
		return err
	}
	problem, bad := made.NotCreated["m"]
	if !bad {
		problem, bad = sent.NotCreated["s"]
	}
	missed := map[string][]string{} // by reason
	n := 0
	for _, s := range arrived.List {
		for to, d := range s.DeliveryStatus {
			if d.Delivered == "no" {
				who, _, _ := strings.Cut(to, "@")
				if who == recordUser {
					who = "the team's shared record"
				}
				missed[whyRefused(d.SMTPReply)] = append(missed[whyRefused(d.SMTPReply)], who)
				n++
			}
		}
	}
	if !bad && n == 0 {
		return nil
	}
	if !bad {
		var say []string
		for why, who := range missed {
			slices.Sort(who)
			say = append(say, strings.Join(who, ", ")+" ("+why+")")
		}
		slices.Sort(say)
		if n < len(env.To)+len(also) {
			return &jmap.Error{Type: "partly", Message: "Sent as " + env.ID + ", but these did not get it: " + strings.Join(say, "; ") + ". Tell the user. Do not send it to everyone again: `baton resend` in a terminal gives it to those who missed it."}
		}
		problem = refusal{"refused", strings.Join(say, "; ")}
	}
	if id := made.Created["m"].ID; id != "" {
		_ = b.Do(ctx, jmap.Call{Method: "Email/set", Args: map[string]any{"destroy": []string{id}}})
	}
	return &jmap.Error{Type: problem.Type, Message: "Not sent: " + first(problem.Description, problem.Type)}
}

// Missed is a message that the server did not deliver to everyone.
type Missed struct {
	Msg *Msg
	To  []string
}

// Missed asks the server who did not get something this person sent.
func (b *Mailbox) Missed(ctx context.Context) ([]Missed, error) {
	msgs, err := b.Sync(ctx)
	if err != nil {
		return nil, err
	}
	sent := map[string]*Msg{}
	for _, m := range msgs {
		if m.Mine {
			sent[m.EID] = m
		}
	}
	missed := map[string][]string{}
	for at := 0; ; {
		var q struct{ IDs []string }
		if err := b.Do(ctx, jmap.Call{Method: "EmailSubmission/query", Args: map[string]any{"sort": []any{map[string]any{"property": "sentAt", "isAscending": true}}, "position": at, "limit": 200}, Out: &q}); err != nil {
			return nil, err
		}
		if len(q.IDs) == 0 {
			break
		}
		at += len(q.IDs)
		type submission struct {
			ID, EmailID    string
			DeliveryStatus map[string]struct{ Delivered string }
		}
		var r struct{ List []submission }
		if err := b.Do(ctx, jmap.Call{Method: "EmailSubmission/get", Args: map[string]any{"ids": q.IDs, "properties": []string{"id", "emailId", "deliveryStatus"}}, Out: &r}); err != nil {
			return nil, err
		}
		slices.SortFunc(r.List, func(x, y submission) int {
			return slices.Index(q.IDs, x.ID) - slices.Index(q.IDs, y.ID)
		})
		for _, s := range r.List {
			for to, d := range s.DeliveryStatus {
				// Sent again since, it may have arrived.
				rest := slices.DeleteFunc(missed[s.EmailID], func(x string) bool { return x == to })
				if d.Delivered == "no" {
					rest = append(rest, to)
				}
				missed[s.EmailID] = rest
			}
		}
	}
	var out []Missed
	for id, to := range missed {
		if m := sent[id]; m != nil && len(to) > 0 {
			slices.Sort(to)
			out = append(out, Missed{m, to})
		}
	}
	slices.SortFunc(out, func(x, y Missed) int {
		return strings.Compare(x.Msg.ReceivedAt+x.Msg.Env.At, y.Msg.ReceivedAt+y.Msg.Env.At)
	})
	return out, nil
}

// Resend gives these to the people who missed them. Whoever already has one
// sees no second one, because the message keeps its id.
func (b *Mailbox) Resend(ctx context.Context, missed []Missed) error {
	for some := range slices.Chunk(missed, 50) {
		create := map[string]any{}
		for i, m := range some {
			var to []any
			for _, a := range m.To {
				to = append(to, map[string]any{"email": a})
			}
			create[fmt.Sprint("s", i)] = map[string]any{"identityId": b.identity, "emailId": m.Msg.EID, "envelope": map[string]any{"mailFrom": map[string]any{"email": b.address}, "rcptTo": to}}
		}
		if err := b.Do(ctx, jmap.Call{Method: "EmailSubmission/set", Args: map[string]any{"create": create}}); err != nil {
			return err
		}
	}
	return nil
}

func whyRefused(reply string) string {
	switch {
	case strings.Contains(reply, "ate limit"):
		return "too many messages from you in the last hour"
	case strings.Contains(reply, "does not exist"):
		return "no mailbox"
	}
	return "the server said: " + Cut(reply, 200)
}

// Mark sets a keyword on messages in this person's own mailbox, on all their computers.
func (b *Mailbox) Mark(ctx context.Context, msgs []*Msg, keyword string) error {
	return b.mark(ctx, msgs, keyword, true)
}

func (b *Mailbox) mark(ctx context.Context, msgs []*Msg, keyword string, on bool) error {
	flag := func(m *Msg) *bool {
		return map[string]*bool{"$seen": &m.Seen, doneKeyword: &m.Done, heardKeyword: &m.Heard, begunKeyword: &m.Begun}[keyword]
	}
	update := map[string]any{}
	for _, m := range msgs {
		if !m.Shared && *flag(m) != on {
			update[m.EID] = map[string]any{"keywords/" + keyword: map[bool]any{true: true}[on]}
		}
	}
	if len(update) == 0 {
		return nil
	}
	if err := b.Do(ctx, jmap.Call{Method: "Email/set", Args: map[string]any{"update": update}}); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for id := range update {
		if m := b.msgs[id]; m != nil {
			changed := *m // others may be reading the old one
			*flag(&changed) = on
			b.msgs[id] = &changed
		}
	}
	b.save()
	return nil
}

// merge puts a person's own mail and the team's record together. For project
// messages the record decides the order and the content, so everybody works out
// the same state. The person's own copy says whether they have read it.
func merge(own, record []*Msg) []*Msg {
	mine := make(map[string]*Msg, len(own))
	for _, m := range own {
		if old := mine[m.Env.ID]; old == nil || m.ReceivedAt < old.ReceivedAt {
			mine[m.Env.ID] = m
		}
	}
	out := make([]*Msg, 0, len(own)+len(record))
	taken := map[string]bool{}
	for _, r := range record {
		if r.From == "" {
			continue
		}
		m := *r
		// What was said before this person joined is history, not news.
		m.Seen = true
		if o := mine[r.Env.ID]; o != nil && o.From == r.From {
			m.EID, m.Seen, m.Heard, m.Begun, m.Done, m.Files, m.Shared = o.EID, o.Seen, o.Heard, o.Begun, o.Done, o.Files, false
		}
		// An id that someone else used before does not hide this person's own message.
		taken[r.Env.ID] = mine[r.Env.ID] == nil || mine[r.Env.ID].From == r.From
		out = append(out, &m)
	}
	for _, m := range own {
		if !taken[m.Env.ID] {
			out = append(out, m)
		}
	}
	return out
}
