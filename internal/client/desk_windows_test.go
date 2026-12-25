package client

import (
	"bytes"
	"encoding/xml"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTheAppHasNoTerminal(t *testing.T) {
	exe, _ := os.Executable()
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	out, err := withoutTerminal(data)
	if err != nil {
		t.Fatal(err)
	}
	same(t, len(out), len(data))
	if bytes.Equal(out, data) {
		t.Error("nothing changed")
	}
	if _, err := withoutTerminal(out); err == nil {
		t.Error("it has none already")
	}
	if _, err := withoutTerminal([]byte("MZ")); err == nil {
		t.Error("that was no program")
	}
}

func TestWordsCannotBreakANotification(t *testing.T) {
	d, _ := trayWith(t)
	evil := `</text><action content="x"/> "&' ` + "\x01"
	text := d.toastText(DeskRing{ID: "n-a", Talk: evil, Title: evil, Body: evil, Options: []string{evil, "b", "c", "d", "e"}})
	n := 0
	for x := xml.NewDecoder(strings.NewReader(text)); ; {
		token, err := x.Token()
		if token == nil {
			if err.Error() != "EOF" {
				t.Fatal(err, text)
			}
			break
		}
		if e, ok := token.(xml.StartElement); ok && e.Name.Local == "action" {
			n++
		}
	}
	same(t, n, 5, "four to pick, and one to send")
}

func TestTheStartMenuFindsIt(t *testing.T) {
	at := filepath.Join(t.TempDir(), "Programs", "雷 Baton.lnk")
	if err := shortcut(at, `C:\Windows\notepad.exe`, `C:\Windows\notepad.exe`); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(at); !bytes.Contains(data, []byte("notepad.exe")) {
		t.Error(err, len(data))
	}
}
