// Baton lets a team's AI agents work together over a private mail server.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/reny1cao/baton/internal/client"
	"github.com/reny1cao/baton/internal/server"
)

// version is set when a release is built.
var version = "0.2.0"

const help = `Baton %s. Your team's AI tools hand each other work.

Say it to your AI: "Send this to Alex." "Ask Alex about the API." "Anything for me?"

See it yourself
  baton open                 The team in your browser: what waits for you, who does what
  baton phone                The same on your phone, with notifications
  baton inbox                What waits for you, here in the terminal
  baton read ID              One message with everything said about it
  baton search WORDS         Find a message
  baton project [NAME]       One project, or all of them
  baton team                 Who is on the team

Bring people in
  baton invite "Alex Kim"    A link to send them. Options: baton help invite
  baton deploy               Start a team server. Options: baton help deploy

Settings
  baton profile              What teammates see about you
                             [--name …] [--role …] [--knows a,b]
  baton notify [on | off]    Tell you when something arrives. Alone, it shows a test
  baton clients              AI tools set up on this computer. [--add ID | --print]
  baton device               A link for another computer of yours
  baton devices [USER]       What is signed in as you
  baton revoke USER [DEVICE] Sign out a device, or remove someone from the team
  baton doctor               Check everything
  baton resend               Send again what the server once refused
  baton update               Get the version your team server has
  baton leave                Undo everything on this computer
  baton langmail             General mail tools (Langmail MCP) for this mailbox, over stdio
`

// more is what a command says about itself when its line above is not enough.
var more = map[string]string{
	"invite": `baton invite NAME          A link that brings someone into the team. It works once.

  "Alex Kim" or alex       Their name, or the username they get
  --role "Backend"         What they do. Teammates and their AI see it
  --knows api,billing      What people can ask them about
  --admin                  They may invite and remove people too
  --hours 48               How long the link works, up to 720
  --again                  The same person, coming back to their old mailbox

Example: baton invite "Alex Kim" --role Backend --knows api,billing`,
	"deploy": `baton deploy               Start a team server on this computer. It needs Docker.

  --team "Harbor"          What the team is called
  --owner renyi            Your username. --name "Renyi" if they differ
  --domain team.example.com   A server with a domain, ports 80 and 443 open.
                           It gets its own certificate
  --url https://…          The address people use, behind your own proxy or tunnel
  --port 7460              The port on this computer
  --mail-domain NAME       What comes after the @. It cannot change later
  --dir ~/baton-server     Where the settings are kept

Without --domain or --url only this computer can reach it, which is good for a try.
Run it again to update: people, mail and settings stay.

Example: baton deploy --team Harbor --owner renyi --domain team.example.com`,
}

// about finds what the help says about one command.
func about(cmd string) string {
	if text := more[cmd]; text != "" {
		return text
	}
	var out []string
	for _, line := range strings.Split(help, "\n") {
		mine := strings.HasPrefix(line, "  baton "+cmd+" ")
		if mine || len(out) > 0 && strings.HasPrefix(line, "       ") {
			out = append(out, strings.TrimPrefix(line, "  "))
		} else if len(out) > 0 {
			break
		}
	}
	return strings.Join(out, "\n")
}

// unknown says what the person may have meant, not everything there is.
func unknown(cmd string) error {
	best, off := "", 3
	for _, m := range regexp.MustCompile(`(?m)^  baton (\w+)`).FindAllStringSubmatch(help, -1) {
		if d := distance(strings.ToLower(cmd), m[1]); d < off {
			best, off = m[1], d
		}
	}
	if best != "" {
		return fmt.Errorf("Unknown command %q. Did you mean \"baton %s\"?\nAll commands: baton help", cmd, best)
	}
	return fmt.Errorf("Unknown command %q.\nAll commands: baton help", cmd)
}

// distance counts the letters to add, take away or change to get from a to b.
func distance(a, b string) int {
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	for i := range len(a) {
		diagonal := row[0]
		row[0] = i + 1
		for j := range len(b) {
			change := diagonal
			if a[i] != b[j] {
				change++
			}
			diagonal = row[j+1]
			row[j+1] = min(change, row[j]+1, diagonal+1)
		}
	}
	return row[len(b)]
}

type options struct {
	yes, admin, again, print, help, version                                                bool
	dir, domain, url, mailDomain, team, owner, name, role, knows, device, clients, addTool string
	port, hours                                                                            int
	given                                                                                  map[string]bool
}

