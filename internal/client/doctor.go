package client

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/reny1cao/baton/internal/jmap"
)

// Doctor checks everything a person depends on, and returns how much is wrong.
func Doctor(ctx context.Context, version string, say Printer) (bad int, err error) {
	b, err := Load()
	if err != nil {
		return 1, err
	}
	check := func(what string, fn func() (string, error)) {
		if s, err := fn(); err != nil {
			bad++
			say("✗ %s: %v", what, err)
		} else {
			say("✓ %s: %s", what, s)
		}
	}
	check("Team server", func() (string, error) {
		t, err := b.Team(ctx)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%d people on %s", len(t.Members), b.Config.Team), nil
	})
	check("Mailbox", func() (string, error) {
		m, err := b.mailbox.Sync(ctx)
		return fmt.Sprintf("%d messages for %s", len(m), b.Config.Address), err
	})
	check("Shared record", func() (string, error) {
		r, err := b.shared(ctx)
		if err != nil {
			return "", err
		}
		if r == nil {
			return "none on this server yet. Deploying it again adds one", nil
		}
		m, err := r.Sync(ctx)
		return fmt.Sprintf("%d project messages, the same for everyone", len(m)), err
	})
	check("Delivery", func() (string, error) {
		m, err := b.mailbox.Missed(ctx)
		if err != nil || len(m) == 0 {
			return "everything you sent arrived", err
		}
		return "", fmt.Errorf("%s. Send them again with: %s resend", listMissed(m), CommandName())
	})
	check("Sender check", func() (string, error) { return b.forge(ctx) })
	check("Program", func() (string, error) {
		if !exists(program()) {
			return "", errors.New("missing. Run the line from a new invite again")
		}
		if t, err := b.Team(ctx); err == nil && newer(t.Version, version) {
			return "", fmt.Errorf("this is version %s, and your team server has %s. Get it with: %s update", version, t.Version, CommandName())
		}
		return version + " in " + program(), nil
	})
	check("Open AI tools", func() (string, error) {
		// Right after an update they need a moment.
		for end := time.Now().Add(2 * renewEvery); time.Now().Before(end); time.Sleep(time.Second) {
			if late, _ := oldCopies(func(v string) bool { return newer(version, v) }); len(late) == 0 {
				break
			}
		}
		apps, certain := oldCopies(func(v string) bool { return older(v, version) })
		if len(apps) > 0 {
			return "", fmt.Errorf("an older Baton still runs in %s. A restart changes that", andList(apps))
		}
		if !certain {
			return "restart any that is open since before version 0.2.2", nil
		}
		return "none runs an older Baton", nil
	})
	var without []string
	check("AI tools", func() (string, error) {
		var on, other []string
		for _, t := range Tools {
			switch at := t.starts(); {
			case at == "" && t.found():
				without = append(without, t.Name)
			case at == "":
			case samePath(at, program()):
				on = append(on, t.Name)
			default:
				other = append(other, t.Name)
			}
		}
		switch {
		case len(other) > 0:
			return "", fmt.Errorf("%s would start another Baton than this one. Set it up again with: %s clients", andList(other), CommandName())
		case len(on) > 0:
			return "set up in " + andList(on), nil
		case len(without) > 0:
			return "", fmt.Errorf("Baton is not set up in any. Do it with: %s clients", CommandName())
		}
		return "", errors.New("none found on this computer")
	})
	if len(without) > 0 {
		say("  Not set up in %s. To add Baton there: %s clients", andList(without), CommandName())
	}
	if b.quiet() {
		say("  Notifications are off. Turn them on with: %s notify on", CommandName())
	} else {
		TestPopup(say)
	}
	return bad, nil
}

func listMissed(all []Missed) string {
	n := map[string]int{}
	for _, m := range all {
		for _, to := range m.To {
			who, _, _ := strings.Cut(to, "@")
			if who == recordUser {
				who = "the shared record"
			}
			n[who]++
		}
	}
	var say []string
	for _, who := range slices.Sorted(maps.Keys(n)) {
		say = append(say, fmt.Sprintf("%d never reached %s", n[who], who))
	}
	return strings.Join(say, ", ")
}

// Resend delivers what the server once refused.
func (b *Baton) Resend(ctx context.Context, say Printer) error {
	before, err := b.mailbox.Missed(ctx)
	if err != nil {
		return err
	}
	if len(before) == 0 {
		say("Everything you sent arrived.")
		return nil
	}
	say("Sending again: %s.", listMissed(before))
	if err := b.mailbox.Resend(ctx, before); err != nil {
		return err
	}
	after, err := b.mailbox.Missed(ctx)
	if err != nil {
		return err
	}
	if len(after) > 0 {
		return fmt.Errorf("Still refused: %s. Someone who has left has no mailbox. Otherwise try again in an hour.", listMissed(after))
	}
	say("All of it has arrived now.")
	return nil
}

// forge sends this person a message that claims to be from someone else, and sees that it is caught.
func (b *Baton) forge(ctx context.Context) (string, error) {
	box := b.mailbox
	if _, err := box.Sync(ctx); err != nil {
		return "", err
	}
	_, domain, _ := strings.Cut(b.Config.Address, "@")
	subject, forged := fmt.Sprintf("Baton check %d", time.Now().UnixNano()), "someone-else@"+domain
	me := []any{map[string]any{"email": b.Config.Address}}
	var made struct{ NotCreated map[string]any }
	err := box.Do(ctx,
		jmap.Call{Method: "Email/set", Args: map[string]any{"create": map[string]any{"m": map[string]any{
			"mailboxIds": map[string]bool{box.folders.drafts: true}, "from": []any{map[string]any{"email": forged}}, "to": me, "subject": subject,
			"header:Return-Path:asRaw": " <" + forged + ">", "bodyStructure": map[string]any{"type": "text/plain", "partId": "t"},
			"bodyValues": map[string]any{"t": map[string]any{"value": "Baton checks that forged senders are caught."}},
		}}}, Out: &made},
		jmap.Call{Method: "EmailSubmission/set", Args: map[string]any{
			"create":                map[string]any{"s": map[string]any{"identityId": box.identity, "emailId": "#m", "envelope": map[string]any{"mailFrom": me[0], "rcptTo": me}}},
			"onSuccessDestroyEmail": []string{"#s"},
		}})
	if err != nil {
		return "", err
	}
	if made.NotCreated["m"] != nil {
		return "the server refuses forged senders", nil
	}
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		msgs, err := box.Sync(ctx)
		if err != nil {
			return "", err
		}
		for _, m := range msgs {
			if m.Env.Packet == nil || m.Env.Packet.Title != subject {
				continue
			}
			_ = box.Do(ctx, jmap.Call{Method: "Email/set", Args: map[string]any{"destroy": []string{m.EID}}})
			if m.From == "someone-else" {
				return "", errors.New("a forged sender was believed. Run baton deploy again on the server")
			}
			return "forged senders are caught", nil
		}
	}
	return "", errors.New("the test message did not arrive")
}
