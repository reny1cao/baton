package server

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/reny1cao/baton/internal/wire"
)

// photo is a picture with much in it, red on the left and blue on the right.
func photo(w, h int) image.Image {
	img, r := image.NewRGBA(image.Rect(0, 0, w, h)), rand.New(rand.NewPCG(1, 2))
	for y := range h {
		for x := range w {
			c := color.RGBA{200, uint8(r.IntN(60)), 0, 255}
			if x > w/2 {
				c.R, c.B = c.B, c.R
			}
			img.Set(x, y, c)
		}
	}
	return img
}

func jpg(t *testing.T, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// held is a JPEG of a camera that was held in another way.
func held(data []byte, how uint16) []byte {
	x := []byte("Exif\x00\x00II*\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00")
	x = binary.LittleEndian.AppendUint32(binary.LittleEndian.AppendUint16(x, how), 0)
	x = append(x, 0, 0, 0)
	head := binary.BigEndian.AppendUint16([]byte{0xff, 0xd8, 0xff, 0xe1}, uint16(len(x)+2))
	return append(append(head, x...), data[2:]...)
}

func tiny(t *testing.T, v *preview) image.Image {
	t.Helper()
	data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(v.Tiny, "data:image/jpeg;base64,"))
	if err != nil {
		t.Fatal(err)
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func TestShrink(t *testing.T) {
	data := jpg(t, photo(1600, 1200))
	v, small := shrink(data)
	if v == nil || v.W != 1600 || v.H != 1200 || v.Small != "image/jpeg" || len(small) > len(data)/2 || len(v.Tiny) > 6000 {
		t.Fatal(v, len(small))
	}
	if c, _, err := image.DecodeConfig(bytes.NewReader(small)); err != nil || c.Width != smallSide || c.Height != smallSide*3/4 {
		t.Error(c, err)
	}
	// Held upright, the left of the picture is above
	v, small = shrink(held(data, 6))
	img, _, err := image.Decode(bytes.NewReader(small))
	if err != nil || v.W != 1200 || v.H != 1600 || img.Bounds().Dx() != smallSide*3/4 {
		t.Fatal(v.W, v.H, err)
	}
	for _, x := range []image.Image{img, tiny(t, v)} {
		b := x.Bounds()
		up, _, _, _ := x.At(b.Dx()/2, b.Dy()/8).RGBA()
		down, _, _, _ := x.At(b.Dx()/2, b.Dy()*7/8).RGBA()
		if up < 0x9000 || down > 0x5000 {
			t.Error("it is not turned", up, down)
		}
	}
	for how := uint16(1); how <= 8; how++ {
		if orientation(held(data, how)) != int(how) {
			t.Error(how)
		}
	}
	for i := range 200 { // whatever is cut off or broken
		x := held(data, 6)[:20+i]
		orientation(x)
		shrink(x)
	}
	if v, _ := shrink([]byte("no picture")); v != nil {
		t.Error(v)
	}
	// What one can see through stays so, in the conversation
	clear := image.NewNRGBA(image.Rect(0, 0, 900, 900))
	for i := range clear.Pix {
		clear.Pix[i] = uint8(rand.IntN(255))
	}
	var b bytes.Buffer
	_ = png.Encode(&b, clear)
	if v, _ := shrink(b.Bytes()); v.Small != "image/png" || v.Tiny == "" {
		t.Error(v)
	}
}

func TestPicturesInAConversation(t *testing.T) {
	_, h, hub := harbor(t)
	renyi, alex := at(t, hub, "renyi", "/"), at(t, hub, "alex", "/")
	data := string(jpg(t, photo(1200, 900)))
	_, up, _ := surf(t, "POST", hub.URL+"/api/upload?name=a.jpg", renyi.cookie, data, "Sec-Fetch-Site", "same-origin")
	res := into[wire.File](t, up)
	if code, text := renyi.ask("/api/send", map[string]any{"id": "n-aaaaaaaa", "c": "alex", "files": []wire.File{res}}); code != 200 || !strings.Contains(text, "data:image/jpeg") {
		t.Fatal(code, text[:min(len(text), 300)])
	}
	_, text := alex.get("/api/files?id=renyi")
	f := into[news](t, text).Msgs[0].Files[0]
	if f.W != 1200 || f.H != 900 || f.Tiny == "" {
		t.Fatal(text)
	}
	small := strings.Replace(f.URL, "?look", "?small", 1)
	code, got, head := surf(t, "GET", hub.URL+small, alex.cookie, "")
	if code != 200 || head.Get("Content-Type") != "image/jpeg" || len(got) > len(data)/2 || head.Get("Content-Security-Policy") == "" {
		t.Fatal(code, head, len(got))
	}
	// Nobody else gets it, small or not, nor whoever is not signed in
	for _, at := range []string{small, f.URL} {
		if code, _, _ := surf(t, "GET", hub.URL+at, signedIn(t, hub, "dana"), ""); code != 404 {
			t.Error("Dana gets it", code)
		}
		if code, _, _ := surf(t, "GET", hub.URL+at, "", ""); code != 401 {
			t.Error("a stranger gets it", code)
		}
	}
	// A pass is good for that, for whoever it was given to, and for nothing else
	_, text = alex.ask("/api/pass", map[string]any{})
	pass := into[struct{ Pass string }](t, text).Pass
	if code, again, _ := surf(t, "GET", hub.URL+small, "", "", passHeader, pass); code != 200 || again != got {
		t.Error("the pass is not good:", code)
	}
	for _, x := range [][3]string{{"GET", small, pass + "x"}, {"GET", "/api/open", pass}, {"GET", "/team", pass}, {"GET", "/c/renyi", pass}, {"POST", "/api/send", pass}, {"GET", "/events", pass}} {
		if code, _, _ := surf(t, x[0], hub.URL+x[1], "", "", passHeader, x[2]); code != 401 {
			t.Error(x[1], code)
		}
	}
	_, theirs := at(t, hub, "dana", "/").ask("/api/pass", map[string]any{})
	if code, _, _ := surf(t, "GET", hub.URL+small, "", "", passHeader, into[struct{ Pass string }](t, theirs).Pass); code != 404 {
		t.Error("Dana gets it with a pass", code)
	}
	// It goes on where it stopped
	r, _ := http.NewRequest("GET", hub.URL+f.URL, nil)
	r.Header.Set("Cookie", alex.cookie)
	r.Header.Set("Range", "bytes=1000-")
	part, err := http.DefaultClient.Do(r)
	if err != nil || part.StatusCode != 206 || part.ContentLength != int64(len(data)-1000) || part.Header.Get("ETag") == "" {
		t.Fatal(err, part.StatusCode, part.ContentLength)
	}
	part.Body.Close()
	// What came in another way has no small one until somebody wants it
	h.pics.drop(pictureKey("renyi", "n-aaaaaaaa", 0))
	if code, again, _ := surf(t, "GET", hub.URL+small, alex.cookie, ""); code != 200 || again != got {
		t.Error("it is not made again", code)
	}
	left := func() int { all, _ := os.ReadDir(h.pics.dir); return len(all) }
	if left() != 2 {
		t.Error("kept:", left())
	}
	h.pics.prune(10)
	if left() != 0 {
		t.Error("not cleared away:", left())
	}
	surf(t, "GET", hub.URL+small, alex.cookie, "")
	if code, text := renyi.ask("/api/unsay", map[string]any{"id": "n-aaaaaaaa"}); code != 200 {
		t.Fatal(text)
	}
	alex.get("/api/chat?id=renyi")
	if left() != 0 {
		t.Error("what was taken back is still there")
	}
	if code, _, _ := surf(t, "GET", hub.URL+small, alex.cookie, ""); code != 404 {
		t.Error(code)
	}
}
