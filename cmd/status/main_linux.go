// Read-only A2 status unless explicitly supervising a maintenance capture.
// Never touch the UART, GPIO, EDID or vendor services.
package main

import (
	"encoding/binary"
	"flag"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

func qualityID(name string, capturing bool) (uint32, bool) {
	profile, ok := map[string]uint32{"eco": 0, "balanced": 1, "high": 2}[name]
	return profile, ok && (capturing || profile == 0)
}

func main() {
	check := flag.Bool("check-idle", false, "only inspect MPP and existing users")
	trial := flag.Bool("exclusive-trial", false, "maintenance only: 100 frames to stdout, requires vendor services offline")
	live := flag.Bool("exclusive-live", false, "maintenance only, after successful trial: timed live session over private socket")
	duration := flag.Duration("duration", 0, "required for live: 60s to 1h in whole seconds")
	media := flag.String("media-socket", "", "send video with VENC timestamps to a local a2d Unix socket")
	timed := flag.Bool("timed", false, "include A2V1 seq/PTS on trial stdout")
	quality := flag.String("quality", "eco", "VENC preset: eco, balanced, high")
	relock := flag.Bool("relock", false, "live only: wait up to 30s for stable input and recover at most three losses within the original duration")
	wait := flag.Duration("wait-input", 0, "diagnostic only: wait 1s to 30s for stable HDMI, without starting capture")
	flag.Parse()
	profile, ok := qualityID(*quality, *trial || *live)
	if !ok || flag.NArg() != 0 || !validOptions(*check, *trial, *live, *media, *timed, *duration) || !validRecovery(*relock, *wait, *check, *trial, *live) {
		flag.Usage()
		os.Exit(2)
	}
	if *wait != 0 {
		input, err := waitInput(time.Now().Add(*wait), nil, probeInput, 350*time.Millisecond)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println(describeHDMI(input, 0))
		return
	}
	if *check {
		if err := idle(); err != nil {
			fmt.Println("busy:", err)
		} else {
			fmt.Println("idle at time of inspection")
		}
		return
	}
	if *trial || *live {
		if err := captureSession(*media, *timed, *duration, profile, *relock); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	links, _ := filepath.Glob("/proc/[0-9]*/fd/*")
	for _, link := range links {
		target, _ := os.Readlink(link)
		switch target {
		case "/dev/ttyAMA1", "/dev/venc", "/dev/adv7611", "/dev/vi":
			pid := strings.Split(link, "/")[2]
			comm, _ := os.ReadFile("/proc/" + pid + "/comm")
			fmt.Printf("%s owner pid=%s %s\n", target, pid, strings.TrimSpace(string(comm)))
		}
	}
	info, cable, errno, e := readReceiver()
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
	fmt.Printf("CHECKCABLE=%d errno=%d\n", cable, errno)
	if cable == 1 && errno == 0 {
		fmt.Println(describeHDMI(info, 0))
	}
}

func readReceiver() (info [5]uint32, cable uint32, errno syscall.Errno, err error) {
	f, e := os.Open("/dev/adv7611")
	if e != nil {
		return info, 0, 0, e
	}
	defer f.Close()
	cable = 0xffffffff
	_, _, errno = syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), 0, uintptr(unsafe.Pointer(&cable)))
	if cable != 1 || errno != 0 {
		return
	}
	_, _, errno = syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), 1, uintptr(unsafe.Pointer(&info)))
	if errno != 0 {
		err = fmt.Errorf("CHECKHDMIINFO failed errno=%d", errno)
	}
	return
}

func describeHDMI(info [5]uint32, errno syscall.Errno) string {
	if errno != 0 {
		return fmt.Sprintf("CHECKHDMIINFO failed errno=%d", errno)
	}
	scan, w, h, fps := info[0], info[1], info[2], info[3]
	// An unlocked receiver may return garbage in the other fields even on ioctl success.
	if w == 0 || h == 0 || w >= 8191 || h >= 8191 || fps == 0 || fps > 240 || scan > 1 {
		return fmt.Sprintf("CHECKHDMIINFO invalid w=%d h=%d", w, h)
	}
	supported := supportedMode(info)
	return fmt.Sprintf("CHECKHDMIINFO scan=%d w=%d h=%d fps=%d audio=%d supported=%t", scan, w, h, fps, info[4], supported)
}

func validOptions(check, trial, live bool, media string, timed bool, duration time.Duration) bool {
	if live {
		return !trial && !check && !timed && filepath.IsAbs(media) && duration >= time.Minute && duration <= time.Hour && duration%time.Second == 0
	}
	return duration == 0 && (!trial && !timed && media == "" || trial && !check && (media == "" || filepath.IsAbs(media)))
}

func idle() error {
	b, err := os.ReadFile("/proc/umap/sys")
	if err != nil || !strings.Contains(string(b), "Hi3516A_MPP_V1.0.5.0 B030 Release") || !strings.Contains(string(b), "System State: 2 ") {
		return fmt.Errorf("expected idle B030 MPP")
	}
	return checkOwners("/proc", 0)
}

func checkOwners(proc string, child int) error {
	entries, err := os.ReadDir(proc)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if pid, e := strconv.Atoi(entry.Name()); e != nil || pid == child {
			continue
		}
		root := filepath.Join(proc, entry.Name())
		name, e := os.ReadFile(root + "/comm")
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return e
		}
		if strings.HasPrefix(string(name), "sunlogin_client") {
			return fmt.Errorf("vendor client still present: %s", entry.Name())
		}
		fds, e := os.ReadDir(root + "/fd")
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return e
		}
		for _, fd := range fds {
			link, e := os.Readlink(root + "/fd/" + fd.Name())
			if os.IsNotExist(e) {
				continue
			}
			if e != nil {
				return e
			}
			switch link {
			case "/dev/vi", "/dev/vpss", "/dev/venc", "/dev/vb", "/dev/hi_mipi", "/dev/adv7611", "/dev/sys":
				return fmt.Errorf("%s in use by PID %s", link, entry.Name())
			}
		}
	}
	return nil
}

