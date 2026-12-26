package server

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/reny1cao/baton/internal/client"
	"github.com/reny1cao/baton/internal/jmap"
)

// The only Stalwart-specific code: first-time setup, accounts and per-device
// passwords. Everything else speaks plain JMAP.

const (
	devicePrefix = "baton:"
	recordUser   = "team"
	recordDevice = "hub"
)

// The record can only be read, and only through the hub.
var readPermissions = []string{
	"authenticate", "jmapCoreEcho", "jmapMailboxGet", "jmapMailboxQuery", "jmapMailboxChanges", "jmapThreadGet", "jmapThreadChanges",
	"jmapEmailGet", "jmapEmailQuery", "jmapEmailChanges", "jmapEmailQueryChanges", "jmapBlobGet", "jmapBlobLookup",
}

// A device password can use mail and nothing else: it cannot change the
// account, make more passwords, or sign in to IMAP, calendars or files.
var devicePermissions = append([]string{
	"jmapEmailCreate", "jmapEmailUpdate", "jmapEmailDestroy", "jmapIdentityGet", "jmapIdentityChanges",
	"jmapEmailSubmissionGet", "jmapEmailSubmissionQuery", "jmapEmailSubmissionCreate", "jmapBlobUpload", "emailSend", "emailReceive",
}, readPermissions...)

type stalwart struct{ *jmap.Client }

type object = map[string]any

func newStalwart(url, admin, password string) *stalwart {
	return &stalwart{&jmap.Client{
		Base: url, Auth: jmap.Basic(admin, password), Using: []string{"urn:ietf:params:jmap:core", "urn:stalwart:jmap"},
		HTTP: &http.Client{CheckRedirect: jmap.NoRedirects},
	}}
}

type setProblem struct {
	Type, Description string
	Properties        []string
}
type setResult struct {
	Created                              map[string]struct{ ID, Secret string }
	NotCreated, NotUpdated, NotDestroyed map[string]setProblem
}

func (s *stalwart) set(ctx context.Context, kind string, args object) (*setResult, error) {
	var r setResult
	if err := s.Do(ctx, jmap.Call{Method: kind + "/set", Args: args, Out: &r}); err != nil {
		return nil, err
	}
	for _, m := range []map[string]setProblem{r.NotCreated, r.NotUpdated, r.NotDestroyed} {
		for _, p := range m {
			text := p.Description
			if text == "" {
				text = p.Type
			}
			if len(p.Properties) > 0 {
				text += " (" + strings.Join(p.Properties, ", ") + ")"
			}
			return nil, &jmap.Error{Type: p.Type, Message: kind + ": " + text}
		}
	}
	return &r, nil
}

func (s *stalwart) waitReady(ctx context.Context, d time.Duration) error {
	for end := time.Now().Add(d); ; time.Sleep(200 * time.Millisecond) {
		_, err := s.Session(ctx)
		if err == nil || jmap.Is(err, "auth") || time.Now().After(end) {
			return err
		}
	}
}

// bootstrap completes first-time setup. It is true when it did, and the server must restart.
func (s *stalwart) bootstrap(ctx context.Context, hostname, domain string) (bool, error) {
	_, err := s.set(ctx, "x:Bootstrap", object{"update": object{"singleton": object{
		"defaultHostname": hostname, "defaultDomain": domain, "requestTlsCertificate": false, "generateDkimKeys": false,
		"tracer": object{"@type": "Stdout", "enable": true, "level": "info", "ansi": false, "multiline": false},
	}}})
	// Refused outside setup mode: already done.
	if slices.ContainsFunc([]string{"forbidden", "unknownMethod", "notFound", "singleton", "invalidPatch"}, func(t string) bool { return jmap.Is(err, t) }) {
		return false, nil
	}
	return err == nil, err
}