func parse(args []string) (words []string, o options, err error) {
	f := flag.NewFlagSet("baton", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	for name, to := range map[string]*bool{"yes": &o.yes, "y": &o.yes, "admin": &o.admin, "again": &o.again, "print": &o.print, "help": &o.help, "h": &o.help, "version": &o.version, "v": &o.version} {
		f.BoolVar(to, name, false, "")
	}
	home, _ := os.UserHomeDir()
	for name, to := range map[string]*string{
		"domain": &o.domain, "url": &o.url, "mail-domain": &o.mailDomain, "team": &o.team, "owner": &o.owner, "name": &o.name,
		"role": &o.role, "knows": &o.knows, "device": &o.device, "clients": &o.clients, "add": &o.addTool,
	} {
		f.StringVar(to, name, "", "")
	}
	f.StringVar(&o.dir, "dir", filepath.Join(home, "baton-server"), "")
	f.IntVar(&o.port, "port", 0, "")
	f.IntVar(&o.hours, "hours", 0, "")
	for err = f.Parse(args); err == nil && f.NArg() > 0; err = f.Parse(f.Args()[1:]) {
		words = append(words, f.Arg(0)) // options may also come after words
	}
	o.given = map[string]bool{}
	f.Visit(func(x *flag.Flag) { o.given[x.Name] = true })
	return
}

func say(format string, args ...any) { fmt.Printf(format+"\n", args...) }

func split(s string) (out []string) {
	for _, x := range strings.Split(s, ",") {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return
}

func usage(s string) error { return errors.New("Usage: baton " + s) }

func confirm(question string, yes bool) bool {
	if yes {
		return true
	}
	if i, err := os.Stdin.Stat(); err != nil || i.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	fmt.Print(question + " [y/N] ")
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	return slices.Contains([]string{"y", "yes"}, strings.ToLower(strings.TrimSpace(line)))
}

const unchanged = "Nothing changed. Add --yes to do it without asking."

// here is a warning for a team server that others cannot reach yet.
func here(url string) string {
	if !client.IsLoopback(url) {
		return ""
	}
	return "\n\nOnly this computer can open that for now. To let others in, run deploy again with --domain or --url (see the README)."
}

func run(ctx context.Context, cmd string, args []string, o options) error {
	arg := func(i int) string {
		if i < len(args) {
			return args[i]
		}
		return ""
	}
	// Commands that need no team.
	switch cmd {
	case "mcp":
		return client.ServeMCP(version)
	case "hub":
		return server.Run(version)
	case "healthy":
		return server.Healthy()
	case "hub-setup":
		if len(args) == 0 {
			return usage("hub-setup STEP")
		}
		out, err := server.Setup(ctx, version, args[0], args[1:]...)
		fmt.Print(out)
		return err
	case "notice":
		// Runs inside an AI tool each time the user sends a message. It must never get in their way.
		defer func() { _ = recover() }()
		var in []byte
		if i, err := os.Stdin.Stat(); err == nil && i.Mode()&os.ModeCharDevice == 0 {
			in, _ = io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
		}
		if text := client.HookNotice(arg(0), in); text != "" {
			fmt.Println(text)
		}
		return nil
	case "popup": // for seeing what one looks like
		if !client.Popup(arg(0), arg(1)) {
			return errors.New("this computer cannot show desktop notifications here")
		}
		return nil
	case "setup":
		return client.SetUp(version, say)
	case "join":
		if arg(0) == "" {
			return usage("join 'LINK'")
		}
		return client.JoinTeam(ctx, client.JoinOptions{Link: arg(0), Invite: os.Getenv("BATON_INVITE"), Device: o.device, Tools: split(o.clients)}, say)
	case "deploy":
		i, err := server.Deploy(ctx, server.DeployOptions{
			Dir: o.dir, Team: o.team, Port: o.port, Domain: o.domain, URL: o.url, MailDomain: o.mailDomain,
			Owner: server.ToUsername(o.owner), OwnerName: o.name, Version: version,
		}, say)
		if err != nil {
			return err
		}
		if i.Link == "" {
			say("\n%s\n\nPeople, mail and settings were kept. Everyone gets this version with: baton update%s", client.Headline(i.Team+" is up to date."), here(i.URL))
			return nil
		}
		say("\n%s\n\nOpen this link to be its first member. Then invite the others from the page.\n\n%s\n\nIt works once, for 48 hours. No browser at hand? Paste this into a terminal instead:\n%s%s", client.Headline(i.Team+" is running."), i.Link, i.Unix, here(i.URL))
		return nil
	case "doctor":
		bad, err := client.Doctor(ctx, say)
		if err == nil && bad > 0 {
			os.Exit(1)
		}
		return err
	case "update":
		return client.Update(ctx, say)
	case "leave":
		c, err := client.LoadConfig()
		if err != nil {
			return err
		}
		if !confirm(fmt.Sprintf("Remove Baton and this device's access to %s?", c.Team), o.yes) {
			say(unchanged)
			return nil
		}
		return client.Leave(ctx, say)
	case "notify":
		return client.SetNotify(arg(0), say)
	case "clients":
		return client.SetTools(split(o.addTool), o.print, say)
	case "langmail":
		return langmail()
	}
	known := []string{"resend", "open", "phone", "invite", "device", "team", "profile", "inbox", "read", "search", "project", "devices", "revoke"}
	if !slices.Contains(known, cmd) {
		return unknown(cmd)
	}

	b, err := client.Load()
	if err != nil {
		return err
	}
	switch cmd {
	case "open":
		return b.Open(ctx, say)
	case "phone":
		return b.Phone(ctx, say)
	case "invite", "device":
		body := map[string]any{"user": b.Me()}
		if cmd == "invite" {
			if arg(0) == "" {
				return usage(`invite "Alex Kim" [--role …] [--knows a,b] [--admin] [--again]`)
			}
			// "Alex Kim" is a name, and "alex" a username.
			if first, _, more := strings.Cut(strings.TrimSpace(strings.Join(args, " ")), " "); more {
				body["user"], body["name"] = server.ToUsername(first), strings.Join(args, " ")
			} else {
				body["user"] = server.ToUsername(first)
			}
			for k, v := range map[string]any{"name": o.name, "role": o.role, "knows": split(o.knows), "admin": o.admin, "hours": o.hours, "again": o.again} {
				if o.given[k] {
					body[k] = v
				}
			}
		}
		var i client.Link
		if err := b.Hub.Call(ctx, "POST", "/api/invites", body, &i); err != nil {
			return err
		}
		if cmd == "device" {
			say("%s\n\n%s\n\nOr paste this into its terminal:\n%s\n\nEither works once, for %d hours.%s", client.Headline("Open this on your other computer."), i.Link, i.Command, i.Hours, here(i.Link))
			return nil
		}
		if i.Text == "" { // a server from before invites had words
			i.Text = i.Link
		}
		say("%s\n\n%s\n\nIt works once, for %d hours, on a phone or a computer. You will be told when they are in.%s", client.Headline("Send this to them, privately."), i.Text, i.Hours, here(i.Link))
	case "resend":
		return b.Resend(ctx, say)
	case "team":
		t, err := b.Team(ctx)
		if err != nil {
			return err
		}
		say("%s\n\n%s", client.Headline(t.Name), t.List())
	case "profile":
		change := map[string]any{}
		for k, v := range map[string]any{"name": o.name, "role": o.role, "knows": split(o.knows)} {
			if o.given[k] {
				change[k] = v
			}
		}
		me, err := b.Person(ctx, b.Me())
		if err == nil && len(change) > 0 {
			err = b.Hub.Call(ctx, "PATCH", "/api/me", change, me)
		}
		if err != nil {
			return err
		}
		say("%s", me)
	case "inbox", "read", "search", "project":
		text, err := b.Show(ctx, cmd, strings.Join(args, " "))
		if err != nil {
			return err
		}
		say("%s", text)
	case "devices":
		who := b.Me()
		if arg(0) != "" {
			m, err := b.Person(ctx, arg(0))
			if err != nil {
				return err
			}
			who = m.User
		}
		all, err := b.Devices(ctx, who)
		if err != nil {
			return err
		}
		for _, d := range all {
			say("- %s (%s), added %.10s", d.Name, d.ID, d.CreatedAt)
		}
		if len(all) == 0 {
			say("No devices.")
		}
	case "revoke":
		if arg(0) == "" {
			return usage("revoke USER [DEVICE-ID]")
		}
		m, err := b.Person(ctx, arg(0))
		if err != nil {
			return err
		}
		path := "/api/members/" + m.User
		if arg(1) != "" {
			path += "/devices/" + arg(1)
		} else if !confirm(fmt.Sprintf("Remove %s from the team and sign out all their devices? Their mail stays on the server.", m), o.yes) {
			say(unchanged)
			return nil
		}
		var r struct{ Revoked int }
		if err := b.Hub.Call(ctx, "DELETE", path, nil, &r); err != nil {
			return err
		}
		say("Signed out %d device(s).", r.Revoked)
	}
	return nil
}

// langmail starts Langmail with the saved password, so it is in no settings
// file. It may not send by itself: sending goes through Baton's checks.
func langmail() error {
	c, err := client.LoadConfig()
	if err != nil {
		return err
	}
	password, err := client.LoadPassword(c.Address)
	if err != nil {
		return err
	}
	npx, err := exec.LookPath("npx")
	if err != nil {
		return errors.New("Langmail is a Node program, and npx is not on this computer. Baton itself does not need it.")
	}
	cmd := exec.Command(npx, "-y", "langmail-mcp@3.1.0")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = append(os.Environ(), "STALWART_URL="+c.URL, "STALWART_USERNAME="+c.Address, "STALWART_PASSWORD="+password, "MCP_ACCESS=no-send")
	return cmd.Run()
}

func main() {
	words, o, err := parse(os.Args[1:])
	if err == nil {
		switch {
		case o.version:
			fmt.Println(version)
			return
		case len(words) > 0 && words[0] == "help":
			words, o.help = words[1:], true
			fallthrough
		case o.help || len(words) == 0:
			if len(words) > 0 {
				if text := about(words[0]); text != "" {
					fmt.Println(text)
					return
				}
				err = unknown(words[0])
				break
			}
			fmt.Printf(help, version)
			return
		}
	}
	if err == nil {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		err = run(ctx, words[0], words[1:], o)
		stop()
	}
	if name, isOption := strings.CutPrefix(fmt.Sprint(err), "flag provided but not defined: -"); isOption {
		err = fmt.Errorf("Unknown option --%s. What there is: %s --help", name, strings.TrimSpace("baton "+strings.Join(words, " ")))
	}
	if err != nil {
		text := err.Error()
		fmt.Fprintln(os.Stderr, strings.ToUpper(text[:1])+text[1:])
		os.Exit(1)
	}
}
