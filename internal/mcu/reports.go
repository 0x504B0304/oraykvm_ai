// Package mcu encodes finite HID gestures. It has no serial or network access.
package mcu

import (
	"encoding/binary"
	"errors"
	"regexp"
)

// Frame is one decoded MCU UART frame. The length field on the wire is
// 6+len(Payload): sequence (2), checksum (2), command (1), and payload,
// plus the length field itself (2) in the protocol's historical accounting.
type Frame struct {
	Sequence uint16
	Command  byte
	Checksum uint16
	Payload  []byte
}

func (f Frame) checksum() uint16 {
	sum := uint16(f.Command) + 0xbb
	for _, v := range f.Payload {
		sum += uint16(v)
	}
	return sum
}

// Decoder incrementally decodes the escaped AA...BB stream emitted by the
// MCU. It deliberately retains a partial frame between reads because a UART
// read is not a packet boundary.
type Decoder struct {
	inFrame bool
	escaped bool
	body    []byte
}

func (d *Decoder) reset() {
	d.inFrame = false
	d.escaped = false
	d.body = d.body[:0]
}

func (d *Decoder) start() {
	d.inFrame = true
	d.escaped = false
	d.body = d.body[:0]
}

// Feed appends bytes and returns every complete, checksum-valid frame found.
// Invalid frames are discarded and the decoder resynchronizes at the next AA.
func (d *Decoder) Feed(data []byte) []Frame {
	var out []Frame
	for _, raw := range data {
		if !d.inFrame {
			if raw == 0xaa {
				d.start()
			}
			continue
		}
		if d.escaped {
			d.escaped = false
			switch raw {
			case 1:
				d.body = append(d.body, 0xcc)
			case 2:
				d.body = append(d.body, 0xaa)
			default:
				d.reset()
			}
			continue
		}
		if raw == 0xcc {
			d.escaped = true
			continue
		}
		if raw == 0xaa {
			// The firmware restarts collection on an unescaped AA.
			d.start()
			continue
		}
		if raw == 0xbb {
			if f, ok := decodeBody(d.body); ok {
				out = append(out, f)
			}
			d.reset()
			continue
		}
		d.body = append(d.body, raw)
		if len(d.body) >= 2 {
			want := int(binary.LittleEndian.Uint16(d.body[:2])) + 1
			if want < 7 || len(d.body) > want {
				d.reset()
			}
		}
	}
	return out
}

func decodeBody(body []byte) (Frame, bool) {
	if len(body) < 7 || int(binary.LittleEndian.Uint16(body[:2]))+1 != len(body) {
		return Frame{}, false
	}
	f := Frame{
		Sequence: binary.LittleEndian.Uint16(body[2:]),
		Checksum: binary.LittleEndian.Uint16(body[4:]),
		Command:  body[6],
		Payload:  append([]byte(nil), body[7:]...),
	}
	return f, f.Checksum == f.checksum()
}

// Decode parses exactly one complete wire frame.
func Decode(packet []byte) (Frame, error) {
	var d Decoder
	frames := d.Feed(packet)
	if len(frames) != 1 || d.inFrame {
		return Frame{}, errors.New("incomplete or multiple MCU frames")
	}
	return frames[0], nil
}

// ReportMeta extracts the sequence and command from an encoded report.
func ReportMeta(packet []byte) (uint16, byte, error) {
	f, err := Decode(packet)
	if err != nil {
		return 0, 0, err
	}
	return f.Sequence, f.Command, nil
}

// ACK reports carry one status byte (zero on success). This is distinct from
// a keyboard input report, whose outgoing payload is seven HID bytes.
func IsACK(f Frame, seq uint16, command byte) bool {
	return f.Sequence == seq && f.Command == command && len(f.Payload) == 1 && f.Payload[0] == 0
}

type Encoder struct{ Sequence uint16 }

func (e *Encoder) report(command byte, payload []byte) []byte {
	var b [15]byte
	binary.LittleEndian.PutUint16(b[:], uint16(6+len(payload)))
	binary.LittleEndian.PutUint16(b[2:], e.Sequence)
	e.Sequence++
	sum := uint16(command) + 0xbb
	for _, v := range payload {
		sum += uint16(v)
	}
	binary.LittleEndian.PutUint16(b[4:], sum)
	b[6] = command
	copy(b[7:], payload)
	out := []byte{0xaa}
	for _, v := range b[:7+len(payload)] {
		switch v {
		case 0xaa:
			out = append(out, 0xcc, 2)
		case 0xcc:
			out = append(out, 0xcc, 1)
		default:
			out = append(out, v)
		}
	}
	return append(out, 0xbb)
}

// Click takes already calibrated MCU coordinates, never browser pixels.
func (e *Encoder) Click(x, y, maxX, maxY int) ([3][]byte, error) {
	if maxX < 1 || maxX > 32767 || maxY < 1 || maxY > 32767 || x < 0 || x > maxX || y < 0 || y > maxY {
		return [3][]byte{}, errors.New("outside calibrated range")
	}
	var p [8]byte
	binary.LittleEndian.PutUint16(p[:], uint16(x))
	binary.LittleEndian.PutUint16(p[2:], uint16(y))
	move := e.report(2, p[:])
	p[4] = 1
	down := e.report(2, p[:])
	p[4] = 0
	return [3][]byte{move, down, e.report(2, p[:])}, nil
}

