package main

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"
	"unsafe"
)

func validRecovery(relock bool, wait time.Duration, check, trial, live bool) bool {
	if wait != 0 {
		return !relock && !check && !trial && !live && wait >= time.Second && wait <= 30*time.Second
	}
	return !relock || live
}

// Go's time.Time monotonic component is process-relative. Use the same
// kernel CLOCK_MONOTONIC as capture.c to share one immutable end across exec.
func monotonicDeadline(end time.Time) (uint64, error) {
	var ts syscall.Timespec
	_, _, errno := syscall.Syscall(syscall.SYS_CLOCK_GETTIME, 1, uintptr(unsafe.Pointer(&ts)), 0)
	if errno != 0 {
		return 0, errno
	}
	remaining := time.Until(end)
	if remaining <= 0 || remaining > time.Hour {
		return 0, fmt.Errorf("invalid live deadline")
	}
	return uint64((ts.Nano() + remaining.Nanoseconds()) / 1e6), nil
}

func supportedMode(m [5]uint32) bool {
	return m[0] == 0 && m[3] >= 23 && m[3] <= 61 && (m[1] == 1280 && m[2] == 720 || m[1] == 1920 && m[2] == 1080)
}

func probeInput() ([5]uint32, error) {
	if err := idle(); err != nil {
		return [5]uint32{}, err
	}
	info, cable, errno, err := readReceiver()
	if err != nil {
		return info, err
	}
	if errno != 0 || cable > 1 {
		return info, fmt.Errorf("receiver check failed: cable=%d errno=%d", cable, errno)
	}
	return info, nil
}

type probe func() ([5]uint32, error)

// Two consecutive matching samples, allowing the driver's 60/61 rounding
// but not a transition across the 30 Hz high-preset threshold.
func waitInput(end time.Time, stop <-chan os.Signal, sample probe, interval time.Duration) ([5]uint32, error) {
	var last [5]uint32
	deadline := time.NewTimer(time.Until(end))
	defer deadline.Stop()
	tick := time.NewTimer(0)
	defer tick.Stop()
	for {
		select {
		case sig := <-stop:
			return last, fmt.Errorf("input wait interrupted: %v", sig)
		case <-deadline.C:
			return last, fmt.Errorf("HDMI wait expired: %s", describeHDMI(last, 0))
		case <-tick.C:
		}
		if !time.Now().Before(end) {
			return last, fmt.Errorf("HDMI wait expired")
		}
		m, err := sample()
		if err != nil {
			return last, err
		}
		if !time.Now().Before(end) {
			return m, fmt.Errorf("HDMI wait expired")
		}
		if supportedMode(m) && supportedMode(last) && m[1] == last[1] && m[2] == last[2] &&
			m[3]+1 >= last[3] && last[3]+1 >= m[3] && (m[3] >= 30) == (last[3] >= 30) {
			return m, nil
		}
		last = m
		tick.Reset(interval)
	}
}

// Only the direct child exit 75 permits re-entry. Never unwrap a supervisor
// failure, retry an SDK error, or keep the previous producer socket open.
func recoverInput(end time.Time, profile uint32, stop <-chan os.Signal, sample probe, interval time.Duration, run func(uint32) error) error {
	for attempt := 0; attempt <= 3; attempt++ {
		limit := time.Now().Add(30 * time.Second)
		if end.Before(limit) {
			limit = end
		}
		m, err := waitInput(limit, stop, sample, interval)
		if err != nil {
			return err
		}
		select {
		case sig := <-stop:
			return fmt.Errorf("capture interrupted: %v", sig)
		default:
		}
		if time.Until(end) < time.Second {
			return fmt.Errorf("insufficient live time")
		}
		active := profile
		if m[1] == 1280 {
			active = 0
		} else if m[3] < 30 && active == 2 {
			active = 1
		}
		fmt.Fprintf(os.Stderr, "HDMI session %d: %s preset=%d\n", attempt+1, describeHDMI(m, 0), active)
		err = run(active)
		if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 75 {
			return err
		}
	}
	return fmt.Errorf("HDMI recovery limit exceeded")
}
