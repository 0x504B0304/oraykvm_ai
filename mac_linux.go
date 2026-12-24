package main

import (
	"a2web/internal/mcu"
	"context"
	"errors"
	"io"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

const supervisor = "/tmp/status-arm"

func macReady() error {
	out, err := exec.Command(supervisor, "-check-idle").Output()
	if err != nil || strings.TrimSpace(string(out)) != "idle at time of inspection" {
		return errors.New("MPP busy")
	}
	out, err = exec.Command(supervisor).Output()
	status := string(out)
	if err != nil || strings.Contains(status, "owner pid=") || !strings.Contains(status, "w=1920 h=1080 ") || !strings.Contains(status, "supported=true") {
		return errors.New("HDMI unavailable or UART busy")
	}
	return nil
}

// Drain the complete finite trial even on browser cancellation: the supervisor
// must release MPP itself. Keep only the last independently decodable frame.
func macCapture() ([]byte, error) {
	if err := macReady(); err != nil {
		return nil, err
	}
	cmd := exec.Command(supervisor, "-exclusive-trial", "-timed", "-quality", "high")
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	var key []byte
	reader := server{source: "venc"}
	for i := 0; i < 100; i++ {
		if err = reader.readPicture(pipe); err != nil {
			break
		}
		if reader.f.key && i >= 50 {
			key = reader.f.au
		}
	}
	extra, drainErr := io.Copy(io.Discard, pipe)
	if cmd.Wait() != nil || err != nil || extra != 0 || drainErr != nil || len(key) == 0 || reader.f.id != 100 || reader.f.epoch != 1 {
		return nil, errors.New("invalid capture")
	}
	return key, macReady()
}

func macReport(fd int, seq uint16, p []byte, decoder *mcu.Decoder) bool {
	wireSeq, command, err := mcu.ReportMeta(p)
	if err != nil {
		return false
	}
	// The encoded report is authoritative. The caller-provided sequence is
	// retained for the existing sendPairs API but is not used to guess an ACK.
	seq = wireSeq
	n, err := syscall.Write(fd, p)
	if err != nil || n != len(p) {
		return false
	}
	var buf [256]byte
	for end := time.Now().Add(350 * time.Millisecond); time.Now().Before(end); {
		n, err = syscall.Read(fd, buf[:])
		if err != nil && err != syscall.EAGAIN && err != syscall.EINTR {
			return false
		}
		if n > 0 {
			for _, frame := range decoder.Feed(buf[:n]) {
				if mcu.IsACK(frame, seq, command) {
					return true
				}
			}
		}
		time.Sleep(3 * time.Millisecond)
	}
	return false
}

func macSend(ctx context.Context, action, domain string) (int, error) {
	var enc mcu.Encoder
	var pairs [][2][]byte
	var err error
	if domain != "" && (action == "url" || action == "short_url") {
		pairs, err = enc.DomainGesture(domain, action == "short_url")
	} else {
		pairs, err = enc.MacGesture(action)
	}
	if err != nil {
		return 0, err
	}
	return macWritePairs(ctx, pairs)
}

func macWritePairs(ctx context.Context, pairs [][2][]byte) (int, error) {
	if err := macReady(); err != nil {
		return 0, err
	}
	fd, err := syscall.Open("/dev/ttyAMA1", syscall.O_NOCTTY|syscall.O_RDWR|syscall.O_NONBLOCK, 0)
	if err != nil {
		return 0, err
	}
	defer syscall.Close(fd)
	if err = syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return 0, err
	}
	var stale [256]byte
	for i := 0; i < 4; i++ {
		if n, _ := syscall.Read(fd, stale[:]); n <= 0 {
			break
		}
	}
	decoder := &mcu.Decoder{}
	return sendPairs(ctx, pairs, func(seq uint16, p []byte) bool { return macReport(fd, seq, p, decoder) })
}

func macClick(ctx context.Context, x, y int) (int, error) {
	if x < 0 || y < 0 || x >= 1280 || y >= 720 {
		return 0, errors.New("click outside 1280x720 target")
	}
	const limit = 32767
	px, py := (x*limit+639)/1279, (y*limit+359)/719
	var enc mcu.Encoder
	frames, err := enc.Click(px, py, limit, limit)
	if err != nil {
		return 0, err
	}
	if err = macReady(); err != nil {
		return 0, err
	}
	fd, err := syscall.Open("/dev/ttyAMA1", syscall.O_NOCTTY|syscall.O_RDWR|syscall.O_NONBLOCK, 0)
	if err != nil {
		return 0, err
	}
	defer syscall.Close(fd)
	if err = syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return 0, err
	}
	var stale [256]byte
	for i := 0; i < 4; i++ {
		if n, _ := syscall.Read(fd, stale[:]); n <= 0 {
			break
		}
	}
	count := 0
	decoder := &mcu.Decoder{}
	for i, p := range frames {
		if err := ctx.Err(); err != nil {
			return count, err
		}
		if macReport(fd, uint16(i), p, decoder) {
			count++
		} else {
			return count, errors.New("missing MCU ACK")
		}
		time.Sleep(35 * time.Millisecond)
	}
	return count, nil
}

func macText(ctx context.Context, text string) (int, error) {
	var enc mcu.Encoder
	pairs, err := enc.TextGesture(text)
	if err != nil {
		return 0, err
	}
	return macWritePairs(ctx, pairs)
}

func macKey(ctx context.Context, name string) (int, error) {
	var enc mcu.Encoder
	var mod, usage byte
	switch name {
	case "enter":
		usage = 40
	case "escape":
		usage = 41
	case "backspace":
		usage = 42
	case "tab":
		usage = 43
	case "space":
		usage = 44
	case "right":
		usage = 0x4f
	case "left":
		usage = 0x50
	case "down":
		usage = 0x51
	case "up":
		usage = 0x52
	case "page_down":
		usage = 0x4e
	case "end":
		usage = 0x4d
	case "cmd_space":
		mod, usage = 8, 44
	case "cmd_l":
		mod, usage = 8, 15
	case "cmd_t":
		mod, usage = 8, 23
	case "wake":
		return macSend(ctx, "wake", "")
	default:
		return 0, errors.New("unsupported keyboard key")
	}
	pair := enc.KeyTap(mod, usage)
	return macWritePairs(ctx, [][2][]byte{pair})
}
