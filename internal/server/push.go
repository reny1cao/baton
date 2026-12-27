package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"

	"github.com/reny1cao/baton/internal/client"
	"github.com/reny1cao/baton/internal/jmap"
	"github.com/reny1cao/baton/internal/wire"
)

// Notifications on a phone, or in a browser that is closed: Web Push. The hub
// watches the mailbox of whoever asked for them, and sends what is new through
// the service of the phone's maker. That service sees when something is sent,
// and not what: only the phone can read it.

// pushHosts are where browsers get their notifications from. The address comes
// from a browser, and the hub must not be sent anywhere else with it.
var pushHosts = []string{"fcm.googleapis.com", "updates.push.services.mozilla.com", ".push.services.mozilla.com", ".push.apple.com", ".notify.windows.com"}

type subscriber struct {
	webpush.Subscription
	User   string `json:"user"`
	Lang   string `json:"lang"`
	Device string `json:"device"`
	// The device's own login, to read its mailbox. It ends when the device is removed.
	Auth string `json:"login"`
	IP   string `json:"ip"`
}

type pusher struct {
	h     *Hub
	http  *http.Client
	hosts []string
	known time.Duration // how long to wait first for a service to know an address that it has just given

	mu    sync.Mutex // guards what follows
	saved struct {
		Private string              `json:"private"`
		Public  string              `json:"public"`
		Subs    []subscriber        `json:"subscribers"`
		Told    map[string][]string `json:"told"` // by user, so that nothing is said twice
	}
	watching map[string]context.CancelFunc
}

func newPusher(h *Hub) (*pusher, error) {
	p := &pusher{h: h, http: &http.Client{Timeout: 20 * time.Second, CheckRedirect: jmap.NoRedirects}, hosts: pushHosts, known: time.Second, watching: map[string]context.CancelFunc{}}
	data, err := os.ReadFile(p.path())
	if err == nil {
		err = json.Unmarshal(data, &p.saved)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%s: %w", p.path(), err)
	}
	if p.saved.Told == nil {
		p.saved.Told = map[string][]string{}
	}
	return p, nil
}

func (p *pusher) path() string { return filepath.Join(p.h.o.Data, "push.json") }

// save needs p.mu.
func (p *pusher) save() error {
	data, err := json.Marshal(p.saved)
	if err != nil {
		return err
	}
	return put(p.path(), data, 0o600)
}

// key is what a browser needs to know who may send it something. It is made once.
func (p *pusher) key() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.saved.Public == "" {
		private, public, err := webpush.GenerateVAPIDKeys()
		if err != nil {
			return ""
		}
		p.saved.Private, p.saved.Public = private, public
		if err := p.save(); err != nil {
			log.Printf("push.json: %v", err)
			p.saved.Private, p.saved.Public = "", ""
		}
	}
	return p.saved.Public
}

// start watches for everyone who asked before the hub was restarted.
func (p *pusher) start(ctx context.Context) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, s := range p.saved.Subs {
		p.watch(ctx, s.User)
	}
}

// watch needs p.mu.
func (p *pusher) watch(ctx context.Context, user string) {
	if p.watching[user] != nil {
		return
	}
	ctx, stop := context.WithCancel(ctx)
	p.watching[user] = stop
	go func() {
		p.listen(ctx, user)
		p.mu.Lock()
		defer p.mu.Unlock()
		stop()
		delete(p.watching, user)
		// Someone may have asked again at the very moment this ended.
		if ctx.Err() == nil && slices.ContainsFunc(p.saved.Subs, func(s subscriber) bool { return s.User == user }) {
			p.watch(context.WithoutCancel(ctx), user)
		}
	}()
}

func (p *pusher) of(user string) []subscriber {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(p.saved.Subs), func(s subscriber) bool { return s.User != user })
}

func (p *pusher) drop(gone func(subscriber) bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := len(p.saved.Subs)
	if p.saved.Subs = slices.DeleteFunc(p.saved.Subs, gone); len(p.saved.Subs) != n {
		_ = p.save()
	}
}

// A computer that somebody uses shows a notification too. The phone waits this
// long, and stays silent if the person has read it by then.
// An open page may have shown it already, and says so within a moment.
const (
	patience = time.Minute
	glance   = 3 * time.Second
)

