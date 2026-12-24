package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func post(t *testing.T, s *server, path, body, origin string, want int, cookie ...string) string {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", s.origin+"/api/"+path, strings.NewReader(body))
	r.Header.Set("Origin", origin)
	r.Header.Set("Content-Type", "application/json")
	if len(cookie) > 0 {
		r.Header.Set("Cookie", "__Host-a2="+cookie[0])
	}
	s.handler().ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
	}
	return strings.TrimSpace(w.Body.String())
}
func TestGuard(t *testing.T) {
	const origin = "http://127.0.0.1:8311"
	s := &server{origin: origin, source: "simulator"}
	lease := post(t, s, "lease", `{}`, origin, 200)
	if lease != `"`+s.lease+`"` {
		t.Fatal("lease")
	}
	s.publish(frame{epoch: 1, at: time.Now().Add(-2 * time.Second)})
	post(t, s, "lease", `{}`, origin, 409)
	post(t, s, "stop", `{}`, "https://unknown.invalid", 403)
	build := func(base int) string {
		return fmt.Sprintf(`{"lease":%s,"based":%d,"epoch":1,"x":390,"y":160}`, lease, base)
	}
	post(t, s, "prepare", build(1), origin, 409)
	s.publish(frame{epoch: 1, at: time.Now()})
	post(t, s, "prepare", strings.Replace(build(2), `"epoch":1`, `"epoch":2`, 1), origin, 409)
	post(t, s, "prepare", strings.Replace(build(2), "390", "960", 1), origin, 409)
	var p candidate
	if json.Unmarshal([]byte(post(t, s, "prepare", build(2), origin, 200)), &p) != nil || p.ID == "" || p.X != 390 || p.Y != 160 || p.Seq != 1 || p.Based != 2 {
		t.Fatal("bad proposal")
	}
	post(t, s, "prepare", build(2), origin, 409)
	s.publish(frame{epoch: 1, at: time.Now()})
	data := fmt.Sprintf(`{"lease":%s,"id":%q,"checked":3}`, lease, p.ID)
	post(t, s, "action", strings.Replace(data, p.ID, "unknown", 1), origin, 409)
	post(t, s, "action", strings.Replace(data, `"checked"`, `"x":601,"checked"`, 1), origin, 400)
	post(t, s, "receipt", data, origin, 404)
	if s.clicks != 0 {
		t.Fatal("unapproved click")
	}
	first := post(t, s, "action", data, origin, 200)
	if first != post(t, s, "action", data, origin, 200) || first != post(t, s, "receipt", data, origin, 200) {
		t.Fatal("receipt lost")
	}
	post(t, s, "action", strings.Replace(data, `"checked":3`, `"checked":4`, 1), origin, 409)
	s.publish(frame{epoch: 1, at: time.Now()})
	post(t, s, "prepare", build(4), origin, 409)
	if s.clicks != 1 {
		t.Fatal("duplicate")
	}
	post(t, s, "stop", `{}`, origin, 200)
	post(t, s, "heartbeat", `{"lease":`+lease+`}`, origin, 409)
	post(t, s, "action", data, origin, 409)
	s.lease = "expired"
	s.until = time.Now().Add(-time.Second)
	post(t, s, "heartbeat", `{"lease":"expired"}`, origin, 409)
	s.source = "annexb"
	post(t, s, "lease", `{}`, origin, 403)
	s.pair = "required"
	post(t, s, "lease", `{}`, origin, 401)
}
func TestRefuseStaleApproval(t *testing.T) {
	const origin = "https://a2.test"
	for _, scenario := range []string{"timeout", "epoch", "revision", "old-check", "same-frame", "expired-lease", "cancelled", "session"} {
		t.Run(scenario, func(t *testing.T) {
			s := &server{origin: origin, source: "simulator", pair: "required", sessions: map[string]time.Time{"a": time.Now().Add(time.Minute), "b": time.Now().Add(time.Minute)}}
			lease := post(t, s, "lease", `{"multi":true}`, origin, 200, "a")
			s.publish(frame{epoch: 1, at: time.Now()})
			point := fmt.Sprintf(`{"lease":%s,"based":1,"epoch":1,"x":390,"y":160}`, lease)
			post(t, s, "prepare", point, origin, 409, "b")
			post(t, s, "prepare", point, origin, 200, "a")
			id := s.pending.ID
			s.publish(frame{epoch: 1, at: time.Now()})
			who := "a"
			checked := 2
			switch scenario {
			case "timeout":
				s.pending.expires = time.Now()
			case "epoch":
				s.f.epoch++
			case "revision":
				s.revision++
			case "old-check":
				s.history[2].at = time.Now().Add(-time.Second)
			case "same-frame":
				checked = 1
			case "expired-lease":
				s.until = time.Now()
			case "cancelled":
				post(t, s, "stop", `{}`, origin, 200, "b")
			case "session":
				who = "b"
			}
			data := fmt.Sprintf(`{"lease":%s,"id":%q,"checked":%d}`, lease, id, checked)
			post(t, s, "action", data, origin, 409, who)
			if s.clicks != 0 || len(s.receipts) != 0 {
				t.Fatal("unexpected action")
			}
		})
	}
}
func TestModel(t *testing.T) {
	for _, raw := range []string{`{"type":"click","x":5,"y":0,"note":"x"}`, `{"type":"command","note":"x"}`, `{"type":"click","note":"x"}`, `{"type":"finish","note":"x","script":1}`, `{"type":"finish","note":"x"}{}`} {
		if _, e := parseSuggestion(raw, 5, 5); e == nil {
			t.Fatal(raw)
		}
	}
	if _, e := parseSuggestion(`{"type":"click","x":0,"y":0,"note":"x"}`, 5, 5); e != nil {
		t.Fatal(e)
	}
	const partial = `data: {"type":"response.output_text.delta","delta":"abc"}`
	if _, e := readText(strings.NewReader(partial)); e == nil {
		t.Fatal("accepted partial")
	}
	if v, e := readText(strings.NewReader(partial + "\n\n" + `data: {"type":"response.completed","response":{"status":"completed"}}`)); e != nil || v != "abc" {
		t.Fatal(v, e)
	}
}
func TestSessions(t *testing.T) {
	s := &server{origin: "https://127.0.0.1:18443", pair: "test-only"}
	h := s.handler()
	login := func() string {
		r := httptest.NewRequest("POST", s.origin+"/api/login", strings.NewReader(`{"code":"test-only"}`))
		r.Header.Set("Origin", s.origin)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
		c := w.Result().Cookies()[0]
		if !c.Secure || !c.HttpOnly || c.Path != "/" {
			t.Fatal("insecure cookie")
		}
		return c.Value
	}
	a := login()
	s.loginAfter = time.Time{}
	b := login()
	if a == b {
		t.Fatal("shared session")
	}
	s.sessions[a] = time.Now().Add(-time.Second)
	for _, tc := range []struct {
		path, key string
		want      int
	}{{"/api/caps", a, 401}, {"/api/caps", b, 200}, {"/%61pi/caps", "", 400}, {"/api/caps", "", 401}} {
		r := httptest.NewRequest("GET", s.origin+tc.path, nil)
		r.Header.Set("Cookie", "__Host-a2="+tc.key)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Fatal(tc.path, w.Code)
		}
	}
}
func TestSource(t *testing.T) {
	s := &server{source: "annexb"}
	data, _ := files.ReadFile("fixture/0.au")
	buf := bytes.NewReader(data)
	for i := 0; i < 10; i++ {
		if e := s.readPicture(buf); e != nil || s.f.key != (i == 0) {
			t.Fatal(i, e)
		}
	}
	if s.codec == "" || s.f.id != 10 {
		t.Fatal(s.codec, s.f.id)
	}
	for _, b := range [][]byte{data[:7], {0, 0, 0, 0}, {0xff, 0xff, 0xff, 0xff}, data[4+be.Uint32(data):]} {
		if e := (&server{source: "annexb"}).readPicture(bytes.NewReader(b)); e == nil {
			t.Fatal("bad AU accepted")
		}
	}
	jpg, _ := files.ReadFile("fixture/0.jpg")
	var input bytes.Buffer
	binary.Write(&input, be, uint32(len(jpg)))
	input.Write(jpg)
	if e := (&server{source: "jpeg"}).readPicture(&input); e != nil {
		t.Fatal(e)
	}
}
