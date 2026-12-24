package main

import (
	"errors"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// The capture process is started independently, never by a browser request.
func listenMedia(path string) (*net.UnixListener, error) {
	dir, err := os.Lstat(filepath.Dir(path))
	if runtime.GOOS != "linux" || !filepath.IsAbs(path) || err != nil || !dir.IsDir() || dir.Mode().Perm() != 0700 {
		return nil, errors.New("media socket requires an absolute Linux path in a private 0700 directory")
	}
	return net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
}

func (s *server) acceptMedia(l *net.UnixListener) {
	// Never queue video from competing producers for later playback.
	slot := make(chan struct{}, 1)
	for {
		c, err := l.AcceptUnix()
		if err != nil {
			if !errors.Is(err, net.ErrClosed) {
				log.Print(err)
			}
			return
		}
		select {
		case slot <- struct{}{}:
			go func() {
				defer func() { c.Close(); <-slot }()
				s.consume(c)
			}()
		default:
			c.Close()
		}
	}
}

func (s *server) consume(r io.Reader) {
	for {
		if c, ok := r.(net.Conn); ok {
			c.SetReadDeadline(time.Now().Add(3 * time.Second))
		}
		if err := s.readPicture(r); err != nil {
			s.mu.Lock()
			s.encoder = encoderControl{}
			s.invalidate()
			s.mu.Unlock()
			if !errors.Is(err, io.EOF) {
				log.Printf("media stopped: %v", err)
			}
			return
		}
	}
}

// Preserve the last ID/epoch as counters, never a stale picture or decoder config.
func (s *server) invalidate() {
	s.cancelReview()
	clear(s.recent[:])
	s.notifyVideo()
	s.f = frame{id: s.f.id, epoch: s.f.epoch}
	s.codec = ""
	s.params = nil
}

// Called with mu held. A new stream never inherits a review of the old one.
func (s *server) cancelReview() {
	if s.frozen() {
		s.stopModel()
		s.lease, s.owner = "", ""
		s.reviewFrame = 0
		s.pending, s.receipts = nil, nil
	}
}

const staleAfter = 600 * time.Millisecond

func (f frame) fresh() bool { return !f.at.IsZero() && time.Since(f.at) < staleAfter }
