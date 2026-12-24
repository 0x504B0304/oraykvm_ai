package main

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func simulatePOST(s *server, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", s.origin+"/api/"+path, strings.NewReader(body))
	r.Header.Set("Origin", s.origin)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, r)
	return w
}

func TestConcurrentApprovals(t *testing.T) {
	s := &server{origin: "http://127.0.0.1:8311", source: "simulator"}
	lease := post(t, s, "lease", `{"multi":true}`, s.origin, 200)
	fanout := func(path, body string, want int) {
		t.Helper()
		out := make(chan *httptest.ResponseRecorder, 8)
		for range cap(out) {
			go func() { out <- simulatePOST(s, path, body) }()
		}
		first := ""
		for range cap(out) {
			w := <-out
			switch w.Code {
			case 200:
				want--
				if first != "" && first != w.Body.String() {
					t.Fatal("inconsistent responses")
				}
				first = w.Body.String()
			case 409:
			default:
				t.Fatal(path, w.Code)
			}
		}
		if want != 0 {
			t.Fatal(path, "unexpected count")
		}
	}
	for step := 1; step <= 6; step++ {
		s.publish(frame{epoch: 1, at: time.Now()})
		body := fmt.Sprintf(`{"lease":%s,"based":%d,"epoch":1,"x":390,"y":160}`, lease, s.f.id)
		if step == 6 {
			fanout("prepare", body, 0)
			break
		}
		fanout("prepare", body, 1)
		s.publish(frame{epoch: 1, at: time.Now()})
		fanout("action", fmt.Sprintf(`{"lease":%s,"id":%q,"checked":%d}`, lease, s.pending.ID, s.f.id), 8)
		if s.clicks != step || len(s.receipts) != step {
			t.Fatal("duplicate commit")
		}
	}
}

type mockTransport func(*http.Request) (*http.Response, error)

func (f mockTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestModelCancellation(t *testing.T) {
	// Synthetic transport: no DNS, network or credentials. These tests are serial.
	original := http.DefaultTransport
	defer func() { http.DefaultTransport = original }()
	for _, tc := range []string{"stop", "expiry", "renew"} {
		t.Run(tc, func(t *testing.T) {
			s := &server{source: "simulator", origin: "http://127.0.0.1:8311", cloud: provider{"https://stub.invalid/responses", "fake", "fake"}}
			started := make(chan struct{})
			done := make(chan *httptest.ResponseRecorder, 1)
			http.DefaultTransport = mockTransport(func(r *http.Request) (*http.Response, error) {
				close(started)
				<-r.Context().Done()
				return nil, r.Context().Err()
			})
			lease := post(t, s, "lease", `{"cloud":true}`, s.origin, 200)
			s.publish(frame{epoch: 1, at: time.Now()})
			post(t, s, "prepare", `{"lease":`+lease+`,"based":1,"epoch":1,"x":390,"y":160}`, s.origin, 409)
			jpg, _ := files.ReadFile("fixture/0.jpg")
			body := fmt.Sprintf(`{"lease":%s,"task":"test","frame":1,"image":"data:image/jpeg;base64,%s"}`, lease, base64.StdEncoding.EncodeToString(jpg))
			if tc != "stop" {
				s.until = time.Now().Add(300 * time.Millisecond)
			}
			go func() { done <- simulatePOST(s, "decide", body) }()
			select {
			case <-started:
			case <-time.After(time.Second):
				t.Fatal("not started")
			}
			if tc == "renew" {
				post(t, s, "heartbeat", `{"lease":`+lease+`}`, s.origin, 200)
				select {
				case <-done:
					t.Fatal("cancelled despite heartbeat")
				case <-time.After(400 * time.Millisecond):
				}
			}
			if tc != "expiry" {
				post(t, s, "stop", `{}`, s.origin, 200)
			}
			select {
			case w := <-done:
				if w.Code != 409 || s.pending != nil || s.cancelModel != nil || s.clicks != 0 {
					t.Fatal("unexpected decision state", w.Code)
				}
			case <-time.After(time.Second):
				t.Fatal("request not cancelled")
			}
			post(t, s, "lease", `{}`, s.origin, 200)
		})
	}
}