func (p *pusher) listen(ctx context.Context, user string) {
	noticed := map[string]time.Time{}
	pause := func(d time.Duration) {
		select {
		case <-ctx.Done():
		case <-time.After(d):
		}
	}
	for ctx.Err() == nil {
		subs := p.of(user)
		if len(subs) == 0 {
			return
		}
		login := subs[0]
		b, err := p.h.visit(user, login.Auth, login.IP)
		var board *client.Board
		if err == nil {
			board, err = b.Board(ctx)
		}
		if jmap.Is(err, "auth") {
			p.drop(func(s subscriber) bool { return s.Auth == login.Auth }) // that device was removed
			continue
		}
		if err != nil {
			pause(10 * time.Second)
			continue
		}
		wait := time.Minute
		if fresh := p.untold(user, board.Rings(user, p.h.circle(user))); len(fresh) > 0 {
			hold := time.Duration(0)
			if p.h.live.watching(user) {
				hold = glance
			}
			if p.h.atComputer(user) {
				hold = patience
			}
			if hold > 0 {
				full := hold
				hold = 0
				for _, x := range fresh {
					if _, ok := noticed[x.Env.ID]; !ok {
						noticed[x.Env.ID] = time.Now()
					}
					hold = max(hold, full-time.Since(noticed[x.Env.ID]))
				}
			}
			if hold <= 0 {
				clear(noticed)
				p.tell(user, fresh)
				p.send(ctx, user, board, fresh)
			} else {
				wait = min(wait, hold)
			}
		}
		b.WaitAfter(ctx, wait, board)
	}
}

func (p *pusher) untold(user string, rings []*wire.Msg) []*wire.Msg {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.DeleteFunc(rings, func(m *wire.Msg) bool { return slices.Contains(p.saved.Told[user], m.Env.ID) })
}

func (p *pusher) tell(user string, rings []*wire.Msg) {
	p.mu.Lock()
	defer p.mu.Unlock()
	all := p.saved.Told[user]
	for _, m := range rings {
		all = append(all, m.Env.ID)
	}
	p.saved.Told[user] = all[max(0, len(all)-1000):]
	_ = p.save()
}

// notification is what a phone shows. Safari reads it by itself, thanks to the
// number in front. Elsewhere the page's worker reads the same thing.
type notification struct {
	WebPush      int    `json:"web_push"`
	Badge        string `json:"app_badge,omitempty"`
	Notification struct {
		Title    string `json:"title"`
		Body     string `json:"body"`
		Navigate string `json:"navigate"`
		Tag      string `json:"tag,omitempty"`
		Lang     string `json:"lang"`
		// For the page's worker, where a notification can be answered in place.
		Data answering `json:"data"`
	} `json:"notification"`
}

type answering struct {
	Me   string `json:"me,omitempty"`
	Talk string `json:"talk,omitempty"`
	ID   string `json:"id,omitempty"`
	// What the button says, and what is said when the answer could not be sent.
	Reply  string `json:"reply,omitempty"`
	Failed string `json:"failed,omitempty"`
	Later  string `json:"later,omitempty"`
}

func (p *pusher) note(lang, title, body, to, tag string, badge int) notification {
	n := notification{WebPush: 8030, Badge: strconv.Itoa(max(0, badge))}
	n.Notification.Title, n.Notification.Body, n.Notification.Navigate, n.Notification.Tag, n.Notification.Lang = title, wire.Cut(body, 500), p.h.o.PublicURL+to, tag, lang
	return n
}

func (p *pusher) send(ctx context.Context, user string, board *client.Board, rings []*wire.Msg) {
	team := p.h.circle(user)
	at := slices.IndexFunc(team.Members, func(m client.Member) bool { return m.User == user })
	if at < 0 {
		return
	}
	for _, s := range p.of(user) {
		l := p.h.conversations(&view{Lang: s.Lang, Me: &team.Members[at], people: team.Members, numbers: p.h.numbers()}, board)
		title, body := board.HeardAll(rings, team, user, l.v.say)
		to, tag, data := "/", "many", answering{}
		last := rings[len(rings)-1]
		if talk := board.TalkOf(last, user, team); !slices.ContainsFunc(rings, func(m *wire.Msg) bool { return board.TalkOf(m, user, team) != talk }) {
			to, tag = client.DeskRing{ID: rings[0].Env.ID, Talk: talk}.Path(), talk // one conversation has one notification
			data = answering{Me: user, Talk: talk, ID: last.Env.ID, Reply: l.v.say("Reply"), Failed: l.v.say("Not sent"), Later: l.v.say("Not sent yet. It goes out when you open Baton.")}
		}
		n := p.note(s.Lang, title, body, to, tag, l.count())
		n.Notification.Data = data
		go p.deliver(ctx, s, n)
	}
}

