package main

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http/httptest"
	"testing"
	"time"
)

func TestJoinAtFreshKey(t *testing.T) {
	s := &server{source: "venc"}
	for i := 1; i <= 12; i++ {
		s.publish(frame{at: time.Now(), epoch: 1, key: i == 1 || i == 9})
	}
	for _, tc := range [][3]uint32{{0, 0, 9}, {2, 1, 9}, {6, 1, 7}, {9, 1, 10}, {12, 1, 12}} {
		if f, _ := s.nextVideo(tc[0], tc[1]); f.id != tc[2] {
			t.Fatalf("%v got %d", tc, f.id)
		}
	}
	s.recent[1].at = time.Now().Add(-300 * time.Millisecond)
	if f, _ := s.nextVideo(0, 0); f.key || f.id != 12 {
		t.Fatal("old IDR")
	}
	s.recent[1].at = time.Now()
	s.recent[2] = frame{}
	if f, _ := s.nextVideo(0, 0); f.key {
		t.Fatal("broken chain")
	}
	s.invalidate()
	if f, _ := s.nextVideo(0, 0); f.fresh() || f.key {
		t.Fatal("replay after EOF")
	}
}

func TestWaitVideo(t *testing.T) {
	s := &server{source: "venc", origin: "https://a2.test", pair: "required"}
	r := httptest.NewRequest("GET", s.origin+"/api/caps?wait=1", nil)
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatal(w.Code)
	}
	s.pair = ""
	ctx, cancel := context.WithCancel(r.Context())
	cancel()
	if s.waitVideo(w, r.WithContext(ctx), time.Second) || s.waiting != 0 {
		t.Fatal("cancel")
	}
	if !s.waitVideo(w, r, time.Millisecond) || s.waiting != 0 {
		t.Fatal("timeout")
	}
	s.waiting = 6
	w = httptest.NewRecorder()
	s.handler().ServeHTTP(w, r)
	if w.Code != 429 {
		t.Fatal(w.Code)
	}
	s.waiting = 0
	w = httptest.NewRecorder()
	done := make(chan struct{})
	go func() { s.handler().ServeHTTP(w, r); close(done) }()
	deadline := time.Now().Add(time.Second)
	for {
		s.mu.Lock()
		if s.waiting > 0 {
			s.publish(frame{at: time.Now(), epoch: 1, key: true})
			s.mu.Unlock()
			break
		}
		s.mu.Unlock()
		if time.Now().After(deadline) {
			t.Fatal("not waiting")
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("missed notification")
	}
	if w.Code != 200 || !bytes.Contains(w.Body.Bytes(), []byte(`"live":true`)) || s.waiting != 0 {
		t.Fatal(w.Body.String())
	}
}

type localEncoder struct{ net.Conn }

func (*localEncoder) LocalAddr() net.Addr { return &net.UnixAddr{Net: "unix"} }

func TestQuality(t *testing.T) {
	const origin = "https://a2.test"
	const change = `{"quality":"high","epoch":1}`
	s := &server{source: "venc", origin: origin, pair: "required", sessions: map[string]time.Time{"a": time.Now().Add(time.Minute)}}
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	c := &localEncoder{a}
	h := [20]byte{'A', '2', 'Q', '1', 0, 2}
	if s.readPicture(bytes.NewReader(h[:])) == nil || s.encoderHeader(a, h) == nil {
		t.Fatal("non-local control")
	}
	for _, bad := range [][20]byte{{4: 2, 5: 1}, {5: 3}, {5: 2, 19: 1}} {
		if s.encoderHeader(c, bad) == nil {
			t.Fatal("bad control header")
		}
	}
	if err := s.encoderHeader(c, h); err != nil {
		t.Fatal(err)
	}
	post(t, s, "quality", change, origin, 409, "a")
	key, _ := files.ReadFile("fixture/4.au")
	send := func(au []byte) {
		t.Helper()
		if err := s.readPicture(bytes.NewReader(packet(0, 0, au))); err != nil {
			t.Fatal(err)
		}
	}
	send(key)
	post(t, s, "quality", change, origin, 401)
	post(t, s, "quality", change, "https://other.invalid", 403, "a")
	post(t, s, "quality", `{"quality":"auto","epoch":1}`, origin, 400, "a")
	post(t, s, "quality", `{"quality":"eco","epoch":1}`, origin, 200, "a")
	s.encoder.max = 1
	post(t, s, "quality", change, origin, 400, "a")
	s.encoder.max = 2
	got := make(chan byte, 1)
	go func() {
		var cmd [1]byte
		b.SetReadDeadline(time.Now().Add(time.Second))
		io.ReadFull(b, cmd[:])
		got <- cmd[0]
	}()
	s.review = true
	s.lease = "active"
	post(t, s, "quality", change, origin, 200, "a")
	if <-got != 2 || !s.encoder.pending || s.lease != "" {
		t.Fatal("wrong command or review not revoked")
	}
	post(t, s, "quality", change, origin, 409, "a")
	if s.encoderHeader(c, h) == nil {
		t.Fatal("wrong ack")
	}
	h[4] = 2
	if err := s.encoderHeader(c, h); err != nil {
		t.Fatal(err)
	}
	send(key[4+be.Uint32(key):])
	if s.f.fresh() || s.codec != "" || s.recent[1].au != nil {
		t.Fatal("stale data after ack")
	}
	send(key)
	if s.f.epoch != 2 || s.encoder.active != 2 || s.encoder.pending {
		t.Fatal("no resync")
	}
	post(t, s, "quality", change, origin, 409, "a")
	const back = `{"quality":"eco","epoch":2}`
	post(t, s, "quality", back, origin, 429, "a")
	s.encoder.after = time.Time{}
	b.Close()
	post(t, s, "quality", back, origin, 503, "a")
	s.consume(c)
	if s.encoder.conn != nil || s.f.fresh() {
		t.Fatal("stale producer")
	}
	post(t, s, "quality", back, origin, 409, "a")
}

func TestRecentVideo(t *testing.T) {
	s := &server{source: "venc"}
	_, ready := s.nextVideo(0, 0)
	for i := 0; i < 5; i++ {
		s.publish(frame{at: time.Now(), epoch: 1})
	}
	select {
	case <-ready:
	default:
		t.Fatal("viewer not notified")
	}
	if f, _ := s.nextVideo(1, 1); f.id != 2 {
		t.Fatal("missed recovery")
	}
	s.recent[2].at = time.Now().Add(-time.Second)
	if f, _ := s.nextVideo(1, 1); f.id != 5 {
		t.Fatal("replayed stale frame")
	}
	s.publish(frame{at: time.Now(), epoch: 2})
	if f, _ := s.nextVideo(3, 1); f.id != 6 || s.recent[0].id != 0 {
		t.Fatal("cross-epoch replay")
	}
	_, ready = s.nextVideo(6, 2)
	s.invalidate()
	select {
	case <-ready:
	default:
		t.Fatal("EOF not delivered")
	}
}
