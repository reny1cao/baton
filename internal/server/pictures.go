package server

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"github.com/reny1cao/baton/internal/wire"
)

// Pictures are what is slow on a bad connection. So each comes three times: as a
// tiny one within the message itself, which is there as soon as the words are; as a
// small one, large enough for a conversation; and as it was sent, for whoever looks
// at it closely. The first two are made here. They can be made again at any time,
// and are gone when the message is taken back.

type pictures struct {
	dir string

	making sync.Mutex // one at a time: a photo takes much memory while it is made smaller

	mu    sync.Mutex // guards what follows
	known map[string]*preview
	added int
}

type preview struct {
	W     int    `json:"w"` // of the picture as it was sent, the way one looks at it
	H     int    `json:"h"`
	Tiny  string `json:"tiny,omitempty"`  // an address that holds the picture itself
	Small string `json:"small,omitempty"` // the type of the small one, if there is one
}

const (
	tinySide      = 96
	smallSide     = 800
	mostPixels    = 50_000_000
	smallEnough   = 100 << 10 // so little is sent as it is
	mostKept      = 400 << 20
	pruneAfter    = 200
	previewsKnown = 20_000
	mostFiles     = 20 // in a message, see add in app.js
)

func newPictures(dir string) *pictures { return &pictures{dir: dir, known: map[string]*preview{}} }

// pictureKey is the name of the nth picture of a message. Everybody has a copy of the message
// of their own, and the picture in it is the same.
func pictureKey(from, id string, n int) string {
	return sha(strings.Join([]string{"m", from, id, strconv.Itoa(n)}, "\n"))[:32]
}

// uploadKey is its name before the message it goes with was sent.
func uploadKey(user, blob string) string {
	return sha(strings.Join([]string{"u", user, blob}, "\n"))[:32]
}

func (p *pictures) path(key, ext string) string { return filepath.Join(p.dir, key+ext) }

// look is what is known of a picture, or nil.
func (p *pictures) look(key string) *preview {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.find(key)
}

// find needs p.mu.
func (p *pictures) find(key string) *preview {
	v, ok := p.known[key]
	if !ok {
		if data, err := os.ReadFile(p.path(key, ".json")); err == nil {
			if v = new(preview); json.Unmarshal(data, v) != nil {
				v = nil
			}
		}
		if len(p.known) > previewsKnown {
			clear(p.known)
		}
		p.known[key] = v
	}
	return v
}

// small is the small one, if there is one.
func (p *pictures) small(key string) ([]byte, string) {
	v := p.look(key)
	if v == nil || v.Small == "" {
		return nil, ""
	}
	data, err := os.ReadFile(p.path(key, ".small"))
	if err != nil {
		p.drop(key) // it was cleared away, and is made again
		return nil, ""
	}
	return data, v.Small
}

// keep makes the smaller ones, unless they are there.
func (p *pictures) keep(key string, data []byte) {
	if p.look(key) != nil {
		return
	}
	p.making.Lock()
	defer p.making.Unlock()
	if p.look(key) != nil {
		return
	}
	v, small := shrink(data)
	if v == nil {
		return
	}
	about, _ := json.Marshal(v)
	err := os.MkdirAll(p.dir, 0o700)
	if err == nil && small != nil {
		err = put(p.path(key, ".small"), small, 0o600)
	}
	if err == nil {
		err = put(p.path(key, ".json"), about, 0o600)
	}
	if err != nil {
		log.Printf("pictures: %v", err)
		v.Small = "" // the picture itself will do
	}
	p.mu.Lock()
	p.known[key] = v
	p.added++
	prune := p.added%pruneAfter == 1
	p.mu.Unlock()
	if prune {
		p.prune(mostKept)
	}
}

// sent gives a picture the name it has in the message that it goes out with.
func (p *pictures) sent(upload, key string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	v := p.find(upload)
	if v == nil || p.find(key) != nil {
		return
	}
	for _, ext := range []string{".small", ".json"} {
		if err := os.Rename(p.path(upload, ext), p.path(key, ext)); err != nil && !(ext == ".small" && v.Small == "") {
			return // it is made again when somebody wants it
		}
	}
	p.known[key] = v
	delete(p.known, upload)
}

func (p *pictures) drop(key string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.find(key) == nil {
		return
	}
	_, _ = os.Remove(p.path(key, ".small")), os.Remove(p.path(key, ".json"))
	p.known[key] = nil
}

// dropAll is for a message that was taken back. What it had with it is not known any more then.
func (p *pictures) dropAll(m *wire.Msg) {
	for n := range mostFiles {
		p.drop(pictureKey(m.From, m.Env.ID, n))
	}
}

