package server

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/reny1cao/baton/internal/wire"
)

// A file on its way to a message that is being written. It comes in pieces, and what
// arrived of one stays here when the connection breaks, so that it goes on from there.
// Nobody has to begin a photo again because of a tunnel.

const (
	largestUpload = 20 << 20
	keepParts     = 24 * time.Hour
	partsEach     = 40 // so many of one person may be unfinished
)

type parts struct {
	dir string

	mu   sync.Mutex // guards what follows
	busy map[string]*piece
	// What came whole. Its sender may not have heard so, and asks once more.
	done map[string]whole
}

type whole struct {
	file wire.File
	at   time.Time
}

func newParts(dir string) *parts {
	return &parts{dir: dir, busy: map[string]*piece{}, done: map[string]whole{}}
}

var partKey = regexp.MustCompile(`^[a-z0-9]{16,64}$`)

// piece is whoever writes to a file now.
type piece struct {
	writing chan struct{} // holds one
	// What follows is guarded by parts.mu.
	stop  func() // while it reads
	heard time.Time
	given bool // it was stopped
}

// deadPiece is how long a piece may say nothing before another one takes its place.
const deadPiece = 2 * time.Second

func (p *parts) piece(name string) *piece {
	p.mu.Lock()
	defer p.mu.Unlock()
	x := p.busy[name]
	if x == nil {
		x = &piece{writing: make(chan struct{}, 1)}
		p.busy[name] = x
	}
	return x
}

// hold is for one piece of a file at a time. Another one waits, as when two windows send the same. But one that
// says nothing any more has most likely lost its connection, and the page has come again on another.
func (p *parts) hold(ctx context.Context, x *piece) (release func(), err error) {
	look := time.NewTicker(deadPiece / 8)
	defer look.Stop()
	for {
		select {
		case x.writing <- struct{}{}:
			return func() { <-x.writing }, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-look.C:
			p.mu.Lock()
			if x.stop != nil && time.Since(x.heard) > deadPiece {
				x.given = true
				x.stop()
				x.stop = nil
			}
			p.mu.Unlock()
		}
	}
}

// reading lets others stop a piece as long as its file comes in. Then done says whether somebody did.
func (p *parts) reading(x *piece, from io.Reader, stop func()) (heard io.Reader, done func() bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	x.stop, x.heard, x.given = stop, time.Now(), false
	return readerFunc(func(b []byte) (int, error) {
			n, err := from.Read(b)
			p.mu.Lock()
			x.heard = time.Now()
			p.mu.Unlock()
			return n, err
		}), func() bool {
			p.mu.Lock()
			defer p.mu.Unlock()
			x.stop = nil
			return x.given
		}
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(b []byte) (int, error) { return f(b) }

func (p *parts) came(name string) (wire.File, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	w, ok := p.done[name]
	return w.file, ok
}

func (p *parts) finish(name string, f wire.File) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for k, w := range p.done {
		if time.Since(w.at) > keepParts {
			delete(p.done, k)
			delete(p.busy, k)
		}
	}
	p.done[name] = whole{f, time.Now()}
	_ = os.Remove(filepath.Join(p.dir, name))
}

// room clears away what nobody goes on with, and says whether this person may begin another one.
func (p *parts) room(user string) bool {
	all, _ := os.ReadDir(p.dir)
	n := 0
	for _, e := range all {
		if i, err := e.Info(); err == nil && time.Since(i.ModTime()) > keepParts {
			_ = os.Remove(filepath.Join(p.dir, e.Name()))
		} else if strings.HasPrefix(e.Name(), partsOf(user)) {
			n++
		}
	}
	return n < partsEach
}

func partsOf(user string) string { return sha(user)[:16] + "-" }

