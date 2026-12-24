package mcu

import (
	"bytes"
	"encoding/hex"
	"testing"
)

func TestObservedShiftTap(t *testing.T) {
	var e Encoder
	frames := e.ShiftTap()
	for i, vector := range [][2]string{
		{"aa0d000000c0000302000000000000bb", "aa07000000be000300bb"},
		{"aa0d000100be000300000000000000bb", "aa07000100be000300bb"},
	} {
		ack, err := hex.DecodeString(vector[1])
		if err != nil || hex.EncodeToString(frames[i]) != vector[0] || !KeyboardACK(uint16(i), ack) || KeyboardACK(uint16(1-i), ack) {
			t.Fatalf("bad report/ack pair %d", i)
		}
		for j := range ack {
			bad := bytes.Clone(ack)
			bad[j] ^= 1
			if KeyboardACK(uint16(i), bad) || KeyboardACK(uint16(i), ack[:j]) {
				t.Fatalf("corruption at %d accepted", j)
			}
		}
	}
	if e.Sequence != 2 {
		t.Fatal("unexpected sequence")
	}
}

// Golden vectors from sunlogin_kvm_protocol.McuFrame and MouseReport.
func TestGesture(t *testing.T) {
	e := Encoder{65535}
	if _, err := e.Click(0, 0, 0, 0); err == nil || e.Sequence != 65535 {
		t.Fatal("missing calibration accepted")
	}
	m, err := e.Click(170, 460, 1279, 719)
	if err != nil || e.Sequence != 2 {
		t.Fatal("wraparound")
	}
	for i, s := range []string{"aa0e00ffff340202cc0200cc010100000000bb", "aa0e000000350202cc0200cc010101000000bb", "aa0e000100340202cc0200cc010100000000bb"} {
		if hex.EncodeToString(m[i]) != s {
			t.Fatal(i)
		}
	}
	e.Sequence = 0
	k, err := e.Letter('A')
	if err != nil || hex.EncodeToString(k[0]) != "aa0d000000c4000302040000000000bb" || hex.EncodeToString(k[1]) != "aa0d000100be000300000000000000bb" {
		t.Fatal("keyboard")
	}
	if _, err = e.Letter('\n'); err == nil {
		t.Fatal("unexpected key")
	}
}

func TestDecoderFramingAndAck(t *testing.T) {
	ack := []byte{0xaa, 0x07, 0x00, 0x34, 0x12, 0xbd, 0x00, 0x02, 0x00, 0xbb}
	var d Decoder
	if got := d.Feed(ack[:3]); len(got) != 0 {
		t.Fatal("partial frame completed early")
	}
	if got := d.Feed(append(append([]byte{}, ack[3:8]...), ack[8:]...)); len(got) != 1 || !IsACK(got[0], 0x1234, 2) {
		t.Fatalf("ack decode: %#v", got)
	}

	var e Encoder
	packet := e.report(3, []byte{0xaa, 0xcc})
	decoded, err := Decode(packet)
	if err != nil || decoded.Command != 3 || hex.EncodeToString(decoded.Payload) != "aacc" {
		t.Fatalf("escaped payload decode: %v %#v", err, decoded)
	}
	bad := bytes.Clone(ack)
	bad[len(bad)-2] ^= 1
	if len(d.Feed(bad)) != 0 {
		t.Fatal("bad checksum accepted")
	}
}
