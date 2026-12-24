package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"embed"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"image/jpeg"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

//go:embed web fixture
var files embed.FS

type server struct {
	mac                        *macTrial
	encoder                    encoderControl
	source                     string
	mu                         sync.Mutex
	start, until, loginAfter   time.Time
	f                          frame
	recent                     [8]frame
	waiting                    int
	updated                    chan struct{}
	params                     []byte
	history                    [1500]stamp
	active, clicks             int
	revision, seq              uint32
	lease, origin, pair, codec string
	owner                      string
	manualLease, manualOwner   string
	manualUntil                time.Time
	cloudTask                  bool
	review                     bool
	rehearse                   bool // VENC only: encode one gesture in memory; no device access
	dryRuns                    int
	singleReview               bool
	reviewFrame                uint32
	stepLimit, observations    uint32
	pending                    *candidate
	receipts                   map[string]receipt
	sessions                   map[string]time.Time
	confirmed                  []int
	cloud                      provider
	viewers                    chan struct{}
	cancelModel                context.CancelFunc
	calls                      int
	lastCall                   time.Time
}

func token() string {
	var b [24]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b[:])
}
func (s *server) sameOrigin(r *http.Request) bool { return r.Header.Get("Origin") == s.origin }
func (s *server) authorized(r *http.Request) bool {
	if s.pair == "" {
		return true
	}
	c, e := r.Cookie("__Host-a2")
	if e != nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return time.Now().Before(s.sessions[c.Value])
}
func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}
func read(w http.ResponseWriter, r *http.Request, v any, n int64) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, n))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		http.Error(w, "bad request", 400)
		return false
	}
	return true
}
func (s *server) handler() http.Handler {
	m := http.NewServeMux()
	dir, _ := fs.Sub(files, "web")
	m.Handle("GET /", http.FileServerFS(dir))
	m.HandleFunc("GET /api/snapshot", s.snapshot)
	m.HandleFunc("GET /video", s.video)
	m.HandleFunc("POST /api/quality", s.setQuality)
	m.HandleFunc("GET /api/caps", func(w http.ResponseWriter, r *http.Request) {
		if s.source == "venc" && r.URL.Query().Get("wait") == "1" {
			if !s.waitVideo(w, r, 4*time.Second) {
				return
			}
		}
		s.mu.Lock()
		caps := map[string]any{"model": s.cloud.Model, "codec": s.codec, "source": s.source, "clicks": s.clicks, "active": s.active, "epoch": s.f.epoch, "live": s.f.fresh(), "frame": s.f.id, "seq": s.f.seq, "pts": s.f.pts, "review": s.review}
		if s.rehearse {
			caps["rehearse"], caps["dryRuns"] = true, s.dryRuns
		}
		if s.encoder.conn != nil && s.f.fresh() && !s.encoder.pending {
			caps["quality"] = presets[s.encoder.active]
			caps["qualities"] = presets[:s.encoder.max+1]
		}
		s.mu.Unlock()
		if (s.frozen() || s.mac != nil) && s.cloud.valid() {
			caps["destination"] = s.cloud.destination()
		}
		if s.mac != nil {
			caps["macTrial"] = true
			caps["browserTasks"] = s.mac.interactive
			caps["verifyOnly"] = s.mac.verifyOnly
		}
		reply(w, caps)
	})
	m.HandleFunc("POST /api/login", func(w http.ResponseWriter, r *http.Request) {
		var a struct{ Code string }
		if !read(w, r, &a, 256) {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if time.Now().Before(s.loginAfter) {
			http.Error(w, "wait", 429)
			return
		}
		s.loginAfter = time.Now().Add(time.Second)
		if s.pair == "" || subtle.ConstantTimeCompare([]byte(a.Code), []byte(s.pair)) != 1 {
			http.Error(w, "invalid", 403)
			return
		}
		if s.sessions == nil {
			s.sessions = make(map[string]time.Time)
		}
		for k, expires := range s.sessions {
			if time.Now().After(expires) {
				delete(s.sessions, k)
			}
		}
		if len(s.sessions) >= 16 {
			http.Error(w, "too many sessions", 429)
			return
		}
		id := token()
		s.sessions[id] = time.Now().Add(30 * time.Minute)
		http.SetCookie(w, &http.Cookie{Name: "__Host-a2", Value: id, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, Path: "/", MaxAge: 1800})
		reply(w, true)
	})
	for _, path := range []string{"lease", "heartbeat", "stop", "prepare", "action", "receipt"} {
		m.HandleFunc("POST /api/"+path, s.control)
	}
	m.HandleFunc("POST /api/decide", s.decide)
	if s.mac != nil {
		m.HandleFunc("POST /api/mac/{op}", s.macAPI)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' blob: data:; frame-ancestors 'none'; object-src 'none'; base-uri 'none'; form-action 'none'")
		if !strings.HasSuffix(s.origin, "://"+r.Host) || r.Method == "POST" && (!s.sameOrigin(r) || r.Header.Get("Content-Type") != "application/json") {
			http.Error(w, "origin", 403)
			return
		}
		if r.URL.EscapedPath() != r.URL.Path {
			http.Error(w, "invalid path", 400)
			return
		}
		public := r.URL.Path == "/" || r.URL.Path == "/style.css" || r.URL.Path == "/app.js" || r.URL.Path == "/api/login"
		if !public && !s.authorized(r) {
			http.Error(w, "login", 401)
			return
		}
		m.ServeHTTP(w, r)
	})
}