// add writes a piece that begins at a place in the file, and says how much of the file there is then.
// What was here before, or would leave a gap, is not taken.
func (p *parts) add(name, user string, at int64, from io.Reader) (int64, error) {
	if err := os.MkdirAll(p.dir, 0o700); err != nil {
		return 0, err
	}
	file := filepath.Join(p.dir, name)
	i, err := os.Stat(file)
	if errors.Is(err, os.ErrNotExist) {
		if at > 0 {
			return 0, nil
		}
		if !p.room(user) {
			return 0, refuse(429, "Too many attempts. Wait a little.")
		}
	} else if err != nil {
		return 0, err
	} else if i.Size() != at {
		return i.Size(), nil
	}
	f, err := os.OpenFile(file, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(f, from)
	return at + n, errors.Join(err, f.Close())
}

// upload takes a file, or with a key a piece of it, that begins at a place in the whole.
func (h *Hub) upload(w http.ResponseWriter, r *http.Request) error {
	auth := r.Header.Get("Authorization")
	if a := h.passes.auth(r); a != "" && auth == "" { // no other website can send that along
		auth = a
		r.Header.Set("Authorization", auth)
	}
	if c, err := r.Cookie(cookieName); err == nil && auth == "" {
		if h.sameSite.Check(r) != nil {
			return refuse(403, "This came from another website, so nothing was done.")
		}
		auth = "Basic " + login64(c.Value)
		r.Header.Set("Authorization", auth)
	}
	me, err := h.who(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	c := http.NewResponseController(w)
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Minute))
	defer func() { _ = c.SetReadDeadline(time.Time{}) }()
	body := http.MaxBytesReader(w, r.Body, largestUpload)
	tooMuch := refuse(413, "The files are over 20 MB together. Share a link instead. Nothing was sent.")
	if !q.Has("key") { // from a page that was opened before they came in pieces
		data, err := io.ReadAll(body)
		if err != nil {
			return tooMuch
		}
		f, err := h.uploaded(r, auth, q, data)
		if err == nil {
			answer(w, 200, f)
		}
		return err
	}
	at, err1 := strconv.ParseInt(q.Get("at"), 10, 64)
	size, err2 := strconv.ParseInt(q.Get("size"), 10, 64)
	if err1 != nil || err2 != nil || at < 0 || size < at || !partKey.MatchString(q.Get("key")) {
		return refuse(400, "That is not the JSON this expects.")
	}
	if size > largestUpload {
		return tooMuch
	}
	name := partsOf(me.User) + q.Get("key")
	x := h.parts.piece(name)
	release, err := h.parts.hold(r.Context(), x)
	if err != nil {
		return refuse(503, "Something went wrong on the server.") // whoever sent it is gone
	}
	defer release()
	if f, ok := h.parts.came(name); ok {
		answer(w, 200, f)
		return nil
	}
	broke := false
	from, done := h.parts.reading(x, readerFunc(func(b []byte) (int, error) {
		n, err := body.Read(b)
		broke = err != nil && err != io.EOF
		return n, err
	}), func() { _ = c.SetReadDeadline(time.Now()) })
	have, err := h.parts.add(name, me.User, at, io.LimitReader(from, size-at))
	if done() {
		// The server gives up a connection that was stopped like this, so nobody may use it again
		w.Header().Set("Connection", "close")
		return refuse(503, "Something went wrong on the server.")
	}
	if err != nil && broke {
		return refuse(503, "Something went wrong on the server.") // the page tries again
	} else if err != nil {
		return err
	}
	if have < size {
		answer(w, 200, map[string]int64{"at": have})
		return nil
	}
	data, err := os.ReadFile(filepath.Join(h.parts.dir, name))
	if err != nil {
		return err
	}
	f, err := h.uploaded(r, auth, q, data)
	if err != nil {
		if no := (*refusal)(nil); errors.As(err, &no) && no.status < 500 {
			_ = os.Remove(filepath.Join(h.parts.dir, name)) // it must not go out as it is
		}
		return err
	}
	h.parts.finish(name, *f)
	answer(w, 200, f)
	return nil
}

// uploaded gives a file that is here to the mail server.
func (h *Hub) uploaded(r *http.Request, auth string, q url.Values, data []byte) (*wire.File, error) {
	me, err := h.who(r) // it may have taken long, and they may have been removed since
	if err != nil {
		return nil, err
	}
	b, err := h.visit(me.User, auth, h.clientIP(r))
	if err != nil {
		return nil, err
	}
	name := path.Base(strings.ReplaceAll(q.Get("name"), "\\", "/"))
	f, err := b.Upload(r.Context(), name, data)
	if err = refused(err); err != nil {
		return nil, plain(err)
	}
	if isPicture(name, len(data)) {
		h.pics.keep(uploadKey(me.User, f.BlobID), data)
	}
	return f, nil
}

// ---- A connection of their own ----------------------------------------------------------

// On a bad connection whatever got lost holds up all that comes after it. So pictures and files
// go over another one than the words, and a browser makes that only for requests without a cookie.
// Those bring a pass instead. It is good for files, for as long as the page that asked for it is
// signed in, and the hub forgets it when it stops.
const passHeader = "Baton-Pass"

type passes struct {
	mu  sync.Mutex // guards what follows
	all map[string]pass
}

type pass struct {
	login string
	until time.Time
}

// give makes a pass for whoever sent this.
func (p *passes) give(auth string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	for k, x := range p.all {
		if time.Now().After(x.until) {
			delete(p.all, k)
		}
	}
	key := rand.Text()
	p.all[sha(key)] = pass{auth, time.Now().Add(24 * time.Hour)}
	return key
}

// auth is the login that a request's pass stands for, or "". Whether it is still good is for who to find out.
func (p *passes) auth(r *http.Request) string {
	key := r.Header.Get(passHeader)
	if key == "" {
		return ""
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if x, ok := p.all[sha(key)]; ok && time.Now().Before(x.until) {
		return x.login
	}
	return ""
}
