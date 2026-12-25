package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/reny1cao/baton/internal/client"
	"github.com/reny1cao/baton/internal/wire"
)

// What the app in the menu bar shows. It is worked out here, so that it says the
// same as the pages and the phone, in the same words, and the app stays simple.

// now answers GET /api/now. With ?seen=MARK it waits until there is something
// else to say than what had that mark, for half a minute at most.
func (h *Hub) now(r *http.Request, me *client.Member) (any, error) {
	v := h.view(r, me)
	if lang := r.URL.Query().Get("lang"); lang != "" {
		v.Lang = map[bool]string{true: "zh", false: "en"}[strings.HasPrefix(lang, "zh")]
	}
	b, err := h.visit(me.User, r.Header.Get("Authorization"), h.clientIP(r))
	if err != nil {
		return nil, err
	}
	// While it waits here this computer tells the person, so the phone may hold back.
	h.mu.Lock()
	h.listen[me.User]++
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.heard[me.User] = time.Now()
		if h.listen[me.User]--; h.listen[me.User] <= 0 {
			delete(h.listen, me.User)
		}
	}()
	for again := false; ; again = true {
		board, err := b.Board(r.Context())
		if err != nil {
			return nil, err
		}
		out, next := v.desk(board, h.team(), time.Now())
		if again || out.Mark != r.URL.Query().Get("seen") {
			return out, nil
		}
		wait := 25 * time.Second
		if !next.IsZero() {
			wait = min(wait, max(time.Second, time.Until(next)))
		}
		b.WaitAfter(r.Context(), wait, board)
	}
}

func (v *view) desk(b *client.Board, team *client.Team, at time.Time) (client.Desk, time.Time) {
	now := b.Now(v.Me.User, at)
	d := client.Desk{Count: len(now.Things), Later: len(now.Later), Rings: []client.DeskRing{}, Waits: []string{}}
	for i, t := range now.Things {
		d.Waits = append(d.Waits, t.ID)
		if i > 0 {
			continue
		}
		x := v.thing(t, b, team)
		// The name people use, for there is little room.
		d.Title = strings.Replace(x.What, x.Who.Name, x.Who.First, 1)
		d.About = x.Title
		if since, err := time.Parse(time.RFC3339, t.Msg.ReceivedAt); err == nil {
			if days := int(at.Sub(since).Hours() / 24); days == 1 {
				d.Age = v.say("1 day")
			} else if days > 1 {
				d.Age = v.say("%d days", days)
			}
		}
	}
	say := func(key, id string, m *wire.Msg) {
		title, body := client.Heard([]*wire.Msg{m}, team, b, v.Me.User, v.say)
		d.Rings = append(d.Rings, client.DeskRing{Key: key, ID: id, Title: title, Body: body})
	}
	for _, x := range b.Rings(v.Me.User, at) {
		say(x.Key, x.ID, x.Msg)
	}
	for _, m := range b.Late(v.Me.User) {
		who := strings.Join(each(b.Silent(m), v.name), v.say(", "))
		what := map[bool]string{true: "%s has not answered yet", false: "%s has not picked it up yet"}[m.Env.Kind == wire.Question]
		d.Rings = append(d.Rings, client.DeskRing{Key: "late:" + m.Env.ID, ID: m.Env.ID, Title: v.say(what, who), Body: v.row(m, b, team).Title})
	}
	d.Many = v.say("%d things wait for you", d.Count)
	data, _ := json.Marshal(d)
	d.Mark = sha(string(data))[:12]
	return d, now.Next()
}
