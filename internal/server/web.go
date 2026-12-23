package server

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"embed"
	"encoding/base64"
	"html"
	"net/http"
	"regexp"
	"strings"
)

// What people download: the program for each system, and the scripts that install it.

//go:embed web
var web embed.FS

var programName = regexp.MustCompile(`^baton-(?:linux|darwin|windows)-(?:amd64|arm64)(?:\.exe)?$`)

func webFile(name, base, team string) []byte {
	data, err := web.ReadFile("web/" + name)
	if err != nil {
		panic(err) // it is part of this program
	}
	return []byte(strings.NewReplacer("@BASE@", base, "@TEAM@", team).Replace(string(data)))
}

// downloads makes the files that depend on the team's address. The name of the
// last one has a fingerprint in it: npx keeps what it once fetched from an address.
func downloads(public string) (files map[string][]byte, shim string, err error) {
	base := public + "/dl"
	var pack bytes.Buffer
	zip := gzip.NewWriter(&pack)
	out := tar.NewWriter(zip)
	for _, f := range []struct {
		name string
		data []byte
	}{
		{"package/package.json", []byte(`{"name":"baton-team","version":"0.2.0","type":"module","bin":{"baton":"shim.mjs"}}`)},
		{"package/shim.mjs", webFile("shim.mjs", base, public)},
	} {
		if err = out.WriteHeader(&tar.Header{Name: f.name, Mode: 0o755, Size: int64(len(f.data))}); err == nil {
			_, err = out.Write(f.data)
		}
		if err != nil {
			return nil, "", err
		}
	}
	if err = out.Close(); err == nil {
		err = zip.Close()
	}
	shim = "baton-" + sha(pack.String())[:10] + ".tgz"
	return map[string][]byte{
		"/install.sh":  webFile("install.sh", base, public),
		"/install.ps1": webFile("install.ps1", base, public),
		"/" + shim:     pack.Bytes(),
	}, shim, err
}

// commands are the lines a person pastes to join.
func (h *Hub) commands(link string) (unix, windows string) {
	_, token, _ := strings.Cut(link, "#")
	return "curl -fsSL " + h.o.PublicURL + "/install.sh | BATON_INVITE=" + token + " sh",
		"$env:BATON_INVITE='" + token + "'; irm " + h.o.PublicURL + "/install.ps1 | iex"
}

func joinPage(w http.ResponseWriter, team string) {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	nonce := base64.RawURLEncoding.EncodeToString(b)
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'nonce-"+nonce+"'; script-src 'nonce-"+nonce+"'; base-uri 'none'")
	page, _ := web.ReadFile("web/join.html")
	_, _ = strings.NewReplacer("@TEAM@", html.EscapeString(team), "@NONCE@", nonce).WriteString(w, string(page))
}