func (s *server) decide(w http.ResponseWriter, r *http.Request) {
	if (s.source != "simulator" && !s.frozen()) || !s.cloud.valid() {
		http.Error(w, "未连接模型", 503)
		return
	}
	var q struct {
		Task, Image, Lease string
		Frame              uint32
		Left, Top          int
	}
	if !read(w, r, &q, 600<<10) {
		return
	}
	const prefix = "data:image/jpeg;base64,"
	data, e := base64.StdEncoding.DecodeString(strings.TrimPrefix(q.Image, prefix))
	cfg, ce := jpeg.DecodeConfig(bytes.NewReader(data))
	if e != nil || ce != nil || !strings.HasPrefix(q.Image, prefix) || q.Left < 0 || q.Top < 0 || q.Left > 960-cfg.Width || q.Top > 540-cfg.Height || len(q.Task) > 2400 || len(q.Task) == 0 {
		http.Error(w, "invalid image/task", 400)
		return
	}
	s.mu.Lock()
	st := s.lookup(q.Frame)
	maxAge := time.Second
	if s.frozen() {
		maxAge = 30 * time.Second
	}
	invalidReview := s.frozen() && (q.Frame != s.reviewFrame || !s.f.fresh() || s.observations != 0 || cfg.Width < 32 || cfg.Height < 32 || s.singleReview && s.calls != 0)
	if invalidReview || !s.owns(r, q.Lease) || !s.cloudTask || s.pending != nil || s.observations > s.seq || (s.stepLimit == 1 && s.seq > 0) || st.id == 0 || st.rev != s.revision || st.epoch != s.f.epoch || time.Since(st.at) > maxAge || s.calls >= 30 || time.Since(s.lastCall) < time.Second {
		s.mu.Unlock()
		http.Error(w, "lease/frame/budget", 409)
		return
	}
	s.calls++
	s.observations++
	s.lastCall = time.Now()
	if len(s.confirmed) > 0 {
		q.Task += fmt.Sprintf("\nAlready clicked in this task (button numbers, in order): %v. Only suggest the next remaining step. Return finish if done.", s.confirmed)
	}
	// The observation counter admits only one decision per step. An older
	// request must not reserve a global slot after STOP or lease turnover.
	ctx, cancel := context.WithCancel(r.Context())
	s.cancelModel = cancel
	s.mu.Unlock()
	defer cancel()
	go s.watchModel(ctx, cancel, q.Lease)
	a, err := s.cloud.decide(ctx, q.Task, q.Image, cfg.Width, cfg.Height, s.review)
	s.mu.Lock()
	if s.lease == q.Lease {
		s.cancelModel = nil
	}
	if ctx.Err() != nil || !s.owns(r, q.Lease) || st.rev != s.revision || st.epoch != s.f.epoch || !s.f.fresh() {
		s.mu.Unlock()
		http.Error(w, "cancelled", 409)
		return
	}
	if err != nil {
		s.mu.Unlock()
		http.Error(w, err.Error(), 502)
		return
	}
	if a.Type != "click" {
		s.mu.Unlock()
		reply(w, a)
		return
	}
	if !s.canPrepare() || s.seq >= s.stepLimit {
		s.mu.Unlock()
		http.Error(w, "已到动作上限，请核对结果", 409)
		return
	}
	// Only the gateway translates the model's crop-relative suggestion into
	// the actual target. The browser independently checks it before display.
	point := s.prepare(st, *a.X+q.Left, *a.Y+q.Top)
	s.mu.Unlock()
	if point == nil {
		http.Error(w, "无法登记候选动作", 409)
		return
	}
	reply(w, struct {
		suggestion
		Pending *candidate `json:"pending"`
	}{a, point})
}

