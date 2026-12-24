package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

var hd = [5]uint32{0, 1920, 1080, 60}

func TestRecoveryModes(t *testing.T) {
	for _, d := range []time.Duration{-1, time.Millisecond, time.Second, 30 * time.Second, 31 * time.Second} {
		if validRecovery(false, d, false, false, false) != (d == time.Second || d == 30*time.Second) || validRecovery(true, d, false, false, true) || validRecovery(false, d, false, true, false) || validRecovery(false, d, true, false, false) {
			t.Fatal(d)
		}
	}
	if validRecovery(true, 0, false, true, false) || validRecovery(true, 0, false, false, false) || !validRecovery(true, 0, false, false, true) {
		t.Fatal("wrong mode")
	}
	if _, err := monotonicDeadline(time.Now().Add(-time.Second)); err == nil {
		t.Fatal("expired end")
	}
}

func TestStableSamples(t *testing.T) {
	seq := [][5]uint32{hd, {0, 0, 8191, 61}, hd, {0, 1280, 720, 60}, {0, 1920, 1080, 29}, {0, 1920, 1080, 30}, hd, {0, 1920, 1080, 61}}
	i := 0
	m, err := waitInput(time.Now().Add(time.Second), nil, func() ([5]uint32, error) { i++; return seq[i-1], nil }, time.Millisecond)
	if err != nil || i != len(seq) || m[3] != 61 {
		t.Fatal(i, m, err)
	}
	if _, err := waitInput(time.Now().Add(20*time.Millisecond), nil, func() ([5]uint32, error) { return [5]uint32{}, nil }, time.Millisecond); err == nil {
		t.Fatal("unlocked")
	}
}

func TestRecoveryLimits(t *testing.T) {
	lost := exec.Command("/bin/sh", "-c", "exit 75").Run()
	if e, ok := lost.(*exec.ExitError); !ok || e.ExitCode() != 75 {
		t.Fatal(lost)
	}
	for _, tc := range []struct {
		name   string
		n      int
		result error
	}{
		{"limit", 4, lost}, {"wrapped", 1, fmt.Errorf("failed: %w", lost)}, {"owner", 1, lost}, {"error", 1, errors.New("cleanup")}, {"stop", 0, nil}, {"deadline", 0, nil}, {"success", 1, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stop := make(chan os.Signal, 1)
			if tc.name == "stop" {
				stop <- syscall.SIGTERM
			}
			end := time.Now().Add(3 * time.Second)
			if tc.name == "deadline" {
				end = time.Now().Add(500 * time.Millisecond)
			}
			n := 0
			err := recoverInput(end, 2, stop, func() ([5]uint32, error) {
				if tc.name == "owner" && n != 0 {
					return hd, errors.New("busy")
				}
				return [5]uint32{0, 1920, 1080, 25}, nil
			}, time.Millisecond, func(p uint32) error {
				if p != 1 {
					t.Fatal("not balanced")
				}
				n++
				return tc.result
			})
			if (err == nil) != (tc.name == "success") || n != tc.n {
				t.Fatal(n, err)
			}
		})
	}
}

func TestRecoveryGate(t *testing.T) {
	if os.Getenv("A2_TEST_GATE") != "1" {
		t.Skip("board lifecycle mock only")
	}
	if err := idle(); err != nil {
		t.Skip("busy; no mock supervisor launch", err)
	}
	f, err := os.Open("./lifecycle-arm")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	dir := t.TempDir()
	if err = os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "video.sock")
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	end := time.Now().Add(time.Minute)
	until, err := monotonicDeadline(end)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	err = recoverInput(end, 2, nil, func() ([5]uint32, error) {
		if n == 0 {
			return hd, nil
		}
		return [5]uint32{0, 1280, 720, 60}, nil
	}, 10*time.Millisecond, func(p uint32) error {
		n++
		result := captureOnce(f, path, true, time.Until(end), p, nil, until)
		l.SetDeadline(time.Now().Add(time.Second))
		c, e := l.AcceptUnix()
		if e != nil {
			t.Fatal(e, result)
		}
		defer c.Close()
		c.SetReadDeadline(time.Now().Add(time.Second))
		b, e := io.ReadAll(io.LimitReader(c, 13))
		if e != nil || len(b) != 12 || binary.LittleEndian.Uint64(b) != until || binary.LittleEndian.Uint32(b[8:]) != p || p != uint32(4-2*n) {
			t.Fatal(b, e, result)
		}
		return result
	})
	if err != nil || n != 2 {
		t.Fatal(n, err)
	}
	fmt.Println("PASS Go/ARM gate: loss, EOF, new socket, high to eco, identical deadline")
}
