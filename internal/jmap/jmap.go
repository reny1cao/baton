// Package jmap is a small JMAP client (RFC 8620 and 8621): only the calls Baton makes.
package jmap

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"
)

var MailUsing = []string{"urn:ietf:params:jmap:core", "urn:ietf:params:jmap:mail", "urn:ietf:params:jmap:submission"}

// Error is a refusal, by the server or on the way to it.
type Error struct {
	Type, Message string
	// Who did not get a message that others got.
	Missed []string
}

func (e *Error) Error() string { return e.Message }

// Is reports whether err is a JMAP error of this type.
func Is(err error, kind string) bool {
	var e *Error
	return errors.As(err, &e) && e.Type == kind
}

func Basic(user, password string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+password))
}

// Call is one method call. The answer is decoded into Out when it is set.
type Call struct {
	Method string
	Args   map[string]any
	Out    any
}

type Session struct {
	AccountID                                   string
	apiURL, uploadURL, downloadURL, eventSource string
}

type Client struct {
	Base  string // without a slash at the end
	Auth  string
	Using []string
	HTTP  *http.Client

	mu      sync.Mutex
	session *Session
}

// NoRedirects is how every request is made: a password never follows a redirect.
func NoRedirects(*http.Request, []*http.Request) error {
	return errors.New("the Baton server tried to send this elsewhere")
}

// Unreachable explains a connection that failed, without the noise.
func Unreachable(base string, err error) error {
	var dns *net.DNSError
	why := ""
	switch {
	case errors.As(err, &dns):
		why = " (its name was not found)"
	case errors.Is(err, syscall.ECONNREFUSED):
		why = " (nothing answers there)"
	case errors.Is(err, context.DeadlineExceeded):
		why = " (it took too long)"
	case strings.Contains(err.Error(), "certificate"):
		why = " (its certificate is not accepted)"
	}
	return &Error{Type: "unreachable", Message: "Cannot reach the Baton server at " + base + why + "."}
}

func (c *Client) do(ctx context.Context, method, u, contentType string, body []byte, limit time.Duration) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	for wait := time.Second; ; wait *= 2 {
		data, err := c.once(ctx, method, u, contentType, body)
		if !Is(err, "http-429") || wait > 8*time.Second {
			return data, err
		}
		// Too many requests at the moment. It has done nothing with this one.
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return nil, err
		}
	}
}

func (c *Client) once(ctx context.Context, method, u, contentType string, body []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, u, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", c.Auth)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return nil, Unreachable(c.Base, err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, Unreachable(c.Base, err)
	}
	if res.StatusCode == 401 || res.StatusCode == 403 {
		return nil, &Error{Type: "auth", Message: "The Baton server rejected this device. Its access may have been revoked: ask an admin for a new invite."}
	}
	if res.StatusCode/100 != 2 {
		return nil, &Error{Type: fmt.Sprintf("http-%d", res.StatusCode), Message: fmt.Sprintf("The Baton server answered %d: %.300s", res.StatusCode, data)}
	}
	return data, nil
}

// The server advertises its own public address. Keep the path and stay on the
// address this person connected to, so the password never goes elsewhere.
func (c *Client) local(u string) string {
	if _, rest, ok := strings.Cut(u, "://"); ok {
		_, path, _ := strings.Cut(rest, "/")
		return c.Base + "/" + path
	}
	return c.Base + "/" + strings.TrimPrefix(u, "/")
}

func (c *Client) Session(ctx context.Context) (*Session, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.session != nil {
		return c.session, nil
	}
	data, err := c.do(ctx, "GET", c.Base+"/jmap/session", "", nil, 30*time.Second)
	if err != nil {
		return nil, err
	}
	var s struct {
		APIURL          string                     `json:"apiUrl"`
		UploadURL       string                     `json:"uploadUrl"`
		DownloadURL     string                     `json:"downloadUrl"`
		EventSourceURL  string                     `json:"eventSourceUrl"`
		Accounts        map[string]json.RawMessage `json:"accounts"`
		PrimaryAccounts map[string]string          `json:"primaryAccounts"`
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, &Error{Type: "session", Message: "The address answers, but it is not a Baton server."}
	}
	id := s.PrimaryAccounts[c.Using[1]]
	for k := range s.Accounts {
		if id == "" {
			id = k
		}
	}
	if id == "" {
		return nil, &Error{Type: "no-account", Message: "This login has no mailbox."}
	}
	c.session = &Session{id, c.local(s.APIURL), c.local(s.UploadURL), c.local(s.DownloadURL), c.local(s.EventSourceURL)}
	return c.session, nil
}

