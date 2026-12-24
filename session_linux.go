package main

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"syscall"
	"time"
)

// Transient appliance session. Only a freshly staged executable and optional
// public CA bundle are files. Only MacTrial can request bounded VI bursts.
type sessionSpec struct {
	IP, Pair, Cert, Key, Source string
	Seconds                     int
	Provider                    *provider
	Review                      bool
	Rehearse                    bool
	SingleReview                bool
	MacTrial                    bool
	BrowserTasks                bool
	ResumeSafari                bool
	VerifyPage                  bool
}

func init() { sessionCommand = runSessionCommand }

func sessionDir() (string, error) {
	dir, err := os.Getwd()
	if err != nil || !regexp.MustCompile(`^/tmp/a2session\.[a-zA-Z0-9]{6}$`).MatchString(dir) {
		return "", errors.New("private session directory required")
	}
	var fs syscall.Statfs_t
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) || syscall.Statfs(dir, &fs) != nil || fs.Type != 0x01021994 {
		return "", errors.New("expected own 0700 tmpfs directory")
	}
	exe, err := os.Executable()
	if err != nil || exe != filepath.Join(dir, "a2d-arm") {
		return "", errors.New("unexpected session executable")
	}
	return dir, nil
}

func runSessionCommand(mode string) error {
	dir, err := sessionDir()
	if err != nil {
		return err
	}
	switch mode {
	case "session-stop":
		c, err := net.DialTimeout("unix", dir+"/stop.sock", 2*time.Second)
		if err != nil {
			return err
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(4 * time.Second))
		if _, err = c.Write([]byte("STOP\n")); err != nil {
			return err
		}
		var ack [3]byte
		if _, err = io.ReadFull(c, ack[:]); err != nil || string(ack[:]) != "OK\n" {
			return errors.New("shutdown not confirmed")
		}
		return nil
	case "session-start", "session-worker":
	default:
		return errors.New("unknown session command")
	}
	data, err := io.ReadAll(io.LimitReader(os.Stdin, 32769))
	defer clear(data)
	if err != nil || len(data) == 0 || len(data) > 32768 {
		return errors.New("bad session input")
	}
	if mode == "session-start" {
		return detachSession(data)
	}
	ready := os.NewFile(3, "ready")
	if ready == nil {
		return errors.New("no readiness pipe")
	}
	defer ready.Close()
	return serveSession(dir, data, ready)
}

// Disconnect all SSH descriptors. Only signal success after binding TLS and
// both local sockets; the worker owns the directory until shutdown.
func detachSession(data []byte) error {
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	defer r.Close()
	defer w.Close()
	cmd := exec.Command("./a2d-arm", "session-worker")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Env = []string{"SSL_CERT_FILE=ca.pem"}
	cmd.Stdin = bytes.NewReader(data)
	cmd.ExtraFiles = []*os.File{w}
	if err = cmd.Start(); err != nil {
		return err
	}
	w.Close()
	r.SetReadDeadline(time.Now().Add(8 * time.Second))
	var ack [6]byte
	if _, err = io.ReadFull(r, ack[:]); err != nil || string(ack[:]) != "READY\n" {
		cmd.Process.Kill() // our own unready web worker, never a capture process
		cmd.Wait()
		return errors.New("session startup failed: check certificate, clock and listener")
	}
	fmt.Println("READY")
	return cmd.Process.Release()
}

