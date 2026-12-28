package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/reny1cao/baton/internal/wire"
)

func TestAFileComesInPieces(t *testing.T) {
	_, h, hub := harbor(t)
	renyi := at(t, hub, "renyi", "/")
	data, key := strings.Repeat("0123456789", 5000), "abcdefghij234567abcd"
	send := func(who *page, key string, from, to, size int) (int, string) {
		t.Helper()
		q := url.Values{"name": {"a.txt"}, "key": {key}, "at": {fmt.Sprint(from)}, "size": {fmt.Sprint(size)}}
		code, text, _ := surf(t, "POST", hub.URL+"/api/upload?"+q.Encode(), who.cookie, data[from:to], "Sec-Fetch-Site", "same-origin")
		return code, text
	}
	got := func(text string) int { return into[struct{ At int }](t, text).At }
	if code, text := send(renyi, key, 0, 20000, len(data)); code != 200 || got(text) != 20000 {
		t.Fatal(code, text)
	}
	// The answer was lost, and the page asks once more. Or it leaves something out
	if _, text := send(renyi, key, 0, 20000, len(data)); got(text) != 20000 {
		t.Error(text)
	}
	if _, text := send(renyi, key, 30000, 40000, len(data)); got(text) != 20000 {
		t.Error(text)
	}
	// Somebody else has nothing to do with it, whatever they call theirs
	alex := at(t, hub, "alex", "/")
	if _, text := send(alex, key, 20000, 30000, len(data)); got(text) != 0 {
		t.Error(text)
	}
	// The connection breaks in the middle of a piece: what arrived counts
	r, _ := http.NewRequest("POST", hub.URL+"/api/upload?name=a.txt&at=20000&size=50000&key="+key, &broken{data[20000:25000]})
	r.ContentLength = 10000
	r.Header.Set("Cookie", renyi.cookie)
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	if res, err := http.DefaultTransport.RoundTrip(r); err == nil {
		res.Body.Close()
	}
	have := 0
	for range 50 {
		if _, text := send(renyi, key, 0, 10, len(data)); true {
			have = got(text)
		}
		if have > 20000 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if have <= 20000 || have > 25000 {
		t.Error("what arrived is lost:", have)
	}
	code, text := send(renyi, key, have, len(data), len(data))
	f := into[wire.File](t, text)
	if code != 200 || f.BlobID == "" || f.Size != len(data) {
		t.Fatal(code, text)
	}
	if _, again := send(renyi, key, have, len(data), len(data)); again != text {
		t.Error("it is not the same any more:", again)
	}
	if code, text := renyi.ask("/api/send", map[string]any{"id": "n-aaaaaaaa", "c": "alex", "files": []wire.File{f}}); code != 200 {
		t.Fatal(text)
	}
	if _, out, _ := surf(t, "GET", hub.URL+"/m/n-aaaaaaaa/0", alex.cookie, ""); out != data {
		t.Error("it is another file:", len(out))
	}
	for _, q := range []string{"key=../../x&at=0&size=5", "key=" + key + "&at=-1&size=5", "key=" + key + "&at=9&size=5"} {
		if code, _, _ := surf(t, "POST", hub.URL+"/api/upload?name=a&"+q, renyi.cookie, "x", "Sec-Fetch-Site", "same-origin"); code != 400 {
			t.Error(q, code)
		}
	}
	if code, _, _ := surf(t, "POST", hub.URL+"/api/upload?name=a&at=0&size=99999999&key="+key+"x", renyi.cookie, "x", "Sec-Fetch-Site", "same-origin"); code != 413 {
		t.Error(code)
	}
	if code, _, _ := surf(t, "POST", hub.URL+"/api/upload?name=a&at=0&size=9&key="+key, "", "x", "Sec-Fetch-Site", "same-origin"); code != 401 {
		t.Error(code)
	}
	// What nobody goes on with is cleared away
	all, _ := os.ReadDir(h.parts.dir)
	for _, e := range all {
		old := time.Now().Add(-2 * keepParts)
		_ = os.Chtimes(h.parts.dir+"/"+e.Name(), old, old)
	}
	h.parts.room("renyi")
	if all, _ = os.ReadDir(h.parts.dir); len(all) != 0 {
		t.Error(all)
	}
}

type broken struct{ rest string }

func (b *broken) Read(p []byte) (int, error) {
	if b.rest == "" {
		return 0, fmt.Errorf("the tunnel begins")
	}
	n := copy(p, b.rest)
	b.rest = b.rest[n:]
	return n, nil
}

// Two windows of one browser may send the same file. Neither is told something wrong, and the connections
// they came on, which a proxy also uses for others, stay good.
func TestPiecesFromTwoWindows(t *testing.T) {
	_, _, hub := harbor(t)
	renyi := at(t, hub, "renyi", "/")
	data, key := strings.Repeat("0123456789", 20000), strings.Repeat("k", 20)
	var wg sync.WaitGroup
	ends := make(chan string, 6)
	for range 6 {
		wg.Go(func() {
			line := &http.Client{Transport: &http.Transport{MaxConnsPerHost: 1}} // like a proxy that keeps it
			post := func(at int, piece string) (int, string) {
				r, _ := http.NewRequest("POST", fmt.Sprintf("%s/api/upload?name=a.txt&key=%s&at=%d&size=%d", hub.URL, key, at, len(data)), strings.NewReader(piece))
				r.Header.Set("Cookie", renyi.cookie)
				r.Header.Set("Sec-Fetch-Site", "same-origin")
				a, err := line.Do(r)
				if err != nil {
					return 0, err.Error()
				}
				defer a.Body.Close()
				b, _ := io.ReadAll(a.Body)
				return a.StatusCode, string(b)
			}
			for from := 0; ; {
				code, text := post(from, data[from:min(from+16000, len(data))])
				var d struct {
					At     int
					BlobID string `json:"blobId"`
				}
				if code != 200 || json.Unmarshal([]byte(text), &d) != nil {
					t.Error(code, text)
					return
				}
				if d.BlobID != "" {
					ends <- d.BlobID
					return
				}
				from = d.At
			}
		})
	}
	wg.Wait()
	close(ends)
	first := ""
	for id := range ends {
		if first == "" {
			first = id
		}
		if id != first {
			t.Error("the file went to the mail server twice")
		}
	}
}
