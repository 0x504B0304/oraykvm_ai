"""Launch a bounded A2 Wi-Fi console, without a resident SSH connection or boot changes."""
import argparse
import base64
import datetime as dt
import hashlib
import http.client
import ipaddress
import json
from pathlib import Path
import re
import secrets
import ssl
import subprocess
import sys

from cryptography import x509
from cryptography.hazmat.primitives import hashes, serialization as ser
from cryptography.hazmat.primitives.asymmetric import ec
from cryptography.x509.oid import NameOID

ROOT = Path(__file__).resolve().parent
OPT = ['-o', 'BatchMode=yes', '-o', 'ConnectTimeout=6', '-o', 'StrictHostKeyChecking=yes']
NETWORKS = tuple(map(ipaddress.ip_network, ('10.0.0.0/8', '172.16.0.0/12', '192.168.0.0/16')))


def identity(ip, seconds):
    key = ec.generate_private_key(ec.SECP256R1())
    subject = x509.Name([x509.NameAttribute(NameOID.COMMON_NAME, 'A2 temporary session')])
    now = dt.datetime.now(dt.timezone.utc)
    cert = (x509.CertificateBuilder().subject_name(subject).issuer_name(subject)
            .public_key(key.public_key()).serial_number(x509.random_serial_number())
            .not_valid_before(now-dt.timedelta(minutes=2))
            .not_valid_after(now+dt.timedelta(seconds=seconds+180))
            .add_extension(x509.SubjectAlternativeName([x509.IPAddress(ip)]), False)
            .sign(key, hashes.SHA256()))
    pub = key.public_key().public_bytes(ser.Encoding.DER, ser.PublicFormat.SubjectPublicKeyInfo)
    return (cert.public_bytes(ser.Encoding.PEM).decode(),
            key.private_bytes(ser.Encoding.PEM, ser.PrivateFormat.PKCS8, ser.NoEncryption()).decode(),
            base64.b64encode(hashlib.sha256(pub).digest()).decode())


def directory(name):
    if not re.fullmatch(r'/tmp/a2session\.[a-zA-Z0-9]{6}', name):
        raise ValueError('Unexpected session path')
    return name


