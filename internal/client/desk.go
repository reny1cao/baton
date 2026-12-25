package client

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	. "github.com/reny1cao/baton/internal/wire"
)

// Desk is what the app in the menu bar or beside the clock has to know. The words
// come from the hub, in the reader's language, and so does the page it shows.
type Desk struct {
	Mark  string     `json:"mark"`  // of all of this, to ask only for something else
	Count int        `json:"count"` // what the red numbers in the list come to
	Rings []DeskRing `json:"rings"` // those of them that make a sound
	// Messages of this person that an AI should start with, see begin.go.
	Begins []string `json:"begins,omitempty"`
}
type DeskRing struct {
	ID      string   `json:"id"` // of the message
	Talk    string   `json:"talk"`
	Title   string   `json:"title"`
	Body    string   `json:"body"`
	Options []string `json:"options,omitempty"` // what a stopped AI offers to choose from
}

// deskApp is what the app does on every system. What each has of its own is behind on.
type deskApp struct {
	b        *Baton
	password string
	zh       bool
	on       tray

	mu  sync.Mutex
	now Desk
}

// tray is an icon with a number, a window that hangs on it, and notifications.
// All of it may be called from anywhere.
type tray interface {
	count(n int)                 // -1 without a connection: nobody knows
	ring(r DeskRing)             // a notification, with a sound
	keep(yes func(string) bool)  // the other notifications are gone from the system's list
	looking() bool               // the window is open
	idle() time.Duration         // since anybody touched this computer
	back()                       // there is a connection
	signedOut(title, how string) // and this app has nothing more to do
}

// The window is as large as a phone, for the same page.
const deskWidth, deskHeight = 400, 620

func newDesk(zh bool) (*deskApp, error) {
	b, err := Load()
	if err != nil {
		return nil, err
	}
	password, err := LoadPassword(b.Config.Address)
	return &deskApp{b: b, password: password, zh: zh}, err
}

func (d *deskApp) say(en, zh string) string {
	if d.zh {
		return zh
	}
	return en
}

// login is the cookie that makes this computer's window signed in, as the computer is.
func (d *deskApp) login() string {
	return base64.StdEncoding.EncodeToString([]byte(d.b.Config.Address + ":" + d.password))
}

// talkPath is the address of a conversation, or of the list.
func talkPath(talk string) string {
	if talk == "" {
		return "/"
	}
	return "/c/" + strings.Join(each(strings.Split(talk, "/"), url.PathEscape), "/")
}

// follow keeps the number right and rings, until this computer is signed out.
func (d *deskApp) follow(ctx context.Context) {
	mark, wait, news := "", 2*time.Second, make(chan bool, 1)
	go d.startAIs(ctx, news)
	for ctx.Err() == nil {
		// It tells the person from here on, and the AI tools stay silent, see lead.
		if data, _ := os.ReadFile(lockPath()); string(data) != fmt.Sprint(os.Getpid()) {
			_ = writePrivate(lockPath(), []byte(fmt.Sprint(os.Getpid())))
		}
		_ = os.Chtimes(lockPath(), time.Now(), time.Now())
		var now Desk
		soon, cancel := context.WithTimeout(ctx, 45*time.Second)
		err := d.b.Hub.Call(soon, "GET", fmt.Sprintf("/api/now?lang=%s&idle=%d&seen=%s", d.say("en", "zh"), int(d.on.idle().Seconds()), url.QueryEscape(mark)), nil, &now)
		cancel()
		var hub *HubError
		if errors.As(err, &hub) && (hub.Status == 401 || hub.Status == 403) {
			d.on.count(-1)
			d.on.signedOut(d.say("This computer is signed out.", "这台电脑已退出登录"),
				d.say("Your messages are safe. To come back in, open Baton where you are still signed in, choose “Use it on a computer too” in its menu, and open that link here.",
					"你的消息都还在。想重新登录：在还登录着的设备上打开 Baton，在菜单里选“在电脑上也用”，再在这里打开那个链接。"))
			return // trying a dead password again could lock out everyone at this address
		}
		if err != nil {
			d.on.count(-1)
			mark = ""
			select {
			case <-ctx.Done():
			case <-time.After(wait):
			}
			wait = min(wait*2, time.Minute)
			continue
		}
		wait, mark = 2*time.Second, now.Mark
		d.mu.Lock()
		d.now = now
		d.mu.Unlock()
		d.on.count(now.Count)
		d.on.back()
		if len(now.Begins) > 0 {
			select {
			case news <- true:
			default:
			}
		}
		d.ring(false)
	}
}

