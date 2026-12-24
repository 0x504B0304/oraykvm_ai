package main

import (
	"a2web/internal/mcu"
	"net/http"
	"time"
)

// A candidate belongs to a single lease. Only its opaque ID and a newer
// observed frame are accepted at commit. This cannot prove human presence.
type candidate struct {
	ID            string `json:"id"`
	X             int    `json:"x"`
	Y             int    `json:"y"`
	Based         uint32 `json:"based"`
	Epoch         uint32 `json:"epoch"`
	Seq           uint32 `json:"seq"`
	IssuedAtFrame uint32 `json:"issuedAtFrame"`
	expires       time.Time
}

type receipt struct {
	Active  int         `json:"active"`
	Clicks  int         `json:"clicks"`
	After   uint32      `json:"after"`
	Checked uint32      `json:"checked"`
	Dry     *dryReceipt `json:"dry,omitempty"`
}

type dryReceipt struct {
	X       int `json:"x"`
	Y       int `json:"y"`
	Reports int `json:"reports"`
	Bytes   int `json:"bytes"`
}

func (s *server) frozen() bool { return s.source == "venc" && (s.review || s.rehearse) }
func (s *server) canPrepare() bool {
	return !s.review && (s.source == "simulator" || s.source == "venc" && s.rehearse)
}

// Nominal range only. No calibrated mapping, device handle, write or ACK.
func rehearseClick(p *candidate) (*dryReceipt, error) {
	const limit = 32767
	x, y := (p.X*limit+479)/959, (p.Y*limit+269)/539
	var enc mcu.Encoder
	frames, err := enc.Click(x, y, limit, limit)
	if err != nil {
		return nil, err
	}
	return &dryReceipt{x, y, len(frames), len(frames[0]) + len(frames[1]) + len(frames[2])}, nil
}

func (s *server) lookup(id uint32) stamp {
	a := s.history[id%uint32(len(s.history))]
	if a.id != id {
		return stamp{}
	}
	return a
}

func (s *server) sessionID(r *http.Request) string {
	if s.pair != "" {
		if c, e := r.Cookie("__Host-a2"); e == nil {
			return c.Value
		}
	}
	return ""
}

// Caller holds mu. Recheck session expiry even after a long model request.
func (s *server) owns(r *http.Request, lease string) bool {
	return lease != "" && lease == s.lease && time.Now().Before(s.until) && s.owner == s.sessionID(r) &&
		(s.pair == "" || time.Now().Before(s.sessions[s.owner]))
}

func (s *server) prepare(base stamp, x, y int) *candidate {
	if !s.canPrepare() || s.pending != nil || s.seq >= s.stepLimit || x < 0 || x >= 960 || y < 0 || y >= 540 ||
		base.id == 0 || base.rev != s.revision || base.epoch != s.f.epoch || !s.f.fresh() {
		return nil
	}
	s.pending = &candidate{ID: token(), X: x, Y: y, Based: base.id, Epoch: base.epoch, Seq: s.seq + 1,
		IssuedAtFrame: s.f.id, expires: time.Now().Add(30 * time.Second)}
	return s.pending
}

