package client

import (
	"testing"
	"time"

	. "github.com/reny1cao/baton/internal/wire"
)

func ids(all []Thing) (out []string) {
	for _, t := range all {
		out = append(out, t.ID)
	}
	return
}

func TestWhatWaitsStaysUntilItIsDealtWith(t *testing.T) {
	now := time.Now()
	me := []string{"dana"}
	h := msg("alex", Handoff, Envelope{To: me, Packet: packet("Retry")})
	q := msg("renyi", Question, Envelope{To: me, Body: "Which bank?"})
	a := assigned() // dana reviews what alex does
	ready := status("alex", api, "done")
	mine := assigned(Task{ID: "t-bbbbbbbb", Title: "Page", Owner: "dana", Reviewer: "alex"})
	b := as("dana", h, q, a, ready, mine)
	same(t, ids(b.Now("dana", now).Things), []string{q.Env.ID, api, h.Env.ID, "t-bbbbbbbb"}, "whoever stands still comes first")

	// Reading changes nothing, and neither does time.
	for _, m := range []*Msg{h, q, a, ready, mine} {
		m.Seen = true
	}
	h.ReceivedAt = now.Add(-90 * 24 * time.Hour).UTC().Format(time.RFC3339)
	h.SentAt = h.ReceivedAt
	same(t, len(as("dana", h, q, a, ready, mine).Now("dana", now).Things), 4)

	// Dealing with it does.
	b = as("dana", h, q, a, ready, mine, msg("dana", Answer, Envelope{Re: q.Env.ID, Body: "Any"}), verdict("dana", api, "approve"), msg("dana", Claim, Envelope{Re: h.Env.ID}), status("dana", "t-bbbbbbbb", "in_progress"))
	same(t, len(b.Now("dana", now).Things), 0)

	// Work that came back with changes to make waits again.
	b = as("alex", a, ready, verdict("dana", api, "request_changes"))
	same(t, ids(b.Now("alex", now).Things), []string{api})
}

func TestOnlyWhatNeedsSomeoneMakesASound(t *testing.T) {
	now := time.Now()
	q := msg("dana", Question, Envelope{To: []string{"alex"}, Body: "When?"})
	all := []*Msg{
		assigned(), msg("dana", Claim, Envelope{Re: api}), msg("renyi", Share, Envelope{Project: "p", Share: &ShareInfo{Type: "research"}, Packet: packet("Findings")}),
		msg("renyi", Note, Envelope{To: []string{"dana"}, Body: "The server moved"}), q, msg("alex", Answer, Envelope{To: []string{"dana"}, Re: q.Env.ID, Body: "Friday"}),
	}
	b := as("dana", all...)
	var rings []Kind
	for _, r := range b.Rings("dana", now) {
		rings = append(rings, r.Msg.Env.Kind)
	}
	same(t, rings, []Kind{Answer})
	// What was said to them is there to read, silently. What the team did is not waiting at all.
	same(t, len(b.Now("dana", now).Things), 2)
	same(t, b.Meanwhile("dana", now)[0].Env.Kind, Share)
}

func TestWhatWasPutOffComesBack(t *testing.T) {
	now := time.Now()
	h := msg("alex", Handoff, Envelope{To: []string{"renyi"}, Packet: packet("Retry")})
	h.Seen, h.Later = true, map[string]int64{h.Env.ID: now.Add(time.Hour).Unix()}
	b := as("renyi", h)
	n := b.Now("renyi", now)
	same(t, len(n.Things), 0)
	same(t, ids(n.Later), []string{h.Env.ID}, "and it can still be seen")
	same(t, n.Next().Unix(), now.Add(time.Hour).Unix())
	// Its time has come: it waits again, and says so once.
	then := now.Add(2 * time.Hour)
	same(t, ids(b.Now("renyi", then).Things), []string{h.Env.ID})
	same(t, len(b.Rings("renyi", then)), 1)
	same(t, b.Rings("renyi", then)[0].Key == h.Env.ID, false, "another sound than the first")
	// Somebody writes about it before that.
	b = as("renyi", h, msg("alex", Note, Envelope{To: []string{"renyi"}, Re: h.Env.ID, Thread: h.Env.ID, Body: "It is urgent now"}))
	same(t, len(b.Now("renyi", now).Later), 0)
	same(t, laterFrom(map[string]bool{"baton-later-h-abcdefgh-1700": true, "baton-later-h-abcdefgh-1600": true, "baton-later-": true, "$seen": true}), map[string]int64{"h-abcdefgh": 1700})
}
