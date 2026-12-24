package main

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestHDMI(t *testing.T) {
	for _, tc := range []struct {
		in   [5]uint32
		err  syscall.Errno
		want string
	}{
		{[5]uint32{0, 0, 8191, 3324173984, 0}, 0, "CHECKHDMIINFO invalid w=0 h=8191"},
		{[5]uint32{0, 1920, 1080, 0xffffffff, 0}, 0, "CHECKHDMIINFO invalid w=1920 h=1080"},
		{[5]uint32{0, 1280, 720, 60, 1}, syscall.EIO, "CHECKHDMIINFO failed errno=5"},
		{[5]uint32{0, 1280, 720, 60, 1}, 0, "CHECKHDMIINFO scan=0 w=1280 h=720 fps=60 audio=1 supported=true"},
		{[5]uint32{1, 1920, 1080, 50, 0}, 0, "CHECKHDMIINFO scan=1 w=1920 h=1080 fps=50 audio=0 supported=false"},
	} {
		if got := describeHDMI(tc.in, tc.err); got != tc.want {
			t.Errorf("%q, want %q", got, tc.want)
		}
	}
}

func TestQualityID(t *testing.T) {
	for i, name := range []string{"eco", "balanced", "high", "", "1080p60", "2"} {
		if id, ok := qualityID(name, true); ok != (i < 3) || ok && int(id) != i {
			t.Fatal(name, id, ok)
		}
		if _, ok := qualityID(name, false); ok != (i == 0) {
			t.Fatal("diagnostic mode", name)
		}
	}
}

func TestModes(t *testing.T) {
	const path = "/tmp/private/video.sock"
	if !validOptions(false, true, false, "", true, 0) || !validOptions(true, false, false, "", false, 0) ||
		!validOptions(false, false, true, path, false, time.Minute) || !validOptions(false, false, true, path, false, time.Hour) {
		t.Fatal("valid mode rejected")
	}
	for _, d := range []time.Duration{0, -time.Second, 59 * time.Second, time.Minute + time.Millisecond, time.Hour + time.Second} {
		if validOptions(false, false, true, path, false, d) {
			t.Fatal("bad duration accepted", d)
		}
	}
	if validOptions(false, false, true, "", false, time.Minute) || validOptions(false, false, true, "video.sock", false, time.Minute) ||
		validOptions(true, false, true, path, false, time.Minute) || validOptions(false, true, true, path, false, time.Minute) ||
		validOptions(false, true, false, path, false, time.Minute) || validOptions(true, true, false, "", false, 0) {
		t.Fatal("ambiguous mode accepted")
	}
}

func TestSocket(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "video.sock")
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err = os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if e := privateSocket(path); e != nil {
		t.Fatal(e)
	}
	alias := filepath.Join(dir, "alias")
	if err = os.Symlink(path, alias); err != nil {
		t.Fatal(err)
	}
	if privateSocket(alias) == nil {
		t.Fatal("accepted symlink")
	}
	if err = os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if privateSocket(path) == nil {
		t.Fatal("accepted shared directory")
	}
}

func TestOwners(t *testing.T) {
	proc := t.TempDir()
	add := func(pid, name string) {
		t.Helper()
		root := filepath.Join(proc, pid)
		if e := os.MkdirAll(root+"/fd", 0700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(root+"/comm", []byte(name+"\n"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	add("101", "capture-arm")
	if e := os.Symlink("/dev/venc", proc+"/101/fd/7"); e != nil {
		t.Fatal(e)
	}
	if checkOwners(proc, 0) == nil || checkOwners(proc, 101) != nil {
		t.Fatal("incorrect child exemption")
	}
	add("102", "sunlogin_client")
	if checkOwners(proc, 101) == nil {
		t.Fatal("undetected vendor restart")
	}
}

func TestSupervisor(t *testing.T) {
	for _, which := range []string{"complete", "error", "timeout", "signal", "vendor"} {
		t.Run(which, func(t *testing.T) {
			done := make(chan error, 1)
			stop := make(chan os.Signal, 1)
			budget := 3 * time.Second
			failed := errors.New("failed")
			kills := 0
			switch which {
			case "complete":
				done <- nil
			case "error":
				done <- failed
			case "timeout":
				budget = 10 * time.Millisecond
			case "signal":
				stop <- syscall.SIGHUP
			}
			err := supervise(done, stop, budget, func() error { return failed }, func() { kills++; done <- nil })
			if (err == nil) != (which == "complete") || ((which == "error" || which == "vendor") && !errors.Is(err, failed)) {
				t.Fatal("unexpected exit", err)
			}
			if (kills == 1) != (which != "complete" && which != "error") || len(done) != 0 {
				t.Fatal("lost child status")
			}
		})
	}
}
