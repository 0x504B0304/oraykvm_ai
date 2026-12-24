"""Local-only B030 stream verifier. No recording, upload, capture or HID access."""
import argparse
import os
from pathlib import Path
import struct
import subprocess
import sys

import av

ROOT = Path(__file__).resolve().parent
HEADER = struct.Struct('>4sIIQ')
PROFILES = {'eco': (1280,720,10), 'balanced': (1920,1080,15), 'high': (1920,1080,30)}


def require(ok, msg):
    if not ok:
        raise ValueError(msg)


def verify(data, synthetic=False, quality='eco'):
    w,h,target = (960,540,10) if synthetic else PROFILES[quality]
    expected = w,h
    lo,hi = 255,0
    codec = av.CodecContext.create('h264', 'r')
    codec.thread_count = 1
    pos = keyframes = changes = 0
    first = last = previous = None
    raw = bytearray()
    for i in range(100):
        require(len(data)-pos >= HEADER.size, f'missing header {i}')
        magic, size, seq, pts = HEADER.unpack_from(data, pos)
        pos += HEADER.size
        require(magic == b'A2V1' and 0 < size <= 2 << 20 and pos+size <= len(data), f'bad header {i}')
        if i:
            require(seq == (number+1) & 0xffffffff and pts > last, f'discontinuity {i}')
        else:
            first = pts
        if synthetic:
            require(seq == i and pts == 2**32+i*100000, 'ARM endian or PTS truncation')
        number, last = seq, pts
        payload = data[pos:pos+size]
        pos += size
        if synthetic:
            raw.extend(struct.pack('>I', size)+payload)
        packet = av.Packet(payload)
        packet.pts = packet.dts = pts
        decoded = codec.decode(packet)
        require(len(decoded) == 1, f'expected one low-latency frame at {i}')
        frame = decoded[0]
        require(frame.pts == pts and not frame.is_corrupt, f'bad decoded frame {i}')
        require((frame.width,frame.height) == expected, 'wrong resolution')
        require(i or frame.key_frame, 'missing initial key frame')
        keyframes += int(frame.key_frame)
        thumb = frame.reformat(width=160,height=90,format='gray')
        plane = thumb.planes[0]
        pixels = bytes(plane)
        compact = b''.join(pixels[y*plane.line_size:y*plane.line_size+160] for y in range(90))
        lo,hi = min(lo,min(compact)),max(hi,max(compact))
        if previous and sum(abs(a-b)>20 for a,b in zip(previous,compact)) >= 40:
            changes += 1
        previous = compact
    require(pos == len(data) and not codec.decode(None), 'trailing video data')
    fps = 99e6/(last-first)
    print(f'100 decoded {expected}, {fps:.2f} fps, {(pos-100*HEADER.size)*8*fps/100000:.1f} kbps, gray={lo}..{hi}, keys={keyframes}, changes={changes}',flush=True)
    require(abs(fps-target) < target*.08, 'unexpected encoded cadence')
    require(changes >= 2, 'insufficient motion; use a moving test pattern')
    print(f'PASS 100 frames; {expected}; keyframes={keyframes}, changes={changes}, PTS span={last-first}')
    return raw


def mock(build):
    base = ['wsl','-e'] if os.name == 'nt' else []
    cmd = base + [build+'/emulator/usr/bin/qemu-arm','-L',build+'/qemu-root',build+'/mock-arm']
    source = b''.join((ROOT/'fixture'/f'{i}.au').read_bytes() for i in range(10))
    def run(*flags):
        p = subprocess.run(cmd+list(flags),input=source,capture_output=True,timeout=20)
        if p.returncode:
            raise RuntimeError((p.returncode,p.stderr[-500:]))
        return p.stdout
    require(run()==source,'legacy framing changed')
    data = run('--timed')
    require(verify(data,True)==source,'pack offsets changed bytes')
    for broken in [data[:-1], data+b'x', b'FAIL'+data[4:]]:
        try:
            verify(broken,True)
        except ValueError:
            continue
        raise RuntimeError('invalid trial accepted')
    print('PASS ARM mock: 9 injected faults, releases, pack offsets, legacy and A2V1, negative cases')
    lifecycle = subprocess.run(cmd[:-1]+[build+'/lifecycle-arm'], capture_output=True, timeout=12)
    if lifecycle.returncode or b'PASS ARM lifecycle:' not in lifecycle.stdout:
        raise RuntimeError((lifecycle.returncode,lifecycle.stderr[-800:]))
    print(lifecycle.stdout.decode().strip())


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--quality',choices=PROFILES,default='eco')
    parser.add_argument('--mock',metavar='WSL_BUILD_DIR',help='use ARM QEMU and synthetic pictures')
    args = parser.parse_args()
    if args.mock:
        mock(args.mock.rstrip('/'))
    else:
        data = sys.stdin.buffer.read((32 << 20)+1)
        require(len(data) <= 32 << 20,'trial exceeds 32 MiB')
        verify(data,quality=args.quality)
