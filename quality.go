package main

import (
	"errors"
	"io"
	"net"
	"net/http"
	"time"
)

var presets = [...]string{"eco", "balanced", "high"}

// Only an existing local producer can enable controls. A2Q1 is sent before
// the first random access point of each new hardware configuration.
type encoderControl struct {
	conn                   net.Conn
	active, max, requested byte
	pending                bool
	after                  time.Time
}

func (s *server) encoderHeader(r io.Reader, h [20]byte) error {
	c, ok := r.(net.Conn)
	if !ok || c.LocalAddr().Network() != "unix" || h[4] > h[5] || int(h[5]) >= len(presets) || [14]byte(h[6:]) != [14]byte{} {
		return errors.New("bad encoder header")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	q := &s.encoder
	if q.conn != nil && (!q.pending || q.requested != h[4] || q.max != h[5]) {
		return errors.New("unexpected encoder change")
	}
	s.invalidate()
	q.conn, q.active, q.max, q.pending = c, h[4], h[5], false
	return nil
}

func (s *server) setQuality(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Quality string
		Epoch   uint32
	}
	if !read(w, r, &req, 128) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	q := &s.encoder
	if s.source != "venc" || s.pair == "" || q.conn == nil || !s.f.fresh() || s.f.epoch != req.Epoch || q.pending {
		http.Error(w, "采集未就绪或已切档", 409)
		return
	}
	for i, name := range presets[:q.max+1] {
		if name != req.Quality {
			continue
		}
		if byte(i) == q.active {
			reply(w, false)
			return
		}
		if time.Now().Before(q.after) {
			http.Error(w, "请稍后再切换画质", 429)
			return
		}
		if q.conn.SetWriteDeadline(time.Now().Add(100*time.Millisecond)) != nil {
			http.Error(w, "采集已中断", 503)
			return
		}
		if n, err := q.conn.Write([]byte{byte(i)}); err != nil || n != 1 {
			http.Error(w, "采集已中断", 503)
			return
		}
		q.pending, q.requested, q.after = true, byte(i), time.Now().Add(2*time.Second)
		s.cancelReview()
		reply(w, true)
		return
	}
	http.Error(w, "输入不支持此画质", 400)
}