func (s *server) control(w http.ResponseWriter, r *http.Request) {
	allowReview := s.review && s.source == "venc" && (r.URL.Path == "/api/lease" || r.URL.Path == "/api/stop" || r.URL.Path == "/api/heartbeat")
	if !s.canPrepare() && !allowReview {
		http.Error(w, "仅预览", 403)
		return
	}
	// Decode before locking. A slow upload must not stall the media loop or STOP.
	var lease struct {
		Cloud, Multi bool
		Frame, Epoch uint32
	}
	var local struct {
		Lease        string
		Based, Epoch uint32
		X, Y         *int
	}
	var commit struct {
		Lease, ID string
		Checked   uint32
	}
	var simple struct{ Lease string }
	var body any = &simple
	switch r.URL.Path {
	case "/api/lease":
		body = &lease
	case "/api/prepare":
		body = &local
	case "/api/action", "/api/receipt":
		body = &commit
	}
	if !read(w, r, body, 1024) {
		return
	}
	s.mu.Lock()
	// Capture immutable values under mu, but don't hold it during network I/O.
	respond := func(value any) { s.mu.Unlock(); reply(w, value) }
	reject := func(msg string) { s.mu.Unlock(); http.Error(w, msg, 409) }
	switch r.URL.Path {
	case "/api/lease":
		if s.lease != "" && time.Now().Before(s.until) {
			reject("控制权已被占用")
			return
		}
		if lease.Cloud && !s.cloud.valid() {
			reject("未连接模型")
			return
		}
		if s.frozen() {
			base := s.lookup(lease.Frame)
			if s.review && !lease.Cloud || lease.Multi || s.encoder.pending || base.id == 0 || base.epoch != lease.Epoch || base.epoch != s.f.epoch || !s.f.fresh() || time.Since(base.at) > time.Second {
				reject("仅允许使用当前视频的单帧")
				return
			}
			s.reviewFrame = lease.Frame
		}
		s.stopModel()
		s.owner = s.sessionID(r)
		s.lease = token()
		s.until = time.Now().Add(3 * time.Second)
		s.cloudTask = lease.Cloud
		s.stepLimit = 1
		if lease.Multi {
			s.stepLimit = 5
		}
		if s.review {
			s.stepLimit = 0
		}
		s.seq, s.observations = 0, 0
		s.pending = nil
		s.receipts = make(map[string]receipt)
		s.confirmed = nil
		respond(s.lease)
	case "/api/stop":
		// Empty lease is an emergency stop for any paired observer.
		if simple.Lease != "" && !s.owns(r, simple.Lease) {
			reject("租约已失效")
			return
		}
		s.stopModel()
		s.lease, s.owner = "", ""
		s.reviewFrame = 0
		s.pending = nil
		s.receipts = nil
		respond(true)
	case "/api/heartbeat":
		if s.frozen() && (!s.f.fresh() || s.observations == 0 && s.pending == nil && time.Since(s.lookup(s.reviewFrame).at) > 30*time.Second) {
			s.cancelReview()
		}
		if !s.owns(r, simple.Lease) {
			reject("控制权已过期")
			return
		}
		s.until = time.Now().Add(3 * time.Second)
		respond(true)
	case "/api/prepare":
		base := s.lookup(local.Based)
		if !s.owns(r, local.Lease) || s.cloudTask || local.X == nil || local.Y == nil ||
			s.rehearse && local.Based != s.reviewFrame || base.epoch != local.Epoch || time.Since(base.at) > time.Second {
			reject("租约或观察帧无效")
			return
		}
		point := s.prepare(base, *local.X, *local.Y)
		if point == nil {
			reject("无法登记候选动作")
			return
		}
		respond(point)
	case "/api/action", "/api/receipt":
		if !s.owns(r, commit.Lease) || commit.ID == "" {
			reject("租约或动作编号无效")
			return
		}
		if sent, ok := s.receipts[commit.ID]; ok {
			if r.URL.Path == "/api/action" && sent.Checked != commit.Checked {
				reject("复核帧不一致")
				return
			}
			respond(sent)
			return
		}
		if r.URL.Path == "/api/receipt" {
			s.mu.Unlock()
			http.Error(w, "未确认", 404)
			return
		}
		p := s.pending
		if p == nil || p.ID != commit.ID || p.Seq != s.seq+1 || p.Seq > s.stepLimit {
			reject("没有匹配的候选动作")
			return
		}
		// A matching commit is single use even if the frame check fails.
		s.pending = nil
		a, b := s.lookup(p.Based), s.lookup(commit.Checked)
		if r.Context().Err() != nil || !time.Now().Before(p.expires) || a.id == 0 || b.id <= p.IssuedAtFrame ||
			a.epoch != p.Epoch || b.epoch != p.Epoch || s.f.epoch != p.Epoch || a.rev != s.revision || b.rev != s.revision ||
			time.Since(a.at) > 90*time.Second || time.Since(b.at) > 500*time.Millisecond {
			reject("画面或建议已失效，请重新观察")
			return
		}
		if s.rehearse {
			dry, err := rehearseClick(p)
			if err != nil || !s.f.fresh() || s.encoder.pending {
				reject("演练已取消")
				return
			}
			s.seq = p.Seq
			s.dryRuns++
			sent := receipt{After: s.f.id, Checked: b.id, Dry: dry}
			s.receipts[p.ID] = sent
			respond(sent)
			return
		}
		for i := 1; i <= 9; i++ {
			x, y := 390+(i-1)%3*211, 160+(i-1)/3*140
			if p.X >= x-95 && p.X <= x+95 && p.Y >= y-61 && p.Y <= y+61 {
				s.seq = p.Seq
				s.active = i
				s.confirmed = append(s.confirmed, i)
				s.clicks++
				s.revision++
				sent := receipt{Active: i, Clicks: s.clicks, After: s.f.id, Checked: b.id}
				s.receipts[p.ID] = sent
				respond(sent)
				return
			}
		}
		reject("点击不在测试按钮内")
	default:
		s.mu.Unlock()
		http.NotFound(w, r)
	}
}

// Caller holds mu.
func (s *server) stopModel() {
	if s.cancelModel != nil {
		s.cancelModel()
		s.cancelModel = nil
	}
}