// ring shows what is new. Somebody who has the window open may be looking at that
// very conversation: then it is seen in a moment, and nothing rings.
func (d *deskApp) ring(sure bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	waits := each(d.now.Rings, func(r DeskRing) string { return r.ID })
	keys := unshown(slices.Clone(waits)...)
	fresh := slices.DeleteFunc(slices.Clone(d.now.Rings), func(r DeskRing) bool { return !slices.Contains(keys, r.ID) })
	if len(fresh) > 0 && !sure && d.on.looking() {
		time.AfterFunc(1200*time.Millisecond, func() { d.ring(true) })
		return
	}
	count := d.now.Count
	d.on.keep(func(id string) bool {
		return slices.Contains(waits, id) || strings.HasPrefix(id, "not-") || id == "many" && count > 0
	})
	markShown(keys)
	if c, err := LoadConfig(); err != nil || c.Quiet() {
		return
	}
	if len(fresh) > 3 { // after a holiday it must not be fifty
		fresh = []DeskRing{{ID: "many", Title: fmt.Sprintf(d.say("%d new messages", "%d 条新消息"), len(fresh)), Body: strings.Join(each(fresh[len(fresh)-3:], func(r DeskRing) string {
			return r.Title + d.say(": ", "：") + Cut(oneLine(r.Body), 100)
		}), "\n")}}
	}
	for _, r := range fresh {
		d.on.ring(r)
	}
}

// answer sends what was written in a notification, or the option that was picked there.
func (d *deskApp) answer(r DeskRing, text string, picked bool) {
	if text = strings.TrimSpace(text); text == "" {
		return
	}
	id := NewID(Note)
	body := map[string]any{"id": id, "c": r.Talk, "x": text, "seen": r.ID}
	if picked {
		body["picks"] = r.ID
	}
	for wait := time.Second; ; wait *= 2 {
		err := d.b.Hub.Call(context.Background(), "POST", "/api/send", body, nil)
		if err == nil {
			return
		}
		var no *HubError
		if errors.As(err, &no) && no.Status < 500 || wait > 30*time.Second {
			d.on.ring(DeskRing{ID: "not-" + id, Talk: r.Talk, Title: d.say("Not sent", "没有发出去"), Body: text})
			return
		}
		time.Sleep(wait) // the same id again: it cannot arrive twice
	}
}

// outside is what belongs in another program: the browser, the mail app or Claude Code.
func (d *deskApp) outside(to string) (yes, home bool) {
	u, err := url.Parse(to)
	at, _ := url.Parse(d.b.Config.URL)
	if err != nil {
		return false, false
	}
	return slices.Contains([]string{"https", "http", "mailto", "claude-cli"}, u.Scheme) && (u.Host != at.Host || u.Scheme != at.Scheme), u.Host == at.Host && u.Scheme == at.Scheme
}

// notePage is what the window shows when the hub's own page cannot be.
func notePage(title, body string) string {
	return `<!doctype html><meta name="color-scheme" content="light dark"><body style="font:15px/1.5 -apple-system,Segoe UI Variable Text,Segoe UI,Microsoft YaHei UI,sans-serif;height:92vh;margin:0;padding:0 40px;display:grid;place-content:center;text-align:center;text-wrap:balance;cursor:default"><h1 style="font-size:20px;margin:0 0 6px">` + title + `</h1><p style="margin:0;opacity:.6">` + body + `</p>`
}