// Do runs calls in one request. It fails when any method fails.
func (c *Client) Do(ctx context.Context, calls ...Call) error {
	s, err := c.Session(ctx)
	if err != nil {
		return err
	}
	list := make([]any, len(calls))
	for i, call := range calls {
		args := map[string]any{"accountId": s.AccountID}
		for k, v := range call.Args {
			args[k] = v
		}
		list[i] = []any{call.Method, args, fmt.Sprint(i)}
	}
	body, err := json.Marshal(map[string]any{"using": c.Using, "methodCalls": list})
	if err != nil {
		return err
	}
	data, err := c.do(ctx, "POST", s.apiURL, "application/json", body, 30*time.Second)
	if err != nil {
		return err
	}
	var r struct {
		MethodResponses [][3]json.RawMessage `json:"methodResponses"`
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return err
	}
	for _, m := range r.MethodResponses {
		var name, id string
		_ = json.Unmarshal(m[0], &name)
		_ = json.Unmarshal(m[2], &id)
		if name == "error" {
			var e struct{ Type, Description string }
			_ = json.Unmarshal(m[1], &e)
			if e.Description == "" {
				e.Description = e.Type
			}
			return &Error{Type: e.Type, Message: e.Description}
		}
		for i, call := range calls {
			if id == fmt.Sprint(i) && call.Out != nil {
				if err := json.Unmarshal(m[1], call.Out); err != nil {
					return fmt.Errorf("%s: %w", call.Method, err)
				}
			}
		}
	}
	return nil
}

const fileTimeout = 5 * time.Minute

func (c *Client) Upload(ctx context.Context, data []byte, contentType string) (string, error) {
	s, err := c.Session(ctx)
	if err != nil {
		return "", err
	}
	out, err := c.do(ctx, "POST", strings.ReplaceAll(s.uploadURL, "{accountId}", s.AccountID), contentType, data, fileTimeout)
	if err != nil {
		return "", err
	}
	var r struct{ BlobID string }
	err = json.Unmarshal(out, &r)
	return r.BlobID, err
}

func (c *Client) Download(ctx context.Context, blob, contentType string) ([]byte, error) {
	s, err := c.Session(ctx)
	if err != nil {
		return nil, err
	}
	u := strings.NewReplacer("{accountId}", url.PathEscape(s.AccountID), "{blobId}", url.PathEscape(blob),
		"{name}", "file", "{type}", url.QueryEscape(contentType)).Replace(s.downloadURL)
	return c.do(ctx, "GET", u, "", nil, fileTimeout)
}

// WaitForChange returns true when mail changes, and false after d. Without push it pauses a little instead.
// Nothing tells of what came before the server listens, so missed can look for that then.
func (c *Client) WaitForChange(ctx context.Context, d time.Duration, missed func() bool) bool {
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	if s, err := c.Session(ctx); err == nil {
		u := strings.NewReplacer("{types}", "Email", "{closeafter}", "state", "{ping}", "30").Replace(s.eventSource)
		if req, err := http.NewRequestWithContext(ctx, "GET", u, nil); err == nil {
			req.Header.Set("Authorization", c.Auth)
			req.Header.Set("Accept", "text/event-stream")
			if res, err := c.HTTP.Do(req); err == nil {
				if res.StatusCode == 200 {
					if missed != nil && missed() {
						res.Body.Close()
						return true
					}
					for lines := bufio.NewScanner(res.Body); lines.Scan(); {
						if strings.TrimSpace(strings.TrimPrefix(lines.Text(), "event:")) == "state" {
							res.Body.Close()
							return true
						}
					}
				}
				res.Body.Close()
			}
		}
	}
	// No push, or the stream dropped: wait a little so a caller's loop cannot spin.
	select {
	case <-ctx.Done():
		return false
	case <-time.After(max(0, min(3*time.Second, d-time.Since(start)))):
		return true
	}
}
