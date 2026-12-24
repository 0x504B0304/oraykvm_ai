//go:build linux && arm

package main

import (
	"fmt"
	"os"
	"strconv"
	"syscall"
	"unsafe"
)

func ioctl(fd int, cmd uintptr, p unsafe.Pointer) error {
	_, _, e := syscall.Syscall6(syscall.SYS_IOCTL, uintptr(fd), cmd, uintptr(p), 0, 0, 0)
	if e != 0 {
		return e
	}
	return nil
}

func main() {
	const usage = "usage: gpioctl regs|receiver|adv|read OR gpioctl set92|set94 <0|1>"
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	if os.Args[1] == "receiver" {
		fd, err := syscall.Open("/dev/gpioi2c", os.O_RDONLY, 0)
		if err != nil {
			panic(err)
		}
		defer syscall.Close(fd)
		// A2 GPIO I2C driver cmd 1: upper half = device and register.
		read := func(device, reg uint32) uint32 {
			v := device<<24 | reg<<16
			if err := ioctl(fd, 1, unsafe.Pointer(&v)); err != nil {
				panic(err)
			}
			fmt.Printf("%02x:%02x=%02x ", device, reg, v&255)
			return v & 255
		}
		for _, reg := range []uint32{0, 1, 2, 3, 5, 0xc, 0x6b, 0x6f} {
			read(0x98, reg)
		}
		tri, lock := read(0x98, 0x15), read(0x98, 0x6a)
		cp := read(0x98, 0xfd)
		fmt.Println()
		mute, hdmi := read(0x68, 4), read(0x68, 5)
		for _, reg := range []uint32{6, 7, 8, 9, 10, 11, 0x1b, 0x51, 0x52} {
			read(0x68, reg)
		}
		fmt.Println()
		if cp == 0x44 {
			for _, reg := range []uint32{0x3a, 0x3b, 0x3c, 0x3e, 0x73, 0x7b, 0xb1, 0xbf, 0xe0} {
				read(cp, reg)
			}
			state := read(cp, 0xff)
			// ADV7611 UG-180: status only, not a test of visible content.
			fmt.Printf("\nlocks=%t pixel_tristate=%t clock_tristate=%t AVMUTE=%t encrypted=%t free_run=%t\n",
				lock&0x53 == 0x53, tri&2 != 0, tri&4 != 0, mute&0x40 != 0, hdmi&0x40 != 0, state&0x10 != 0)
		}
		read(0x64, 0x74)
		fmt.Println()
		return
	}
	if os.Args[1] == "adv" {
		fd, err := syscall.Open("/dev/adv7611", os.O_RDWR, 0)
		if err != nil {
			panic(err)
		}
		defer syscall.Close(fd)
		var cable uint32
		if err := ioctl(fd, 0, unsafe.Pointer(&cable)); err != nil {
			panic(err)
		}
		var info [5]uint32
		if err := ioctl(fd, 1, unsafe.Pointer(&info[0])); err != nil {
			panic(err)
		}
		fmt.Printf("cable=%d info=%d,%d,%d,%d,%d\n", cable, info[0], info[1], info[2], info[3], info[4])
		return
	}
	if os.Args[1] == "regs" {
		fd, err := syscall.Open("/dev/mem", os.O_RDONLY|syscall.O_SYNC, 0)
		if err != nil {
			panic(err)
		}
		defer syscall.Close(fd)
		for i, page := range []uintptr{0x201D0000, 0x201E0000} {
			b, err := syscall.Mmap(fd, int64(page), 4096, syscall.PROT_READ, syscall.MAP_SHARED)
			if err != nil {
				panic(err)
			}
			data := *(*uint32)(unsafe.Pointer(&b[0x3fc]))
			dir := *(*uint32)(unsafe.Pointer(&b[0x400]))
			_ = syscall.Munmap(b)
			fmt.Printf("GPIO%d data=%#x dir=%#x\n", i+9, data, dir)
		}
		return
	}

	fd, err := syscall.Open("/dev/htxgpio", os.O_RDWR, 0)
	if err != nil {
		panic(err)
	}
	defer syscall.Close(fd)
	op := os.Args[1]
	if op == "read" {
		var v uint32
		if err := ioctl(fd, 4, unsafe.Pointer(&v)); err != nil {
			panic(err)
		}
		fmt.Printf("read=%d\n", v)
		return
	}
	if len(os.Args) != 3 || (op != "set92" && op != "set94") {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	v, err := strconv.ParseUint(os.Args[2], 10, 32)
	if err != nil || v > 1 {
		panic("value must be 0 or 1")
	}
	cmd := uintptr(3)
	if op == "set94" {
		cmd = 1
	}
	value := uint32(v)
	if err := ioctl(fd, cmd, unsafe.Pointer(&value)); err != nil {
		panic(err)
	}
	fmt.Printf("%s=%d\n", op, v)
}
