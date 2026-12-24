package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"github.com/gorilla/websocket"
	"image/jpeg"
	"io"
	"net/http"
	"strconv"
	"time"
)

var be = binary.BigEndian

// Trusted local media adapter stream. This is never a network upload endpoint.
// VENC PTS is not calibrated to the AP clock. This path cannot drive HID.
func (s *server) readPicture(r io.Reader) error {
	var f frame
	var h [20]byte
	n := 4
	if s.source == "venc" {
		n = len(h)
	}
	if _, e := io.ReadFull(r, h[:n]); e != nil {
		return e
	}
	size := be.Uint32(h[:])
	if s.source == "venc" {
		if string(h[:4]) == "A2Q1" {
			return s.encoderHeader(r, h)
		}
		if string(h[:4]) != "A2V1" {
			return errors.New("expected A2V1 header")
		}
		f.seq = be.Uint32(h[8:])
		f.pts = be.Uint64(h[12:])
		size = be.Uint32(h[4:])
	}
	if size == 0 || size > 2<<20 {
		return errors.New("invalid picture size")
	}
	b := make([]byte, size)
	if _, e := io.ReadFull(r, b); e != nil {
		return e
	}
	f.at = time.Now()
	var codec string
	var params []byte
	if s.source == "jpeg" {
		c, e := jpeg.DecodeConfig(bytes.NewReader(b))
		if e != nil || c.Width > 1920 || c.Height > 1080 || c.Width*9 != c.Height*16 || !bytes.HasSuffix(b, []byte{255, 217}) {
			return errors.New("expected 16:9 jpeg up to 1080p")
		}
		f.jpg = b
	} else {
		var pps, idr, vcl bool
		for pos := 0; pos < len(b); {
			n := bytes.Index(b[pos:], []byte{0, 0, 1})
			if n < 0 {
				break
			}
			pos += n + 3
			if pos == len(b) {
				return errors.New("empty NAL")
			}
			if typ := b[pos] & 31; typ == 7 || typ == 8 {
				end := bytes.Index(b[pos:], []byte{0, 0, 1})
				if end < 0 {
					end = len(b) - pos
				}
				params = append(params, bytes.TrimRight(b[pos:pos+end], "\x00")...)
			}
			switch b[pos] & 31 {
			case 5:
				idr = true
			case 8:
				pps = true
			case 1:
				vcl = true
			}
		}
		codec = avcCodec(b)
		f.key = idr && pps && codec != ""
		f.au = b
		if !f.key && (idr || !vcl || len(params) > 0) {
			return errors.New("incomplete AU")
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f.epoch = s.f.epoch
	reset := !s.f.fresh()
	if s.source == "venc" && !s.f.at.IsZero() {
		if f.pts <= s.f.pts {
			return errors.New("non-increasing VENC PTS")
		}
		reset = reset || f.seq != s.f.seq+1
	}
	if f.key && !bytes.Equal(s.params, params) {
		reset = true
	}
	if reset {
		if s.source != "jpeg" && !f.key {
			if s.f.id == 0 {
				return errors.New("expected SPS/PPS/IDR")
			}
			s.invalidate()
			return nil // Skip deltas until a complete random access point.
		}
		f.epoch++
		s.cancelReview()
		s.codec = codec
		s.params = params
	}
	s.publish(f)
	return nil
}

type frame struct {
	id, epoch uint32
	seq       uint32
	pts       uint64
	at        time.Time
	jpg, au   []byte
	key       bool
}

func simulator(s *server) {
	var jpeg [10][]byte
	var au [10][10][]byte
	for i := range jpeg {
		jpeg[i], _ = files.ReadFile(fmt.Sprintf("fixture/%d.jpg", i))
		b, _ := files.ReadFile(fmt.Sprintf("fixture/%d.au", i))
		for j := range au[i] {
			size := be.Uint32(b)
			au[i][j] = b[4 : 4+size]
			b = b[4+size:]
		}
	}
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	var part int
	var last uint32
	for range tick.C {
		s.mu.Lock()
		if last != s.revision {
			part = 0
			last = s.revision
		}
		s.publish(frame{epoch: 1, at: time.Now(), jpg: jpeg[s.active], au: au[s.active][part], key: part == 0})
		part = (part + 1) % 10
		s.mu.Unlock()
	}
}

// The source owns the timestamps; only an actual completed picture advances id.
func (s *server) publish(f frame) {
	f.id = s.f.id + 1
	if f.epoch != s.f.epoch {
		clear(s.recent[:])
	}
	if s.source == "venc" {
		s.recent[f.id%uint32(len(s.recent))] = f
	}
	s.f = f
	s.notifyVideo()
	s.history[f.id%uint32(len(s.history))] = stamp{f.id, f.epoch, s.revision, f.at}
}

// Wake all waiting viewers on publication or invalidation.
func (s *server) notifyVideo() {
	if s.updated != nil {
		close(s.updated)
		s.updated = nil
	}
}
func (s *server) nextVideo(prev, epoch uint32) (frame, <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.updated == nil {
		s.updated = make(chan struct{})
	}
	f := s.f
	if s.source == "venc" && (epoch == 0 || epoch == f.epoch) && f.id != prev && f.fresh() {
		// Walk backwards only through a continuous chain. Resume at the next
		// frame or at a newer random-access point, never on a stale delta.
		const slots = uint32(len(s.recent))
		var key frame
		for i := uint32(0); i < slots && i < f.id-prev; i++ {
			next := s.recent[(f.id-i)%slots]
			if next.id != f.id-i || next.epoch != f.epoch || time.Since(next.at) >= 220*time.Millisecond {
				break
			}
			if prev != 0 && next.id == prev+1 {
				return next, s.updated
			}
			if next.key && !key.key {
				key = next
			}
		}
		if key.key {
			f = key
		}
	}
	return f, s.updated
}

// A paired viewer can wait for the first usable frame without polling the AP.
func (s *server) waitVideo(w http.ResponseWriter, r *http.Request, timeout time.Duration) bool {
	s.mu.Lock()
	if s.waiting >= 6 {
		s.mu.Unlock()
		http.Error(w, "busy", 429)
		return false
	}
	s.waiting++
	s.mu.Unlock()
	defer func() { s.mu.Lock(); s.waiting--; s.mu.Unlock() }()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		f, ready := s.nextVideo(0, 0)
		if f.fresh() {
			break
		}
		select {
		case <-r.Context().Done():
			return false
		case <-ready:
			continue
		case <-timer.C:
		}
		break
	}
	if !s.authorized(r) {
		http.Error(w, "login", 401)
		return false
	}
	return true
}

type stamp struct {
	id, epoch, rev uint32
	at             time.Time
}

func (s *server) current() frame { s.mu.Lock(); defer s.mu.Unlock(); return s.f }
func (s *server) snapshot(w http.ResponseWriter, r *http.Request) {
	after, _ := strconv.ParseUint(r.URL.Query().Get("after"), 10, 32)
	for i := 0; i < 30; i++ {
		f := s.current()
		if f.id > uint32(after) && len(f.jpg) > 0 && time.Since(f.at) < 500*time.Millisecond {
			w.Header().Set("Content-Type", "image/jpeg")
			w.Header().Set("X-Frame", fmt.Sprint(f.id))
			w.Header().Set("X-Epoch", fmt.Sprint(f.epoch))
			w.Write(f.jpg)
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-time.After(30 * time.Millisecond):
		}
	}
	w.WriteHeader(204)
}
func (s *server) video(w http.ResponseWriter, r *http.Request) {
	select {
	case s.viewers <- struct{}{}:
		defer func() { <-s.viewers }()
	default:
		http.Error(w, "busy", 429)
		return
	}
	up := websocket.Upgrader{CheckOrigin: s.sameOrigin}
	c, e := up.Upgrade(w, r, nil)
	if e != nil {
		return
	}
	defer c.Close()
	tick := time.NewTicker(150 * time.Millisecond)
	defer tick.Stop()
	var prev, epoch uint32
	var packet []byte
	requested, _ := strconv.ParseUint(r.URL.Query().Get("epoch"), 10, 32)
	for {
		f, updated := s.nextVideo(prev, epoch)
		if !f.fresh() || !s.authorized(r) || requested != 0 && uint32(requested) != f.epoch || epoch != 0 && epoch != f.epoch {
			return
		}
		if prev == f.id || len(f.au) == 0 || ((prev == 0 || prev+1 != f.id || epoch != f.epoch) && !f.key) {
			select {
			case <-updated:
			case <-tick.C:
			case <-r.Context().Done():
				return
			}
			continue
		}
		if cap(packet) < 17+len(f.au) {
			packet = make([]byte, 17+len(f.au))
		}
		b := packet[:17+len(f.au)]
		b[16] = 0
		be.PutUint32(b, f.epoch)
		be.PutUint32(b[4:], f.id)
		ts := uint64(f.at.Sub(s.start).Microseconds())
		if s.source == "venc" {
			ts = f.pts
		}
		be.PutUint64(b[8:], ts)
		if f.key {
			b[16] = 1
		}
		copy(b[17:], f.au)
		c.SetWriteDeadline(time.Now().Add(450 * time.Millisecond))
		if c.WriteMessage(websocket.BinaryMessage, b) != nil {
			return
		}
		prev = f.id
		epoch = f.epoch
	}
}
func avcCodec(b []byte) string {
	for pos := 0; pos < len(b); {
		i := bytes.Index(b[pos:], []byte{0, 0, 1})
		if i < 0 {
			break
		}
		pos += i + 3
		if len(b)-pos >= 4 && b[pos]&31 == 7 {
			return fmt.Sprintf("avc1.%02X%02X%02X", b[pos+1], b[pos+2], b[pos+3])
		}
	}
	return ""
}
