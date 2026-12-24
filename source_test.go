package main

import (
	"bytes"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func packet(seq uint32, pts uint64, au []byte) []byte {
	b := append([]byte("A2V1"), au[:4]...)
	b = be.AppendUint32(b, seq)
	b = be.AppendUint64(b, pts)
	return append(b, au[4:4+be.Uint32(au)]...)
}

func TestVenc(t *testing.T) {
	key, _ := files.ReadFile("fixture/4.au")
	delta := key[4+be.Uint32(key):]
	s := &server{source: "venc"}
	send := func(seq uint32, pts uint64, au []byte) {
		t.Helper()
		if err := s.readPicture(bytes.NewReader(packet(seq, pts, au))); err != nil {
			t.Fatal(err)
		}
	}
	send(0xffffffff, 0, key)
	send(0, 100000, delta)
	if s.f.epoch != 1 || s.f.pts != 100000 || s.f.id != 2 {
		t.Fatal("sequence wrap")
	}
	for _, bad := range [][]byte{packet(1, 100000, delta), packet(1, 1, key), key, packet(1, 200000, delta)[:18], packet(1, 200000, key)[:25]} {
		if s.readPicture(bytes.NewReader(bad)) == nil {
			t.Fatal("invalid timestamp or framing")
		}
	}
	send(2, 300000, delta)
	send(3, 400000, delta)
	if s.f.fresh() || s.f.id != 2 || s.codec != "" {
		t.Fatal("delta after gap")
	}
	send(4, 500000, key)
	send(5, 600000, key)
	if s.f.epoch != 2 || s.f.id != 4 {
		t.Fatal("bad IDR recovery")
	}
	s.f.at = time.Now().Add(-time.Second)
	send(6, 700000, delta)
	send(7, 800000, key)
	if s.f.epoch != 3 || s.f.id != 5 {
		t.Fatal("time gap")
	}
	updated := bytes.Clone(key)
	i := bytes.Index(updated, []byte{0, 0, 1, 0x67})
	if i < 0 {
		t.Fatal("fixture SPS")
	}
	updated[i+7] ^= 1 // same profile, different SPS
	send(8, 900000, updated)
	if s.f.epoch != 4 || s.f.id != 6 {
		t.Fatal("missed SPS change")
	}
	s.consume(bytes.NewReader(nil))
	if s.f.fresh() || len(s.f.au) != 0 || s.codec != "" {
		t.Fatal("stale picture after EOF")
	}
	send(0, 0, key)
	if s.f.epoch != 5 || s.f.id != 7 {
		t.Fatal("source restart")
	}
}

func TestProducerRestart(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux producer transport")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "video.sock")
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if l, e := listenMedia(path); e == nil {
		l.Close()
		t.Fatal("accepted public directory")
	}
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	l, err := listenMedia(path)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	s := &server{source: "venc"}
	go s.acceptMedia(l)
	key, _ := files.ReadFile("fixture/4.au")
	wait := func(id uint32, live bool) {
		t.Helper()
		for i := 0; i < 200; i++ {
			f := s.current()
			if f.id == id && f.epoch == id && f.at.IsZero() != live {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("wrong producer state", id, live)
	}
	dial := func() net.Conn {
		c, e := net.Dial("unix", path)
		if e != nil {
			t.Fatal(e)
		}
		c.SetDeadline(time.Now().Add(time.Second))
		return c
	}
	for id := uint32(1); id <= 2; id++ {
		c := dial()
		if _, e := c.Write(packet(0, 0, key)); e != nil {
			t.Fatal(e)
		}
		wait(id, true)
		other := dial()
		if _, e := other.Read(make([]byte, 1)); e != io.EOF {
			t.Fatal("competing source not closed", e)
		}
		other.Close()
		c.Close()
		wait(id, false)
	}
}
