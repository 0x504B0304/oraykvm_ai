"""Verify ARM loader and HDMI status, optionally run SDK-free tests; never start capture."""
import argparse, ipaddress, pathlib, re, subprocess

root = pathlib.Path(__file__).resolve().parent
parser=argparse.ArgumentParser(description=__doc__)
parser.add_argument('ip',type=ipaddress.IPv4Address)
parser.add_argument('--mock',action='store_true',help='also run SDK-free lifecycle and supervisor tests in tmpfs')
options=parser.parse_args()
dest = 'root@'+str(options.ip)
bins=['capture-arm','status-arm']
if options.mock:bins+=['lifecycle-arm','status-arm.test']
opts = ['-o','BatchMode=yes','-o','ConnectTimeout=6','-o','StrictHostKeyChecking=yes']
ssh = ['ssh',*opts,'-p','44033',dest]
remote = subprocess.check_output([*ssh,'mktemp -d /tmp/a2cap.XXXXXX'],timeout=12).decode().strip()
if not re.fullmatch(r'/tmp/a2cap\.[a-zA-Z0-9]{6}',remote): raise RuntimeError('Unexpected tmp path')
try:
    subprocess.run(['scp','-O',*opts,'-P','44033',*[str(root/name) for name in bins],dest+':'+remote+'/'],check=True,timeout=30)
    if options.mock:
        test=subprocess.run([*ssh,f'cd {remote} && chmod 700 lifecycle-arm status-arm.test && ./lifecycle-arm && TMPDIR={remote} A2_TEST_GATE=1 ./status-arm.test -test.timeout=14s'],capture_output=True,timeout=18)
        if test.returncode:raise RuntimeError((test.returncode,test.stdout[-500:],test.stderr[-500:]))
        print(test.stdout.decode().strip(),flush=True)
    subprocess.run([*ssh,f'cd {remote} && chmod 700 capture-arm status-arm && ./capture-arm --check && ./status-arm --check-idle && ./status-arm && head -n 5 /proc/umap/sys'],check=True,timeout=15)
finally:
    subprocess.run([*ssh,f'cd {remote} && rm -f {" ".join(bins)} && rmdir {remote}'],check=True,timeout=12)
    print('temporary files removed')
