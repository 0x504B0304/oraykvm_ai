// Replay a bounded synthetic fixture into a private test socket.
// This helper has no hardware, model, network listener or control interfaces.
package main

import (
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"time"
)

func main() {
	if err := replay(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func replay() error {
	count, fps, loops := 50, 10, 1
	input := os.Stdin
	stop := make(chan struct{})
	switch {
	case len(os.Args) == 1:
	case len(os.Args) == 2 && os.Args[1] == "--high":
		count, fps = 150, 30
	case len(os.Args) == 2 && os.Args[1] == "--review":
		file, err := os.Open("key4.a2v")
		if err != nil {
			return err
		}
		defer file.Close()
		input, loops = file, 11
		go func() { var b [1]byte; os.Stdin.Read(b[:]); close(stop) }()
	default:
		return fmt.Errorf("expected --high, --review or no arguments")
	}
	c, err := net.DialTimeout("unix", "video.sock", time.Second)
	if err != nil {
		return err
	}
	defer c.Close()
	start := time.Now()
	if err = c.SetWriteDeadline(start.Add(time.Duration(5*loops+2) * time.Second)); err != nil {
		return err
	}
	buf := make([]byte, 20+256*1024)
	pts := func(i int) uint64 { return 1<<32 + uint64(i)*1000000/uint64(fps) }
	for i := 0; i < count*loops; i++ {
		if i > 0 && i%count == 0 {
			if _, err = input.Seek(0, io.SeekStart); err != nil {
				return err
			}
		}
		if _, err = io.ReadFull(input, buf[:20]); err != nil {
			return err
		}
		n := binary.BigEndian.Uint32(buf[4:])
		if string(buf[:4]) != "A2V1" || n == 0 || n > 256*1024 || binary.BigEndian.Uint32(buf[8:]) != uint32(i%count) || binary.BigEndian.Uint64(buf[12:]) != pts(i%count) {
			return fmt.Errorf("invalid test packet %d", i)
		}
		if _, err = io.ReadFull(input, buf[20:20+n]); err != nil {
			return err
		}
		binary.BigEndian.PutUint32(buf[8:], uint32(i))
		binary.BigEndian.PutUint64(buf[12:], pts(i))
		select {
		case <-stop:
			return nil
		case <-time.After(time.Until(start.Add(time.Duration(i) * time.Second / time.Duration(fps)))):
		}
		if _, err = c.Write(buf[:20+n]); err != nil {
			return err
		}
	}
	time.Sleep(100 * time.Millisecond)
	return nil
}