// Check the sliding heartbeat deadline again on wakeup. No timer is active
// between observations; an explicit STOP cancels immediately under mu.
func (s *server) watchModel(ctx context.Context, cancel context.CancelFunc, lease string) {
	for {
		s.mu.Lock()
		deadline := s.until
		if liveUntil := s.f.at.Add(staleAfter); s.frozen() && liveUntil.Before(deadline) {
			deadline = liveUntil
		}
		if s.pair != "" && s.sessions[s.owner].Before(deadline) {
			deadline = s.sessions[s.owner]
		}
		active := s.lease == lease && time.Now().Before(deadline)
		if !active && s.lease == lease {
			s.cancelReview()
		}
		s.mu.Unlock()
		if !active {
			cancel()
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Until(deadline)):
		}
	}
}

func (s *server) httpServer(addr string) *http.Server {
	return &http.Server{Addr: addr, Handler: s.handler(), ReadHeaderTimeout: 4 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 48 * time.Second, IdleTimeout: 25 * time.Second, MaxHeaderBytes: 8192, TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12}}
}

var sessionCommand func(string) error // provided by the Linux build only

func main() {
	if len(os.Args) == 2 && sessionCommand != nil && strings.HasPrefix(os.Args[1], "session-") {
		if err := sessionCommand(os.Args[1]); err != nil {
			log.Fatal(err)
		}
		return
	}
	addr := flag.String("listen", "127.0.0.1:8311", "IP:port")
	cert := flag.String("cert", "", "PEM certificate")
	key := flag.String("tls-key", "", "PEM private key")
	stdin := flag.Bool("provider-stdin", false, "read provider config via stdin")
	ttl := flag.Duration("ttl", 0, "automatic shutdown")
	source := flag.String("source", "simulator", "simulator, jpeg, annexb or venc; external sources never execute actions")
	review := flag.Bool("review-only", false, "enable one-image questions for VENC only, requires explicit provider and browser confirmation")
	rehearse := flag.Bool("rehearse", false, "VENC: preview one approved click in memory, no HID; optional provider limited to one image")
	mediaSocket := flag.String("media-socket", "", "local producer socket in private directory instead of stdin (Linux)")
	flag.Parse()
	host, _, err := net.SplitHostPort(*addr)
	if err != nil {
		log.Fatal(err)
	}
	s := &server{start: time.Now(), viewers: make(chan struct{}, 3), origin: "http://" + *addr, pair: os.Getenv("A2_PAIR")}
	if *cert != "" {
		s.origin = "https://" + *addr
		if len(s.pair) < 16 {
			log.Fatal("need A2_PAIR (>=16 characters)")
		}
	} else if !net.ParseIP(host).IsLoopback() || s.pair != "" {
		log.Fatal("use TLS and pairing on LAN")
	}
	s.source = *source
	s.review = *review
	s.rehearse, s.singleReview = *rehearse, *rehearse
	if s.rehearse && (s.source != "venc" || s.review) {
		log.Fatal("rehearsal requires VENC and excludes review-only")
	}
	validSource := false
	switch *source {
	case "simulator":
		validSource = !*review && *mediaSocket == ""
	case "jpeg", "annexb":
		validSource = !*stdin && !*review
	case "venc":
		validSource = s.rehearse || *stdin == *review
	}
	if !validSource {
		log.Fatal("invalid source or provider for preview")
	}
	var media io.Reader = os.Stdin
	if *stdin {
		// A single JSON line, followed by A2V1 when the fixture shares stdin.
		reader := bufio.NewReaderSize(os.Stdin, 16384)
		line, err := reader.ReadSlice('\n')
		if (err != nil && err != io.EOF) || json.Unmarshal(line, &s.cloud) != nil || !s.cloud.valid() {
			log.Fatal("invalid provider config")
		}
		clear(line)
		media = reader
	}
	if s.source == "simulator" {
		b, _ := files.ReadFile("fixture/0.au")
		s.codec = avcCodec(b)
		go simulator(s)
	} else if *mediaSocket != "" {
		listener, e := listenMedia(*mediaSocket)
		if e != nil {
			log.Fatal(e)
		}
		defer listener.Close()
		go s.acceptMedia(listener)
	} else {
		go s.consume(media)
	}
	srv := s.httpServer(*addr)
	if *ttl > 0 {
		time.AfterFunc(*ttl, func() { srv.Close() })
	}
	fmt.Fprintln(os.Stderr, s.origin, s.source, s.cloud.Model)
	if *cert != "" {
		err = srv.ListenAndServeTLS(*cert, *key)
	} else {
		err = srv.ListenAndServe()
	}
	if err != http.ErrServerClosed {
		log.Fatal(err)
	}
}
