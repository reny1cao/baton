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

// lane draws where a task is: the baton on its way from the owner to the reviewer.
func (t *Team) lane(x *TaskNow, me string) string {
	const long = 14
	at := map[State]int{Blocked: 4, InProgress: 5, ChangesRequested: 5, InReview: 9, Done: long - 4}[x.State]
	stick := t.paint(x.Owner, "━━") + t.paint(first(x.Reviewer, x.Owner), "━━")
	state := map[State]string{Open: "not started", InReview: "in review", ChangesRequested: "changes wanted", Blocked: "stuck", InProgress: "under way"}[x.State]
	if state == "" {
		state = Words(string(x.State))
	}
	if x.State == InReview && x.Reviewer == me {
		state = "with you for review"
	}
	if w := x.Waits(); len(w) > 0 {
		state = "waits for " + t.Named(w[0].Owner)
	}
	return dim("│"+strings.Repeat("·", at)) + stick + dim(strings.Repeat("·", long-4-at)+"│") + " " + state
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

// forPerson is the inbox as a person reads it. AI tools get ids first and one line each.
func (t *Team) forPerson(b *Board, w Waiting, me string) string {
	var parts []string
	entry := func(who, what, title, meta string) string {
		who, what, title, meta = plain(who), plain(what), plain(title), plain(meta)
		if what != "" {
			return "  " + strings.Replace(what, who, t.paint(userOf(t, who), who), 1) + dim(" · "+meta) + "\n" + indent(titled(title), "  ")
		}
		return indent(titled(title), "  ") + "\n  " + dim(meta)
	}
	about := func(m *Msg) string { return Join(" · ", m.Env.ID, m.Env.Project, lately(age(m))) }
	said := func(m *Msg) string {
		what, title := Happened(m, t, b, me, English)
		if m.Env.Kind == Answer || m.Env.Kind == Note {
			title = m.Env.Body
		}
		title = unfence(flat(title))
		if k := m.Env.Kind; (k == Claim || k == Review || k == TaskUpdate) && m.Env.Body != "" {
			title += "\n" + unfence(Cut(flat(m.Env.Body), 140))
		}
		return entry(t.Named(m.From), what, title, about(m))
	}
	task := func(what string) func(x *TaskNow) string {
		return func(x *TaskNow) string {
			return entry(t.Named(x.Owner), what, unfence(x.Title), Join(" · ", x.ID, x.Project)) + "\n  " + t.lane(x, me)
		}
	}
	block := func(title string, items ...[]string) {
		if all := slices.Concat(items...); len(all) > 0 {
			if more := len(all) - 10; more > 1 {
				all = append(all[:10], fmt.Sprintf("  and %d more", more))
			}
			parts = append(parts, bold(title)+"\n\n"+strings.Join(all, "\n\n"))
		}
	}
	var reviews []string
	for _, x := range w.Reviews {
		reviews = append(reviews, task(t.Named(x.Owner)+" wants your review")(x))
	}
	if n := len(w.Questions) + len(w.Handoffs) + len(w.Reviews); n > 0 {
		parts = append(parts, Headline(fmt.Sprintf("Waiting for you: %d", n)))
	} else {
		parts = append(parts, Headline("Nobody waits for you."))
	}
	if all := slices.Concat(each(w.Questions, said), each(w.Handoffs, said), reviews); len(all) > 0 {
		parts = append(parts, strings.Join(all, "\n\n"))
	}
	block("Answers", each(w.Answers, said))
	block("Your tasks", each(w.Tasks, task("")))
	block("New since you last looked", each(w.Updates, said))
	block("Waiting on others", each(w.Sent, func(m *Msg) string {
		who, what := b.silent(m)
		_, title := Happened(m, t, b, me, English)
		return entry(t.Named(who[0]), t.names(who)+" "+what, unfence(flat(title)), about(m))
	}), each(w.Given, func(x *TaskNow) string {
		return entry(t.Named(x.Reviewer), t.Named(x.Reviewer)+" has your work to review", unfence(x.Title), Join(" · ", x.ID, x.Project))
	}))
	return strings.Join(parts, "\n\n") + "\n\n" + dim("Read one: "+CommandName()+" read ID     Answer: tell your AI, or "+CommandName()+" open")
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

// titled is a title in bold, and what was said about it.
func titled(s string) string {
	title, said, _ := strings.Cut(s, "\n")
	if title = bold(wrap(title, 74)); said != "" {
		title += "\n" + wrap(said, 74)
	}
	return title
}

func userOf(t *Team, name string) string {
	if i := slices.IndexFunc(t.Members, func(m Member) bool { return m.Name == name }); i >= 0 {
		return t.Members[i].User
	}
	return ""
}

func indent(s, by string) string { return by + strings.ReplaceAll(s, "\n", "\n"+by) }

func wrap(s string, most int) string {
	var b strings.Builder
	n := 0
	for i, w := range strings.Fields(s) {
		if long := len([]rune(w)); i > 0 && n+1+long > most {
			b.WriteString("\n")
			n = 0
		} else if i > 0 {
			b.WriteString(" ")
			n++
		}
		b.WriteString(w)
		n += len([]rune(w))
	}
	return b.String()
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
		return nil, errors.New("Your team server is from before Baton had pages. Ask an admin to update it: they run the new version's deploy again.")
	}
	return &l, nil
}

// Look opens what waits: in the menu bar on a Mac, and elsewhere in the browser.
func (b *Baton) Look(ctx context.Context, say Printer) error {
	if showDesk() {
		say("%s", Headline(b.Config.Team+" is open under the menu bar."))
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
		return fmt.Errorf("Only this computer can reach the team server at %s, so a phone cannot open it. Whoever runs it can let phones in: deploy again with --domain or --url.", b.Config.URL)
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
				say("%s\n\nTurn on notifications there, and you know when a teammate needs you.", Headline(strings.TrimSuffix(d.Name, " (browser)")+" is connected."))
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
