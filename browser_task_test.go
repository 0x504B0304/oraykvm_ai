package main

import (
	"a2web/internal/mcu"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestBrowserScope(t *testing.T) {
	for _, host := range []string{"-a.org", "a-.org", "localhost", "10.0.0.1", "a.org/", "a.org:80", "https://a.org", "a.org\nxxx", "a.org@b.com", strings.Repeat("a", 38) + ".org"} {
		if _, err := bindTask("访问", host); err == nil {
			t.Fatal(host)
		}
	}
	for _, goal := range []string{"  ", strings.Repeat("中", 401)} {
		if _, err := bindTask(goal, ""); err == nil {
			t.Fatal("bad goal")
		}
	}
	task, err := bindTask("  访问 ", "A-01.org")
	if err != nil || task.Domain != "a-01.org" || task.Goal != "访问" {
		t.Fatal(task)
	}
	for _, short := range []bool{false, true} {
		var e mcu.Encoder
		pairs, err := e.DomainGesture(task.Domain, short)
		want := len(task.Domain) + 8
		if short {
			want = len(task.Domain) + 1
		}
		if err != nil || len(pairs) != want || e.Sequence != uint16(want*2) {
			t.Fatal("domain encoding")
		}
		for _, p := range pairs {
			if p[0][9] == 40 || p[1][8] != 0 || p[1][9] != 0 {
				t.Fatal("unexpected Return or stuck key")
			}
		}
	}
	readonly := browserTask{Goal: "读图"}
	var history []string
	for _, row := range []struct{ scene, action, addr string }{
		{"safari_browser", "newtab", ""}, {"omnibox", "url", ""}, {"partial_url", "short_url", ""}, {"exact_url", "navigate", "a-01.org"}, {"verified", "finish", "https://a-01.org/"},
	} {
		policy, _ := task.prompt(history, 0, 11-len(history))
		if !strings.Contains(policy, `"action":"`+row.action+`"`) || len(history) == 0 && strings.Contains(policy, `"action":"navigate"`) {
			t.Fatal("wrong model action menu", history, row.action)
		}
		raw := fmt.Sprintf(`{"scene":%q,"action":%q,"address":%q,"note":"ok"}`, row.scene, row.action, row.addr)
		if _, err := readonly.parse(raw, nil); err == nil {
			t.Fatal("read-only action")
		}
		if _, err := task.parse(raw, history); err != nil {
			t.Fatal(raw, err)
		}
		history = append(history, row.action)
	}
	for _, raw := range []string{`{"scene":"exact_url","action":"navigate","address":"https://a-01.org.evil","note":"x"}`, `{"scene":"exact_url","action":"navigate","note":"x"}`, `{"scene":"verified","action":"finish","address":"a-01.org","note":"x"}`, `{"scene":"new_tab","action":"omnibox/url","note":"x"}`} {
		if _, err := task.parse(raw, []string{"newtab", "url"}); err == nil {
			t.Fatal(raw)
		}
	}
	if _, err := task.parse(`{"scene":"verified","action":"finish","address":"","note":"x"}`, []string{"navigate"}); err == nil {
		t.Fatal("hidden address")
	}
}

func TestBrowserGoDevEvidence(t *testing.T) {
	task := browserTask{Goal: "核对域名", Domain: "go.dev"}
	history := []string{"newtab", "url"}
	if _, err := task.parse(`{"scene":"exact_url","action":"navigate","address":"https://go.dev","note":"visible"}`, history); err != nil {
		t.Fatal(err)
	}
	history = append(history, "navigate", "inspect")
	if _, err := task.parse(`{"scene":"verified","action":"finish","address":"https://go.dev","note":"title and body"}`, history); err != nil {
		t.Fatal(err)
	}
	if _, err := task.parse(`{"scene":"verified","action":"finish","address":"https://go.de…","note":"title and body"}`, history); err == nil {
		t.Fatal("clipped URL passed")
	}
}

func TestBrowserPageReading(t *testing.T) {
	task := browserTask{Goal: "读页尾", Domain: "go.dev"}
	for action, usage := range map[string]byte{"page_down": 0x4e, "page_end": 0x4d} {
		var e mcu.Encoder
		pairs, err := e.MacGesture(action)
		if err != nil || len(pairs) != 1 || pairs[0][0][8] != 0 || pairs[0][0][9] != usage || pairs[0][1][9] != 0 {
			t.Fatal(action, "unexpected key or missing release")
		}
		for _, h := range [][]string{nil, {"newtab", "url"}, {"navigate", "inspect"}, {"navigate", "page_end"}} {
			if _, err := task.checkStage(macDecision{"page_body", action, "test"}, h); err == nil {
				t.Fatal(action, h)
			}
		}
	}
	h := []string{"newtab", "url", "navigate"}
	for i := 0; i < 4; i++ {
		policy, _ := task.prompt(h, 0, 8-i)
		_, err := task.checkStage(macDecision{"page_body", "page_down", "test"}, h)
		if (err == nil) != (i < 3) || strings.Contains(policy, `"action":"page_down"`) != (i < 3) {
			t.Fatal(i, err)
		}
		if i < 3 {
			h = append(h, "page_down")
		}
	}
	for _, d := range []macDecision{{"page_body", "page_end", "test"}, {"browser_page", "inspect", "test"}} {
		if _, err := task.checkStage(d, h); err != nil {
			t.Fatal(err)
		}
		h = append(h, d.Action)
	}
	if _, err := task.parse(`{"scene":"verified","action":"finish","address":"go.dev.evil","note":"test"}`, h); err == nil {
		t.Fatal("wrong address accepted after scroll")
	}
}

func TestPageNotesCommittedOnAckOnly(t *testing.T) {
	for _, ack := range []bool{false, true} {
		m := &macTrial{interactive: true, task: browserTask{"读页面", "go.dev"}, history: []string{"newtab", "url", "navigate"},
			next: "apply", nonce: "one", action: "page_down", pendingNote: "第一屏证据", at: time.Now(),
			send: func(context.Context, string, string) (int, error) {
				if !ack {
					return 1, errors.New("no release ack")
				}
				return 2, nil
			}}
		s := &server{mac: m, source: "venc", origin: "http://127.0.0.1:8311", lease: "test", until: time.Now().Add(time.Minute)}
		_, before := m.prompt()
		res := simulatePOST(s, "mac/apply", `{"lease":"test","nonce":"one"}`)
		_, after := m.prompt()
		if (res.Code == 200) != ack || strings.Contains(before, "第一屏证据") || strings.Contains(after, "第一屏证据") != ack {
			t.Fatal(ack, res.Code, before, after)
		}
	}
}

func TestBrowserTaskLeaseIsolation(t *testing.T) {
	s := &server{origin: "https://192.168.1.1", source: "venc", pair: "test", sessions: map[string]time.Time{"owner": time.Now().Add(time.Hour)}, mac: &macTrial{interactive: true}, cloud: provider{"https://invalid.test/responses", "model", "test"}}
	request := func(op, body string, want int) {
		r := httptest.NewRequest("POST", s.origin+"/api/mac/"+op, strings.NewReader(body))
		r.Header.Set("Origin", s.origin)
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(&http.Cookie{Name: "__Host-a2", Value: "owner"})
		w := httptest.NewRecorder()
		s.handler().ServeHTTP(w, r)
		if w.Code != want {
			t.Fatal(op, w.Code, w.Body.String())
		}
	}
	request("start", `{"goal":" "}`, 409)
	request("start", `{"goal":"测试","domain":"a.org"}`, 200)
	old := fmt.Sprintf(`{"lease":%q}`, s.lease)
	request("start", `{"goal":"替换"}`, 409)
	request("capture", fmt.Sprintf(`{"lease":%q,"domain":"other.org"}`, s.lease), 409)
	s.mac.history = []string{"newtab"}
	s.mac.pageNotes, s.mac.pendingNote = []string{"prior evidence"}, "pending"
	s.mac.nonce = "stale"
	request("stop", old, 200)
	request("start", `{"goal":"只读"}`, 200)
	request("stop", old, 200)
	request("heartbeat", old, 409)
	if s.lease == "" || len(s.mac.history) != 0 || s.mac.nonce != "" || s.mac.task.Domain != "" || len(s.mac.pageNotes) != 0 || s.mac.pendingNote != "" {
		t.Fatal("stale task")
	}
	s.until = time.Now().Add(-time.Second)
	request("heartbeat", fmt.Sprintf(`{"lease":%q}`, s.lease), 409)
	s.calls = 33
	request("start", `{"goal":"超限"}`, 409)
}
