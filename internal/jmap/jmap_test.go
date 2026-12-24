package jmap

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestWhatCameBeforeTheServerListensIsNotMissed(t *testing.T) {
	var listening atomic.Bool
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/jmap/events" {
			_, _ = w.Write([]byte(`{"accounts":{"a":{}},"apiUrl":"/jmap","uploadUrl":"/up","downloadUrl":"/down","eventSourceUrl":"/jmap/events"}`))
			return
		}
		listening.Store(true)
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		<-r.Context().Done() // it says nothing: that change was before
	}))
	defer s.Close()
	c := &Client{Base: s.URL, Using: MailUsing, HTTP: s.Client()}
	start := time.Now()
	if !c.WaitForChange(t.Context(), 20*time.Second, func() bool {
		if !listening.Load() {
			t.Error("asked too early: something can still come unnoticed")
		}
		return true
	}) || time.Since(start) > 5*time.Second {
		t.Error("it waited for something that was there", time.Since(start))
	}
	start = time.Now()
	c.WaitForChange(t.Context(), 200*time.Millisecond, func() bool { return false })
	if time.Since(start) < 150*time.Millisecond {
		t.Error("nothing was there, and it did not wait")
	}
}