// prune clears away the oldest when there is more than most.
func (p *pictures) prune(most int64) {
	all, err := os.ReadDir(p.dir)
	if err != nil {
		return
	}
	type file struct {
		name string
		size int64
		at   time.Time
	}
	var files []file
	var sum int64
	for _, e := range all {
		if i, err := e.Info(); err == nil && strings.HasSuffix(e.Name(), ".small") {
			files, sum = append(files, file{e.Name(), i.Size(), i.ModTime()}), sum+i.Size()
		}
	}
	slices.SortFunc(files, func(a, b file) int { return a.at.Compare(b.at) })
	for _, f := range files {
		if sum <= most {
			return
		}
		p.drop(strings.TrimSuffix(f.name, ".small"))
		sum -= f.size
	}
}

// shrink makes a tiny and a small one of a picture. It is nil for what is no picture.
func shrink(data []byte) (*preview, []byte) {
	c, kind, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || c.Width <= 0 || c.Height <= 0 {
		return nil, nil
	}
	turn := 1
	if kind == "jpeg" {
		turn = orientation(data)
	}
	v := &preview{W: c.Width, H: c.Height}
	if turn > 4 {
		v.W, v.H = v.H, v.W
	}
	if c.Width > mostPixels/c.Height {
		return v, nil
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return v, nil
	}
	middle := img
	if max(c.Width, c.Height) > smallSide {
		middle = scaled(img, smallSide, draw.CatmullRom)
	}
	middle = turned(middle, turn)
	tiny := middle
	if b := middle.Bounds(); max(b.Dx(), b.Dy()) > tinySide {
		tiny = scaled(middle, tinySide, draw.CatmullRom)
	}
	var b bytes.Buffer
	if jpeg.Encode(&b, flat(tiny), &jpeg.Options{Quality: 38}) == nil {
		v.Tiny = "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(b.Bytes())
	}
	if len(data) <= smallEnough || kind == "gif" { // which may move
		return v, nil
	}
	var small bytes.Buffer
	if o, ok := middle.(interface{ Opaque() bool }); ok && !o.Opaque() {
		v.Small, err = "image/png", png.Encode(&small, middle)
	} else {
		v.Small, err = "image/jpeg", jpeg.Encode(&small, flat(middle), &jpeg.Options{Quality: map[bool]int{true: 78, false: 66}[kind == "png"]}) // a png is mostly a screen, with letters on it
	}
	if err != nil || small.Len() >= len(data) {
		v.Small = ""
		return v, nil
	}
	return v, small.Bytes()
}

func scaled(img image.Image, side int, how draw.Scaler) image.Image {
	b := img.Bounds()
	w, h := side, side
	if b.Dx() > b.Dy() {
		h = max(1, b.Dy()*side/b.Dx())
	} else {
		w = max(1, b.Dx()*side/b.Dy())
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	how.Scale(out, out.Bounds(), img, b, draw.Src, nil)
	return out
}

// flat puts what one can see through on white, as JPEG knows nothing else.
func flat(img image.Image) image.Image {
	if o, ok := img.(interface{ Opaque() bool }); ok && o.Opaque() {
		return img
	}
	out := image.NewRGBA(img.Bounds())
	draw.Draw(out, out.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.Draw(out, out.Bounds(), img, img.Bounds().Min, draw.Over)
	return out
}

// turned is the picture the way the camera was held.
func turned(img image.Image, how int) image.Image {
	if how < 2 || how > 8 {
		return img
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	if how > 4 {
		out = image.NewRGBA(image.Rect(0, 0, h, w))
	}
	for y := range h {
		for x := range w {
			to := [9][2]int{2: {w - 1 - x, y}, 3: {w - 1 - x, h - 1 - y}, 4: {x, h - 1 - y}, 5: {y, x}, 6: {h - 1 - y, x}, 7: {h - 1 - y, w - 1 - x}, 8: {y, w - 1 - x}}[how]
			out.Set(to[0], to[1], img.At(b.Min.X+x, b.Min.Y+y))
		}
	}
	return out
}

// orientation is what a camera notes in a JPEG about how it was held, 1 to 8.
func orientation(data []byte) int {
	for i := 2; i+4 <= len(data) && data[i] == 0xff; {
		size := int(binary.BigEndian.Uint16(data[i+2:]))
		if data[i+1] == 0xda || size < 2 || i+2+size > len(data) {
			break
		}
		part := data[i+4 : i+2+size]
		i += 2 + size
		if data[i-size-1] != 0xe1 || !bytes.HasPrefix(part, []byte("Exif\x00\x00")) || len(part) < 14 {
			continue
		}
		part = part[6:]
		var order binary.ByteOrder = binary.BigEndian
		if part[0] == 'I' {
			order = binary.LittleEndian
		}
		at := int(order.Uint32(part[4:]))
		if at < 8 || at+2 > len(part) {
			break
		}
		for n, k := int(order.Uint16(part[at:])), 0; k < n && at+2+k*12+12 <= len(part); k++ {
			if e := part[at+2+k*12:]; order.Uint16(e) == 0x0112 {
				if v := int(order.Uint16(e[8:])); v >= 1 && v <= 8 {
					return v
				}
			}
		}
		break
	}
	return 1
}
