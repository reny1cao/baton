package client

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	. "github.com/reny1cao/baton/internal/wire"
)

// What was said in a person's projects, also before they came to them. The team
// server keeps it, and gives each person only what is theirs to read.

// Past is some of that, in the order in which the Baton server got it.
type Past struct {
	// How many messages come before these, which whoever asked has already.
	From int    `json:"from"`
	Msgs []*Msg `json:"msgs"`
}

// PastMark is a fingerprint of messages in their order.
func PastMark(msgs []*Msg) string {
	sum := sha256.New()
	for _, m := range msgs {
		sum.Write([]byte(m.EID + "\n"))
	}
	return hex.EncodeToString(sum.Sum(nil))[:16]
}

// After is what is new for whoever has the first n of these with that mark. When they have
// something else, for they came to a project or left one, it is all of them.
func After(all []*Msg, n int, mark string) Past {
	if n < 0 || n > len(all) || PastMark(all[:n]) != mark {
		n = 0
	}
	return Past{From: n, Msgs: slices.Clone(all[n:])}
}

// record is the copy of it on this computer. It is only a speed-up, like that of the mailbox.
type record struct {
	hub           *Hub
	address, path string

	mu   sync.Mutex
	msgs []*Msg
	read bool
}

func (r *record) sync(ctx context.Context) ([]*Msg, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.read {
		r.msgs, r.read = cached(r.path, r.address).Msgs, true
	}
	var p Past
	ask := url.Values{"n": {strconv.Itoa(len(r.msgs))}, "mark": {PastMark(r.msgs)}}
	if err := r.hub.Call(ctx, "GET", "/api/past?"+ask.Encode(), nil, &p); err != nil {
		return nil, err
	}
	if p.From != len(r.msgs) || len(p.Msgs) > 0 {
		r.msgs = slices.Concat(r.msgs[:min(p.From, len(r.msgs))], p.Msgs)
		_ = writeCache(r.path, &mailCache{V: cacheVersion, Address: r.address, Msgs: r.msgs})
	}
	return r.msgs, nil
}

func (r *record) file(ctx context.Context, m *Msg, f File) ([]byte, error) {
	ask := url.Values{"id": {m.EID}, "blob": {f.BlobID}}
	return r.hub.get(ctx, "/api/past/file?"+ask.Encode(), 5*time.Minute)
}

// isProject is true for the id of a conversation that is a project's, also of one that this person is not in.
func isProject(talk string) bool {
	return talk == TeamTalk || strings.HasPrefix(talk, "p/") || strings.HasPrefix(talk, "n-") && IDFormat.MatchString(talk)
}