// ShiftTap builds the two reports observed on the A2. A caller must always
// release, even if the first acknowledgement is missing. No I/O here.
func (e *Encoder) ShiftTap() [2][]byte {
	return e.tap(2, 0)
}

// KeyTap emits one bounded keyboard press/release pair. Callers should expose
// this through a closed vocabulary rather than accepting arbitrary HID usages
// from the network.
func (e *Encoder) KeyTap(mod, usage byte) [2][]byte {
	return e.tap(mod, usage)
}

// TextGesture compiles short US-layout text into key reports. It is intended
// for the explicit manual console, not for model-generated input.
func (e *Encoder) TextGesture(text string) ([][2][]byte, error) {
	if len(text) == 0 || len(text) > 120 {
		return nil, errors.New("text length outside console limit")
	}
	return e.appendText(nil, text)
}

func (e *Encoder) tap(mod, usage byte) [2][]byte {
	return [2][]byte{e.report(3, []byte{mod, usage, 0, 0, 0, 0, 0}), e.report(3, make([]byte, 7))}
}

// MacGesture compiles a closed vocabulary, never text or keycodes from the network.
func (e *Encoder) MacGesture(name string) ([][2][]byte, error) {
	var text string
	var pairs [][2][]byte
	switch name {
	case "wake":
		return [][2][]byte{e.ShiftTap()}, nil
	case "spotlight":
		return [][2][]byte{e.tap(8, 44)}, nil
	case "apps":
		return [][2][]byte{e.tap(8, 30)}, nil
	case "newtab":
		return [][2][]byte{e.tap(8, 23)}, nil
	case "page_down":
		return [][2][]byte{e.tap(0, 0x4e)}, nil
	case "page_end":
		return [][2][]byte{e.tap(0, 0x4d)}, nil
	case "address", "inspect":
		return [][2][]byte{e.tap(8, 15)}, nil
	case "launch", "launch_safari", "navigate":
		return [][2][]byte{e.tap(0, 40)}, nil
	case "safari":
		pairs = append(pairs, e.tap(8, 4))
		text = "safari"
	case "search", "refine":
		if name == "refine" {
			pairs = append(pairs, e.tap(8, 4))
		}
		text = "google chrome"
	case "url":
		text = "https://example.com"
	case "short_url":
		pairs = append(pairs, e.tap(8, 15))
		text = "example.com"
	default:
		return nil, errors.New("unsupported gesture")
	}
	return e.appendText(pairs, text)
}

var webDomain = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z]{2,}$`)

func ValidDomain(host string) bool {
	return len(host) <= 40 && webDomain.MatchString(host)
}

// Only the target bound at start, never a URL supplied by the model. No Return.
func (e *Encoder) DomainGesture(host string, short bool) ([][2][]byte, error) {
	if !ValidDomain(host) {
		return nil, errors.New("invalid target domain")
	}
	if short {
		return e.appendText([][2][]byte{e.tap(8, 15)}, host)
	}
	return e.appendText(nil, "https://"+host)
}

func (e *Encoder) appendText(pairs [][2][]byte, text string) ([][2][]byte, error) {
	for i := 0; i < len(text); i++ {
		var pair [2][]byte
		switch text[i] {
		case ' ':
			pair = e.tap(0, 44)
		case ':':
			pair = e.tap(2, 51)
		case '/':
			pair = e.tap(0, 56)
		case '.':
			pair = e.tap(0, 55)
		case '-':
			pair = e.tap(0, 45)
		case '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
			pair = e.tap(0, 30+(text[i]-'0'+9)%10)
		default:
			var err error
			pair, err = e.Letter(text[i])
			if err != nil {
				return nil, err
			}
		}
		pairs = append(pairs, pair)
	}
	return pairs, nil
}

// KeyboardACK accepts the observed command-only command-3 reply. This is not
// proof of USB delivery or wake; it only proves that the MCU accepted the
// report and emitted its protocol acknowledgement.
func KeyboardACK(seq uint16, packet []byte) bool {
	f, err := Decode(packet)
	return err == nil && IsACK(f, seq, 3)
}

// MouseACK is the command-2 counterpart to KeyboardACK.
func MouseACK(seq uint16, packet []byte) bool {
	f, err := Decode(packet)
	return err == nil && IsACK(f, seq, 2)
}

// Letter is limited to the US-layout calibration alphabet. Always emit key-up.
func (e *Encoder) Letter(c byte) ([2][]byte, error) {
	var p [7]byte
	if c >= 'A' && c <= 'Z' {
		p[0] = 2
		c += 'a' - 'A'
	}
	if c < 'a' || c > 'z' {
		return [2][]byte{}, errors.New("not a test letter")
	}
	p[1] = c - 'a' + 4
	return [2][]byte{e.report(3, p[:]), e.report(3, make([]byte, 7))}, nil
}
