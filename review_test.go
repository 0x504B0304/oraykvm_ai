package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func reviewFixture(t *testing.T) (*server, string) {
	t.Helper()
	s := &server{origin: "http://127.0.0.1:8317", source: "venc", review: true, cloud: provider{"https://stub.invalid/responses", "fake", "fake"}}
	s.publish(frame{epoch: 1, at: time.Now().Add(-2 * time.Second)})
	s.publish(frame{epoch: 1, at: time.Now()})
	jpg, err := files.ReadFile("fixture/4.jpg")
	if err != nil {
		t.Fatal(err)
	}
	return s, `{"task":"test","image":"data:image/jpeg;base64,` + base64.StdEncoding.EncodeToString(jpg) + `","frame":%d,"lease":%s}`
}

const reviewLease = `{"cloud":true,"frame":2,"epoch":1}`

func TestSingleReviewBudget(t *testing.T) {
	s, format := reviewFixture(t)
	s.singleReview = true
	s.calls = 1 // a prior lease consumed the budget, even on provider error
	lease := post(t, s, "lease", reviewLease, s.origin, 200)
	post(t, s, "decide", fmt.Sprintf(format, 2, lease), s.origin, 409)
	if s.calls != 1 || s.observations != 0 {
		t.Fatal("second decision admitted")
	}
}

func TestReview(t *testing.T) {
	original := http.DefaultTransport
	defer func() { http.DefaultTransport = original }()
	for _, kind := range []string{"finish", "ask", "click"} {
		t.Run(kind, func(t *testing.T) {
			s, format := reviewFixture(t)
			calls := 0
			http.DefaultTransport = mockTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				var req struct {
					Instructions string
					Store        *bool
				}
				if json.NewDecoder(r.Body).Decode(&req) != nil || req.Instructions != readOnlyInstruction || req.Store == nil || *req.Store {
					t.Error("wrong policy")
				}
				answer := `{"type":"` + kind + `","note":"4"}`
				if kind == "click" {
					answer = `{"type":"click","x":390,"y":300,"note":"4"}`
				}
				events := fmt.Sprintf("data: {\"type\":\"response.output_text.delta\",\"delta\":%q}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n", answer)
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(events))}, nil
			})
			for _, body := range []string{`{}`, `{"cloud":true,"multi":true,"frame":2,"epoch":1}`, `{"cloud":true,"frame":1,"epoch":1}`, `{"cloud":true,"frame":2,"epoch":2}`} {
				post(t, s, "lease", body, s.origin, 409)
			}
			lease := post(t, s, "lease", reviewLease, s.origin, 200)
			s.publish(frame{epoch: 1, at: time.Now()})
			for _, path := range []string{"prepare", "action", "receipt"} {
				post(t, s, path, `{}`, s.origin, 403)
			}
			post(t, s, "decide", fmt.Sprintf(format, 2, `"wrong"`), s.origin, 409)
			post(t, s, "decide", fmt.Sprintf(format, 3, lease), s.origin, 409)
			body := fmt.Sprintf(format, 2, lease)
			s.history[2].at = time.Now().Add(-31 * time.Second)
			post(t, s, "decide", body, s.origin, 409)
			s.history[2].at = time.Now().Add(-10 * time.Second)
			want := 200
			if kind == "click" {
				want = 502
			}
			out := post(t, s, "decide", body, s.origin, want)
			if want == 200 && !strings.Contains(out, `"type":"`+kind+`"`) {
				t.Fatal("wrong answer")
			}
			s.lastCall = time.Time{}
			post(t, s, "decide", body, s.origin, 409)
			if calls != 1 || s.pending != nil || s.clicks != 0 || s.stepLimit != 0 {
				t.Fatal("unexpected review effects")
			}
		})
	}
}

func TestReviewSignalLoss(t *testing.T) {
	original := http.DefaultTransport
	defer func() { http.DefaultTransport = original }()
	for _, loss := range []string{"eof", "stalled"} {
		t.Run(loss, func(t *testing.T) {
			s, format := reviewFixture(t)
			started := make(chan struct{})
			http.DefaultTransport = mockTransport(func(r *http.Request) (*http.Response, error) {
				close(started)
				<-r.Context().Done()
				return nil, r.Context().Err()
			})
			lease := post(t, s, "lease", reviewLease, s.origin, 200)
			done := make(chan int, 1)
			go func() { done <- simulatePOST(s, "decide", fmt.Sprintf(format, 2, lease)).Code }()
			select {
			case <-started:
			case <-time.After(2 * time.Second):
				t.Fatal("request not started")
			}
			if loss == "eof" {
				s.mu.Lock()
				s.invalidate()
				s.mu.Unlock()
			}
			select {
			case code := <-done:
				if code != 409 || s.lease != "" || s.reviewFrame != 0 || s.cancelModel != nil {
					t.Fatal("request survived signal loss")
				}
			case <-time.After(1500 * time.Millisecond):
				t.Fatal("request not cancelled")
			}
			post(t, s, "heartbeat", `{"lease":`+lease+`}`, s.origin, 409)
		})
	}
}