func privateSocket(path string) error {
	dir := filepath.Dir(path)
	resolved, err := filepath.EvalSymlinks(dir)
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || err != nil || resolved != dir {
		return fmt.Errorf("expected absolute physical socket path")
	}
	for _, item := range []string{dir, path} {
		info, err := os.Lstat(item)
		if err != nil {
			return err
		}
		if info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) || (item == dir && (!info.IsDir() || info.Mode().Perm() != 0700)) || (item == path && info.Mode().Type() != os.ModeSocket) {
			return fmt.Errorf("expected own socket in private 0700 directory")
		}
	}
	return nil
}

func captureSession(media string, timed bool, duration time.Duration, profile uint32, relock bool) error {
	// Hardware is shared even if two supervisors run from different directories.
	guard, e := net.ListenUnix("unix", &net.UnixAddr{Name: "@a2-b030-exclusive", Net: "unix"})
	if e != nil {
		return fmt.Errorf("capture lock: %w", e)
	}
	defer guard.Close()
	bin, e := os.Executable()
	if e != nil {
		return e
	}
	f, e := os.Open(filepath.Join(filepath.Dir(bin), "capture-arm"))
	if e != nil {
		return e
	}
	defer f.Close()
	if e = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		return e
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGHUP, syscall.SIGTERM)
	defer signal.Stop(stop)
	if !relock {
		return captureOnce(f, media, timed, duration, profile, stop, 0)
	}
	if err := privateSocket(media); err != nil {
		return err
	}
	listener, err := os.Lstat(media)
	if err != nil {
		return err
	}
	end := time.Now().Add(duration)
	until, err := monotonicDeadline(end)
	if err != nil {
		return err
	}
	return recoverInput(end, profile, stop, func() ([5]uint32, error) {
		current, err := os.Lstat(media)
		if err != nil || !os.SameFile(listener, current) {
			return [5]uint32{}, fmt.Errorf("gateway changed")
		}
		return probeInput()
	}, time.Second, func(active uint32) error {
		return captureOnce(f, media, true, time.Until(end), active, stop, until)
	})
}

func captureOnce(f *os.File, media string, timed bool, duration time.Duration, profile uint32, stop <-chan os.Signal, until uint64) error {
	var e error
	if e = idle(); e != nil {
		return e
	}
	r, w, e := os.Pipe()
	if e != nil {
		return e
	}
	defer r.Close()
	defer w.Close()
	out := os.Stdout
	if media != "" {
		if err := privateSocket(media); err != nil {
			return err
		}
		c, err := net.DialTimeout("unix", media, time.Second)
		if err != nil {
			return err
		}
		defer c.Close()
		out, err = c.(*net.UnixConn).File()
		if err != nil {
			return err
		}
		defer out.Close()
		timed = true
	}
	arg := "--capture100"
	gate := []byte("A2B030OK")
	budget := 20 * time.Second
	if until != 0 {
		if duration < time.Second {
			return fmt.Errorf("insufficient live time")
		}
		arg = "--live-until"
		gate = binary.LittleEndian.AppendUint64([]byte("A2B030RL"), until)
		budget = duration + 3*time.Second
	} else if duration != 0 {
		arg = "--live-timed"
		gate = binary.LittleEndian.AppendUint32([]byte("A2B030LV"), uint32(duration/time.Second))
		budget = duration + 3*time.Second
	} else if timed {
		arg += "-timed"
	}
	if e = idle(); e != nil {
		return e
	}
	gate = binary.LittleEndian.AppendUint32(gate, profile)
	var adjustable uint32
	if media != "" {
		adjustable = 1
	}
	gate = binary.LittleEndian.AppendUint32(gate, adjustable)
	if _, e = w.Write(gate); e != nil {
		return e
	}
	w.Close()
	cmd := exec.Command(f.Name(), arg)
	cmd.ExtraFiles = []*os.File{r}
	cmd.Stdout = out
	cmd.Stderr = os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	select {
	case sig := <-stop:
		return fmt.Errorf("capture interrupted: %v", sig)
	default:
	}
	if e = cmd.Start(); e != nil {
		return e
	}
	finished := make(chan error, 1)
	go func() { finished <- cmd.Wait() }()
	return supervise(finished, stop, budget, func() error { return checkOwners("/proc", cmd.Process.Pid) }, func() { cmd.Process.Signal(syscall.SIGTERM) })
}

func supervise(finished <-chan error, stop <-chan os.Signal, budget time.Duration, owners func() error, terminate func()) error {
	deadline := time.NewTimer(budget)
	defer deadline.Stop()
	check := time.NewTicker(time.Second)
	defer check.Stop()
	var cause error
	for cause == nil {
		select {
		case e := <-finished:
			return e
		case sig := <-stop:
			cause = fmt.Errorf("capture interrupted: %v", sig)
		case <-deadline.C:
			cause = fmt.Errorf("capture deadline exceeded")
		case <-check.C:
			cause = owners()
		}
	}
	terminate()
	// Never force-kill an SDK call or relinquish exclusivity before cleanup.
	if e := <-finished; e != nil {
		return fmt.Errorf("%w; capture exit: %v", cause, e)
	}
	return cause
}
