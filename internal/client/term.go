package client

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"

	"rsc.io/qr"

	. "github.com/reny1cao/baton/internal/wire"
)

// What a person sees in a terminal. Colour only where a person looks at one
// that has it: never in a file, a pipe or an AI tool, and never with NO_COLOR.

var colors = func() bool {
	i, err := os.Stdout.Stat()
	return err == nil && i.Mode()&os.ModeCharDevice != 0 && os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb" && terminalColors()
}()

func paint(code, s string) string {
	if !colors || s == "" {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}
func bold(s string) string { return paint("1", s) }
func dim(s string) string  { return paint("2", s) }

// Bold is for headings.
func Bold(s string) string { return bold(s) }

// Headline is the one thing to know, with the baton in front of it.
func Headline(s string) string {
	if !colors {
		return s
	}
	return paint("38;5;167", "━━") + "━━  " + bold(s)
}

// The people's colours, in the same order as on the pages.
var peopleColors = []string{"38;5;33", "38;5;172", "38;5;98", "38;5;35", "38;5;168", "38;5;37", "38;5;137", "38;5;103"}

func (t *Team) paint(user, s string) string {
	if i := slices.IndexFunc(t.Members, func(m Member) bool { return m.User == user }); i >= 0 {
		return paint("1;"+peopleColors[i%len(peopleColors)], s)
	}
	return bold(s)
}

// plain leaves out what could give a terminal orders: other people wrote this.
func plain(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, s)
}

// unread is what this person has not seen, one conversation after the other.
func (t *Team) unread(b *Board, me string) string {
	var parts []string
	n := 0
	for _, x := range b.Talks(me, t) {
		msgs := slices.DeleteFunc(slices.Clone(x.Msgs), func(m *Msg) bool { return !b.Unread(m, me) })
		if n += len(msgs); len(msgs) == 0 {
			continue
		}
		lines := []string{bold(plain(x.Title(t, me, English)))}
		if hidden := len(msgs) - 5; hidden > 0 {
			lines, msgs = append(lines, dim(fmt.Sprintf("  %d earlier", hidden))), msgs[hidden:]
		}
		for _, m := range msgs {
			who := ""
			if x.Kind == Group {
				who = t.paint(m.From, plain(t.Named(m.From))) + ": "
			}
			line, words := b.Says(m, me, English)
			lines = append(lines, "  "+who+unfence(Cut(flat(plain(Join(". ", line, words))), 200))+dim(" · "+m.Env.ID+" · "+lately(age(m))))
		}
		parts = append(parts, strings.Join(lines, "\n"))
	}
	if n == 0 {
		return Headline("Nothing new.")
	}
	slices.Reverse(parts) // what is newest stands last, just above where they type
	return Headline(map[bool]string{true: "1 new message", false: fmt.Sprintf("%d new messages", n)}[n == 1]) + "\n\n" + strings.Join(parts, "\n\n") + "\n\n" + dim("Read one: "+CommandName()+" read ID     Answer: tell your AI, or "+CommandName()+" open")
}

// Row is one line of a list: what it is, and dim what to know about it.
func Row(name, about string) string { return "  " + bold(plain(name)) + "  " + dim(plain(about)) }

// lately is ago for a person, who wants to know the minute.
func lately(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	}
	return ago(d)
}

// ---- The pages, from here ----------------------------------------------------------

// Link is an invite as the hub gives it: for someone else, or for a device of one's own.
type Link struct {
	Link, Command, Windows, User, Name, Text, QR string
	Hours                                        int
}

func (b *Baton) link(ctx context.Context, use string) (*Link, error) {
	var l Link
	if err := b.Hub.Call(ctx, "POST", "/api/invites", map[string]any{"user": b.Me(), "use": use, "hours": 1}, &l); err != nil {
		return nil, err
	}
	if l.QR == "" {
		return nil, errors.New("Your Baton server is from before Baton had pages. Ask an admin to update it: they run the new version's deploy again.")
	}
	return &l, nil
}

// Look opens the conversations: in Baton’s own window on a Mac or Windows, and elsewhere in the browser.
func (b *Baton) Look(ctx context.Context, say Printer) error {
	if showDesk() {
		say("%s", Headline(b.Config.Team+" is open. "+deskPlace+" is where you find it."))
		say("\nIn the browser instead: %s open browser", CommandName())
		return nil
	}
	return b.Open(ctx, say)
}

// Open shows the team in the browser, signed in.
func (b *Baton) Open(ctx context.Context, say Printer) error {
	l, err := b.link(ctx, "open")
	if err != nil {
		return err
	}
	if err := browse(l.Link); err != nil {
		say("Open this in your browser. It works once, for one hour, and only you should have it:\n\n%s", l.Link)
		return nil
	}
	say("%s", Headline(b.Config.Team+" is open in your browser."))
	say("\nNothing there? Open this yourself. It works once, for one hour:\n%s", l.Link)
	return nil
}

func browse(link string) error {
	switch runtime.GOOS {
	case "darwin":
		return quietly("open", os.Environ(), link)
	case "windows":
		return quietly("rundll32.exe", os.Environ(), "url.dll,FileProtocolHandler", link)
	}
	if os.Getenv("WSL_DISTRO_NAME") != "" {
		if quietly("wslview", os.Environ(), link) == nil {
			return nil
		}
		return quietly("rundll32.exe", os.Environ(), "url.dll,FileProtocolHandler", link)
	}
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return errors.New("no screen here")
	}
	// It may stay until the browser closes.
	return exec.Command("xdg-open", link).Start()
}

// Phone shows a code for the phone's camera, and says when the phone is in.
func (b *Baton) Phone(ctx context.Context, say Printer) error {
	if IsLoopback(b.Config.URL) {
		return fmt.Errorf("Only this computer can reach the Baton server at %s, so a phone cannot open it. Whoever runs it can let phones in: deploy again with --domain or --url.", b.Config.URL)
	}
	l, err := b.link(ctx, "phone")
	if err != nil {
		return err
	}
	code, err := square(l.Link)
	if err != nil {
		return err
	}
	say("%s\n\n%s\nIt works once, for one hour, and only for your own phone:\nwhoever opens it can read and answer your messages.\nNo camera? Send yourself this link:\n%s", Headline("Point your phone's camera here."), code, l.Link)
	if !colors {
		return nil // nobody watches
	}
	before, err := b.Devices(ctx, b.Me())
	if err != nil {
		return err
	}
	say("\n%s", dim("Waiting for your phone. Stop with Ctrl-C."))
	for end := time.Now().Add(time.Hour); time.Now().Before(end); {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(2 * time.Second):
		}
		now, err := b.Devices(ctx, b.Me())
		if err != nil {
			continue
		}
		for _, d := range now {
			if !slices.ContainsFunc(before, func(x Device) bool { return x.ID == d.ID }) {
				say("%s\n\nTurn on notifications there, and you know when somebody needs you.", Headline(strings.TrimSuffix(d.Name, " (browser)")+" is connected."))
				return nil
			}
		}
	}
	return nil
}

// square draws a QR code with two dots in each character, always dark on light.
func square(text string) (string, error) {
	c, err := qr.Encode(text, qr.L)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for y := -2; y < c.Size+2; y += 2 {
		row := ""
		for x := -2; x < c.Size+2; x++ {
			row += map[[2]bool]string{{false, false}: "█", {false, true}: "▀", {true, false}: "▄", {true, true}: " "}[[2]bool{c.Black(x, y), c.Black(x, y+1)}]
		}
		// The blocks are the light part.
		b.WriteString(paint("97;40", row) + "\n")
	}
	return b.String(), nil
}