class Board:
    def __init__(self, ip):
        self.ip = ipaddress.IPv4Address(ip)
        if not any(self.ip in network for network in NETWORKS):
            raise ValueError('Expected an RFC1918 management IP')
        self.dest = 'root@'+str(self.ip)
        self.ssh = ['ssh', '-T', *OPT, '-p', '44033', self.dest]
        self.origin = f'https://{self.ip}:18443'

    def run(self, cmd, data=b''):
        p = subprocess.run([*self.ssh, cmd], input=data, capture_output=True, timeout=18)
        if p.returncode:
            # Never interpolate the stdin bundle into diagnostics.
            detail = p.stderr.decode(errors='replace').strip().splitlines()
            raise RuntimeError(f'Board command failed ({p.returncode}): '+(detail[-1][:160] if detail else 'no message'))
        return p.stdout.decode().strip()

    def upload(self, path, dest):
        subprocess.run(['scp', '-O', *OPT, '-P', '44033', str(path), self.dest+':'+dest],
                       check=True, timeout=50, capture_output=True)

    def stop(self, remote):
        self.run(f'cd {directory(remote)} && ./a2d-arm session-stop')

    def start(self, source, seconds, *, allow_provider=False, single_review=False, rehearse=False, mac_trial=False, resume_safari=False, verify_page=False, browser_tasks=False):
        if source not in ('simulator', 'venc') or not 20 <= seconds <= 3600:
            raise ValueError('Expected simulator or venc and 20–3600 seconds')
        code = secrets.token_urlsafe(24)
        pem, key, pin = identity(self.ip, seconds)
        spec = dict(ip=str(self.ip), seconds=seconds, source=source, pair=code, cert=pem, key=key)
        if browser_tasks:
            if resume_safari or verify_page:
                raise ValueError('Browser tasks must start with an empty history')
            mac_trial = True
            spec['browserTasks'] = True
        if mac_trial:
            if source!='venc' or not allow_provider or single_review or rehearse or (seconds>360 and not browser_tasks):
                raise ValueError('Mac trial needs a dedicated VENC session and provider')
            spec['macTrial']=True
            spec['resumeSafari']=resume_safari
            spec['verifyPage']=verify_page
        if rehearse:
            if source != 'venc':
                raise ValueError('Rehearsal requires VENC')
            spec['rehearse'] = True
        if single_review:
            if not allow_provider or source!='venc':
                raise ValueError('Single review requires explicit VENC provider opt-in')
            spec['singleReview']=True
        if allow_provider:
            import certifi, launch
            spec.update(provider=launch.config(), review=source == 'venc' and not (rehearse or mac_trial))
        data = json.dumps(spec).encode()
        if len(data) > 32768:
            raise ValueError('Oversized configuration')
        binary = ROOT/'a2d-arm'
        if not binary.is_file():
            raise RuntimeError('Build a2d-arm first')
        remote = directory(self.run('umask 077 && mktemp -d /tmp/a2session.XXXXXX'))
        try:
            self.upload(binary, remote+'/a2d-arm')
            if allow_provider:
                self.upload(certifi.where(), remote+'/ca.pem')
            result = self.run(f'cd {remote} && ulimit -c 0 && chmod 700 a2d-arm && exec ./a2d-arm session-start', data)
            if result != 'READY':
                raise RuntimeError('No readiness acknowledgement')
            # SSH has returned. Trust exactly this certificate for this check,
            # require IP SAN validation and never submit the pairing secret here.
            ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
            ctx.load_verify_locations(cadata=pem)
            conn = http.client.HTTPSConnection(str(self.ip), 18443, context=ctx, timeout=5)
            try:
                conn.request('GET', '/api/caps')
                if conn.getresponse().status != 401:
                    raise RuntimeError('Unpaired API was not denied')
            finally:
                conn.close()
        except BaseException:
            print(f'Startup failed, checking {remote}', file=sys.stderr)
            # A lost READY response may still have a live worker. Ask only that
            # worker to stop; never remove files beneath an active listener.
            self.run(f'if cd {remote}; then if test -S stop.sock; then ./a2d-arm session-stop; '
                     f'else rm -f a2d-arm ca.pem && rmdir {remote}; fi; fi')
            raise
        return remote, code, pin


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('ip', type=ipaddress.IPv4Address)
    commands = parser.add_subparsers(dest='command', required=True)
    start = commands.add_parser('start')
    start.add_argument('--source', choices=['simulator','venc'], default='simulator')
    start.add_argument('--seconds', type=int, default=600)
    start.add_argument('--allow-provider-in-board-ram', action='store_true',
                       help='send the local provider key to the trusted board via SSH stdin; VENC defaults to review-only')
    start.add_argument('--rehearse', action='store_true',help='VENC: manual click rehearsal, no HID; optional provider limited to one image')
    start.add_argument('--browser', action='store_true', help='open an isolated Edge window pinned to the session key')
    start.add_argument('--real-mac-agent', action='store_true', help='VENC + provider only: enable real browser tasks and keyboard input')
    stop = commands.add_parser('stop')
    stop.add_argument('directory', type=directory)
    args = parser.parse_args()
    board = Board(args.ip)
    if args.command == 'stop':
        board.stop(args.directory)
        print('Stopped and removed session')
        return
    if not sys.stdout.isatty():
        parser.error('Use an interactive terminal to display the temporary pairing code')
    remote, code, pin = board.start(args.source, args.seconds, allow_provider=args.allow_provider_in_board_ram, rehearse=args.rehearse, browser_tasks=args.real_mac_agent)
    print(f'{board.origin}  {args.source}  TTL {args.seconds}s\nSPKI SHA256: {pin}')
    if args.real_mac_agent:
        print('Real Mac Agent: browser tasks enabled; no external producer required')
    elif args.source == 'venc':
        print(f'Waiting for external producer: {remote}/video.sock')
    print(f'Stop early: python -B deploy.py {board.ip} stop {remote}')
    print('Temporary pairing code:', code, flush=True)
    if args.browser:
        from playwright.sync_api import sync_playwright
        with sync_playwright() as pw:
            browser = pw.chromium.launch(channel='msedge', headless=False,
                        args=['--ignore-certificate-errors-spki-list='+pin])
            page = browser.new_page()
            page.goto(board.origin)
            page.wait_for_event('close', timeout=0)


if __name__ == '__main__':
    main()