// configure makes it a private Baton server. Safe to repeat; the server must restart after.
func (s *stalwart) configure(ctx context.Context) error {
	for _, x := range []struct {
		kind   string
		change object
	}{
		// Everyone reaches Stalwart through the hub, so take the client address from
		// the hub's header. Otherwise one person's typos would ban the whole team.
		// Everyone reads the shared record with one login, so 1000 requests a minute are soon used up.
		{"x:Http", object{"clientIpSource": "xForwardedFor", "forwardedHops": 1, "usePermissiveCors": false, "rateLimitAuthenticated": object{"count": 20_000, "period": 60_000}}},
		// Always stamp the real sender on top. By default Stalwart skips this when a
		// message already carries a Return-Path, so a teammate could supply their own.
		{"x:MtaStageData", object{"addReturnPathHeader": object{"else": "true"}}},
		// One person may have several AI tools open at once, and everyone reads the shared record with one login.
		{"x:Jmap", object{"maxConcurrentRequests": 64}},
		// By default one odd request, or a few wrong passwords, ban an address for good,
		// and with it everyone in the same office. The passwords here are too long to guess.
		{"x:Security", object{"authBanRate": nil, "scanBanRate": nil, "abuseBanRate": nil, "loiterBanRate": nil, "scanBanPaths": object{}}},
		// Every computer a person joins with has a password of its own. The default is 5.
		{"x:Authentication", object{"maxAppPasswords": 100}},
		// Refuse addresses outside the team, when a message is submitted. By default
		// everyone after the 100th, or after five who cannot get it, is refused as well.
		{"x:MtaStageRcpt", object{"allowRelaying": object{"else": "false"}, "maxRecipients": object{"else": "10000"}, "maxFailures": object{"else": "10000"}, "waitOnFail": object{"else": "0s"}}},
	} {
		if _, err := s.set(ctx, x.kind, object{"update": object{"singleton": x.change}}); err != nil {
			return err
		}
	}
	var banned struct{ IDs []string }
	if err := s.Do(ctx, jmap.Call{Method: "x:BlockedIp/query", Args: object{}, Out: &banned}); err != nil {
		return err
	}
	if len(banned.IDs) > 0 {
		if _, err := s.set(ctx, "x:BlockedIp", object{"destroy": banned.IDs}); err != nil {
			return err
		}
	}
	// By default the whole team together can send one person 25 messages an hour.
	// That is meant for strangers on the internet. Only an agent that has run away
	// sends 300 an hour to the same person.
	var old struct{ IDs []string }
	if err := s.Do(ctx, jmap.Call{Method: "x:MtaInboundThrottle/query", Args: object{}, Out: &old}); err != nil {
		return err
	}
	limit := object{"description": "One person to one person", "enable": true, "key": object{"sender": true, "rcpt": true}, "match": object{"match": object{}, "else": "true"}, "rate": object{"count": 300, "period": 3_600_000}}
	if _, err := s.set(ctx, "x:MtaInboundThrottle", object{"destroy": old.IDs, "create": object{"a": limit}}); err != nil {
		return err
	}
	// Only the web port is needed, and it is only reachable through the hub.
	var r struct{ List []struct{ ID, Name string } }
	if err := s.Do(ctx, jmap.Call{Method: "x:NetworkListener/get", Args: object{"ids": nil}, Out: &r}); err != nil {
		return err
	}
	var extra []string
	for _, l := range r.List {
		if l.Name != "http" {
			extra = append(extra, l.ID)
		}
	}
	if extra == nil {
		return nil
	}
	_, err := s.set(ctx, "x:NetworkListener", object{"destroy": extra})
	return err
}

// account finds a mailbox and whose it is. The id is empty when there is none.
func (s *stalwart) account(ctx context.Context, user, domain string) (id, name string, err error) {
	var found struct{ IDs []string }
	if err := s.Do(ctx, jmap.Call{Method: "x:Account/query", Args: object{"filter": object{"name": user}}, Out: &found}); err != nil || len(found.IDs) == 0 {
		return "", "", err
	}
	var r struct {
		List []struct{ ID, EmailAddress, Description string }
	}
	if err := s.Do(ctx, jmap.Call{Method: "x:Account/get", Args: object{"ids": found.IDs, "properties": []string{"id", "emailAddress", "description"}}, Out: &r}); err != nil {
		return "", "", err
	}
	for _, a := range r.List {
		if a.EmailAddress == user+"@"+domain {
			return a.ID, a.Description, nil
		}
	}
	return "", "", nil
}

type login struct {
	user, name, domain, device string
	permissions                []string
}

// addDevice creates the mailbox if needed, then a password for this one device.
func (s *stalwart) addDevice(ctx context.Context, l login) (password, device string, err error) {
	id, _, err := s.account(ctx, l.user, l.domain)
	if err != nil {
		return "", "", err
	}
	if id == "" {
		var d struct{ IDs []string }
		if err := s.Do(ctx, jmap.Call{Method: "x:Domain/query", Args: object{"filter": object{"name": l.domain}}, Out: &d}); err != nil {
			return "", "", err
		}
		if len(d.IDs) == 0 {
			return "", "", fmt.Errorf("the mail server does not serve %s", l.domain)
		}
		r, err := s.set(ctx, "x:Account", object{"create": object{"a": object{"@type": "User", "domainId": d.IDs[0], "name": l.user, "description": l.name, "roles": object{"@type": "User"}}}})
		if err != nil {
			return "", "", err
		}
		id = r.Created["a"].ID
	}
	allowed := object{}
	for _, p := range l.permissions {
		allowed[p] = true
	}
	r, err := s.set(ctx, "x:AppPassword", object{"accountId": id, "create": object{"p": object{
		"description": devicePrefix + l.device, "allowedIps": object{}, "permissions": object{"@type": "Replace", "permissions": allowed},
	}}})
	if err != nil {
		return "", "", err
	}
	return r.Created["p"].Secret, r.Created["p"].ID, nil
}

func (s *stalwart) devices(ctx context.Context, user, domain string) (out []client.Device, err error) {
	out = []client.Device{}
	id, _, err := s.account(ctx, user, domain)
	if err != nil || id == "" {
		return out, err
	}
	var r struct {
		List []struct{ ID, Description, CreatedAt string }
	}
	err = s.Do(ctx, jmap.Call{Method: "x:AppPassword/get", Args: object{"accountId": id, "ids": nil}, Out: &r})
	for _, d := range r.List {
		if name, ok := strings.CutPrefix(d.Description, devicePrefix); ok {
			out = append(out, client.Device{ID: d.ID, Name: name, CreatedAt: d.CreatedAt})
		}
	}
	return out, err
}

func (s *stalwart) revoke(ctx context.Context, user, domain, device string) error {
	id, _, err := s.account(ctx, user, domain)
	if err != nil {
		return err
	}
	_, err = s.set(ctx, "x:AppPassword", object{"accountId": id, "destroy": []string{device}})
	return err
}