// joined tells whoever invited someone that they came.
func (p *pusher) joined(by, user, name string) {
	for _, s := range p.of(by) {
		go p.deliver(context.Background(), s, p.note(s.Lang, translate(s.Lang, "%s is on Baton now", name), translate(s.Lang, "You can write to them now."), place(user), "joined-"+user, 0))
	}
}

// device tells someone that one more device can read their mail.
func (p *pusher) device(user, name string) {
	for _, s := range p.of(user) {
		go p.deliver(context.Background(), s, p.note(s.Lang, translate(s.Lang, "%s can now open Baton as you", name), translate(s.Lang, "Not you? Remove it under People and devices."), "/team", "device-"+name, 0))
	}
}

func (p *pusher) allowed(endpoint string) bool {
	u, err := url.Parse(endpoint)
	return err == nil && u.Scheme == "https" && u.User == nil && slices.ContainsFunc(p.hosts, func(h string) bool {
		return u.Host == h || strings.HasPrefix(h, ".") && strings.HasSuffix(u.Host, h)
	})
}

var errGone = errors.New("This browser no longer takes notifications.")

func (p *pusher) deliver(ctx context.Context, s subscriber, n notification) error {
	data, err := json.Marshal(n)
	if err != nil {
		return err
	}
	for wait := 5 * time.Second; ; wait *= 4 {
		p.mu.Lock()
		o := &webpush.Options{
			HTTPClient: p.http, Subscriber: contact(p.h.o.PublicURL), TTL: 3 * 24 * 3600, Urgency: webpush.UrgencyHigh,
			VAPIDPublicKey: p.saved.Public, VAPIDPrivateKey: p.saved.Private,
		}
		p.mu.Unlock()
		res, err := webpush.SendNotificationWithContext(ctx, data, &s.Subscription, o)
		status := 0
		if err == nil {
			status = res.StatusCode
			_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 10_000))
			res.Body.Close()
		}
		switch {
		case status/100 == 2:
			return nil
		case status == 404 || status == 410:
			// The person turned it off, or the browser is gone.
			p.drop(func(x subscriber) bool { return x.Endpoint == s.Endpoint })
			return errGone
		case status != 0 && status != 429 && status < 500 || wait > 2*time.Minute:
			log.Printf("push: the service answered %d (%v)", status, err)
			return fmt.Errorf("The notification service answered %d.", status)
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// contact is where a push service can find who sends. It wants an https address.
func contact(public string) string {
	if strings.HasPrefix(public, "https://") {
		return public
	}
	return "https://github.com/reny1cao/baton"
}

// subscribe turns notifications on or off for the browser that asks.
func (h *Hub) subscribe(w http.ResponseWriter, r *http.Request, v *view, auth string) error {
	s := subscriber{User: v.Me.User, Lang: v.Lang, Auth: auth, IP: h.clientIP(r), Device: thisDevice(r)}
	if json.NewDecoder(r.Body).Decode(&s.Subscription) != nil || !h.push.allowed(s.Endpoint) {
		return refuse(400, "This browser gave an address for notifications that Baton does not know.")
	}
	p := h.push
	if r.Method == "DELETE" {
		p.drop(func(x subscriber) bool { return x.Endpoint == s.Endpoint && x.User == s.User })
		answer(w, 200, map[string]bool{"on": false})
		return nil
	}
	b, err := h.visit(s.User, auth, s.IP)
	if err != nil {
		return err
	}
	board, err := b.Board(r.Context())
	if err != nil {
		return err
	}
	// A test, at once: this is the moment to find out that it does not work.
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	for wait := p.known; ; wait *= 2 {
		err := p.deliver(ctx, s, p.note(s.Lang, v.say("Notifications are on"), v.say("This is how a new message looks."), "/", "on", 0))
		if err == nil {
			break
		}
		// Google has answered so about an address that it had given out a moment before.
		if err != errGone {
			return refuse(502, "%s", err.Error())
		} else if wait > 4*p.known {
			return refuse(410, "%s", err.Error())
		}
		log.Printf("push: the service does not know an address that is new, again in %v", wait)
		time.Sleep(wait)
	}
	if len(p.of(s.User)) == 0 {
		p.tell(s.User, board.Rings(s.User, h.circle(s.User))) // what is there already is on the page
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.saved.Subs = slices.DeleteFunc(p.saved.Subs, func(x subscriber) bool { return x.Endpoint == s.Endpoint })
	p.saved.Subs = append(p.saved.Subs, s)
	if err := p.save(); err != nil {
		return err
	}
	p.watch(context.Background(), s.User)
	answer(w, 200, map[string]bool{"on": true})
	return nil
}