func parseSession(data []byte) (sessionSpec, tls.Certificate, error) {
	var cfg sessionSpec
	invalid := errors.New("invalid session config")
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(&cfg) != nil || dec.Decode(new(any)) != io.EOF {
		return cfg, tls.Certificate{}, invalid
	}
	ip, err := netip.ParseAddr(cfg.IP)
	if err != nil || !ip.Is4() || !ip.IsPrivate() || cfg.Seconds < 20 || cfg.Seconds > 3600 || !regexp.MustCompile(`^[a-zA-Z0-9_-]{32}$`).MatchString(cfg.Pair) {
		return cfg, tls.Certificate{}, invalid
	}
	if cfg.BrowserTasks && (!cfg.MacTrial || cfg.ResumeSafari || cfg.VerifyPage) {
		return cfg, tls.Certificate{}, invalid
	}
	if (cfg.ResumeSafari || cfg.VerifyPage) && !cfg.MacTrial || cfg.ResumeSafari && cfg.VerifyPage || cfg.MacTrial && (cfg.Source != "venc" || cfg.Review || cfg.Rehearse || cfg.SingleReview || cfg.Provider == nil || cfg.Seconds > 360 && !cfg.BrowserTasks) {
		return cfg, tls.Certificate{}, invalid
	}
	if cfg.Rehearse && (cfg.Source != "venc" || cfg.Review) {
		return cfg, tls.Certificate{}, invalid
	}
	if cfg.SingleReview && !cfg.Review && !cfg.Rehearse || (cfg.Provider != nil && !cfg.Provider.valid()) || !(cfg.Source == "simulator" && !cfg.Review || cfg.Source == "venc" && (cfg.MacTrial || cfg.Rehearse || cfg.Review == (cfg.Provider != nil))) {
		return cfg, tls.Certificate{}, invalid
	}
	pair, err := tls.X509KeyPair([]byte(cfg.Cert), []byte(cfg.Key))
	if err != nil {
		return cfg, tls.Certificate{}, invalid
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	now := time.Now()
	if err != nil || leaf.VerifyHostname(cfg.IP) != nil || now.Before(leaf.NotBefore) || now.Add(time.Duration(cfg.Seconds)*time.Second).After(leaf.NotAfter) {
		return cfg, tls.Certificate{}, invalid
	}
	return cfg, pair, nil
}

func serveSession(dir string, data []byte, ready *os.File) error {
	cfg, pair, err := parseSession(data)
	clear(data)
	if err != nil {
		return err
	}
	cfg.Key = ""
	addr := net.JoinHostPort(cfg.IP, "18443")
	s := &server{start: time.Now(), viewers: make(chan struct{}, 3), origin: "https://" + addr, pair: cfg.Pair, source: cfg.Source, review: cfg.Review}
	s.rehearse = cfg.Rehearse
	if cfg.Provider != nil {
		s.cloud = *cfg.Provider
		s.singleReview = cfg.SingleReview || cfg.Rehearse
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(stop)
	listener, err := net.Listen("tcp4", addr)
	if err != nil {
		return err
	}
	defer listener.Close()
	ctl, err := listenMedia(dir + "/stop.sock")
	if err != nil {
		return err
	}
	defer ctl.Close()
	var video *net.UnixListener
	if cfg.MacTrial {
		s.mac = &macTrial{capture: macCapture, send: macSend, click: macClick, text: macText, key: macKey, interactive: cfg.BrowserTasks}
		if cfg.VerifyPage {
			s.mac.verifyOnly = true
			s.mac.history = []string{"verify_page"}
		}
		if cfg.ResumeSafari {
			s.mac.history = []string{"launch_safari", "newtab"}
		}
	} else if cfg.Source == "venc" {
		video, err = listenMedia(dir + "/video.sock")
		if err != nil {
			return err
		}
		defer video.Close()
		go s.acceptMedia(video)
	} else {
		raw, _ := files.ReadFile("fixture/0.au")
		s.codec = avcCodec(raw)
		go simulator(s)
	}
	srv := s.httpServer(addr)
	srv.TLSConfig.Certificates = []tls.Certificate{pair}
	done := make(chan error, 1)
	go func() { done <- srv.ServeTLS(listener, "", "") }()
	request := make(chan net.Conn, 1)
	go func() {
		for {
			c, e := ctl.Accept()
			if e != nil {
				return
			}
			c.SetReadDeadline(time.Now().Add(time.Second))
			var b [5]byte
			if _, e = io.ReadFull(c, b[:]); e == nil && string(b[:]) == "STOP\n" {
				request <- c
				return
			}
			c.Close()
		}
	}()
	var caller net.Conn
	if _, err = ready.WriteString("READY\n"); err == nil {
		ready.Close()
		select {
		case <-time.After(time.Duration(cfg.Seconds) * time.Second):
		case <-stop:
		case caller = <-request:
		case err = <-done:
		}
	}
	ctl.Close()
	if video != nil {
		video.Close()
	}
	srv.Close()
	s.mu.Lock()
	s.stopModel()
	s.lease = ""
	s.mu.Unlock()
	if s.mac != nil {
		s.mac.ioLock.Lock()
		s.mac.ioLock.Unlock()
	}
	// Never recursively remove a staging directory. A foreign file keeps it intact.
	if cfg.Provider != nil {
		os.Remove(dir + "/ca.pem")
	}
	if e := os.Remove(dir + "/a2d-arm"); e != nil {
		return e
	}
	if e := os.Remove(dir); e != nil {
		return e
	}
	if caller != nil {
		defer caller.Close()
		_, err = caller.Write([]byte("OK\n"))
	}
	return err
}
