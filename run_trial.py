"""One exclusive trial via strict SSH. Decode in memory; no files or cloud."""
import argparse
import subprocess

from check_frames import verify, PROFILES
from deploy import Board


def trial(board, quality='eco'):
    if quality not in PROFILES:
        raise ValueError('invalid preset')
    def idle():
        status = board.run('/tmp/status-arm -check-idle')
        if status != 'idle at time of inspection':
            raise RuntimeError(status)
    idle()
    status = board.run('/tmp/status-arm')
    print(status, flush=True)
    if 'supported=true' not in status:
        raise RuntimeError('No supported input')
    try:
        proc = subprocess.run([*board.ssh, '/tmp/status-arm -exclusive-trial -timed -quality '+quality],
                              input=b'', capture_output=True, timeout=34)
        print('exit', proc.returncode, 'bytes', len(proc.stdout),
              proc.stderr[-480:].decode(errors='replace'), flush=True)
        proc.check_returncode()
        print([line for line in proc.stderr.decode(errors='replace').splitlines() if line.startswith(('VENC ', 'VI '))])
        verify(proc.stdout,quality=quality)
    finally:
        idle()
        print('MPP idle after trial')


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('ip')
    parser.add_argument('--quality',choices=PROFILES,default='eco')
    args = parser.parse_args()
    trial(Board(args.ip),args.quality)
