"""Ephemeral simulator smoke test. Never touches HID. Provider transfer is opt-in."""
import argparse, base64, datetime, hashlib, ipaddress, json, pathlib, re, secrets, shutil, subprocess, sys, tempfile, time
from cryptography import x509
from cryptography.hazmat.primitives import hashes, serialization as ser
from cryptography.hazmat.primitives.asymmetric import ec
from cryptography.x509.oid import NameOID
from check_ui import test

sys.stdout.reconfigure(encoding='utf-8')
args=argparse.ArgumentParser(description=__doc__)
args.add_argument('ip',type=ipaddress.IPv4Address)
mode=args.add_mutually_exclusive_group()
mode.add_argument('--allow-provider-in-board-ram',action='store_true',help='send active model credential to trusted board via SSH stdin; run three synthetic vision requests')
mode.add_argument('--replay',action='store_true',help='test 720p synthetic VENC socket and producer restart without credentials or hardware access')
mode.add_argument('--high-replay',action='store_true',help='test 150 moving synthetic frames at 1080p30 / 6 Mbps')
mode.add_argument('--c-replay',action='store_true',help='as --replay but use the SDK-free ARM C packer and live socket writer')
mode.add_argument('--review-stub',action='store_true',help='test review with synthetic 720p and an on-board loopback mock; no real credential or external API')
mode.add_argument('--agent-stub',action='store_true',help='synthetic VENC to local model stub, approval and dry HID receipt only')
options=args.parse_args()
options.review_stub = options.review_stub or options.agent_stub
options.replay = options.replay or options.high_replay
ip=str(options.ip)
cloud=options.allow_provider_in_board_ram
dest='root@'+ip
opts=['-o','BatchMode=yes','-o','ConnectTimeout=6','-o','StrictHostKeyChecking=yes']
ssh=['ssh','-T',*opts,'-p','44033',dest]
def run(cmd):
    return subprocess.check_output([*ssh,cmd],timeout=15,text=True,encoding='utf-8',errors='replace').strip()

def cert(directory):
    key=ec.generate_private_key(ec.SECP256R1())
    identity=x509.Name([x509.NameAttribute(NameOID.COMMON_NAME,'A2 volatile test')])
    now=datetime.datetime.now(datetime.timezone.utc)
    crt=(x509.CertificateBuilder().subject_name(identity).issuer_name(identity).public_key(key.public_key())
         .serial_number(x509.random_serial_number()).not_valid_before(now-datetime.timedelta(minutes=1))
         .not_valid_after(now+datetime.timedelta(minutes=10)).add_extension(x509.SubjectAlternativeName([x509.IPAddress(ipaddress.ip_address(ip)),x509.IPAddress(ipaddress.ip_address('127.0.0.1'))]),False)
         .sign(key,hashes.SHA256()))
    (directory/'test.pem').write_bytes(crt.public_bytes(ser.Encoding.PEM))
    (directory/'test.key').write_bytes(key.private_bytes(ser.Encoding.PEM,ser.PrivateFormat.PKCS8,ser.NoEncryption()))
    return base64.b64encode(hashlib.sha256(key.public_key().public_bytes(ser.Encoding.DER,ser.PublicFormat.SubjectPublicKeyInfo)).digest()).decode()

with tempfile.TemporaryDirectory() as tmp:
    directory=pathlib.Path(tmp);pin=cert(directory);code=secrets.token_urlsafe(24)
    uploads=[pathlib.Path(__file__).with_name('a2d-arm'),directory/'test.pem',directory/'test.key']
    payload=(code+'\n').encode()
    ttl=35
    provider=''
    if options.review_stub:
        import check_review
        uploads.extend([pathlib.Path(__file__).with_name('reviewstub-arm'),pathlib.Path(__file__).with_name('replay-arm'),check_review.fixture(directory,4)])
        payload+=json.dumps(dict(url='https://127.0.0.1:18444/responses',model='offline-test',key='synthetic-test')).encode()+b'\n'
        provider=' -provider-stdin '+('-rehearse' if options.agent_stub else '-review-only')
    if options.replay or options.c_replay:
        import check_replay
        uploads.append(pathlib.Path(__file__).with_name('mock-arm' if options.c_replay else 'replay-arm'))
        for n in ((4,) if options.high_replay else (4,5)):
            uploads.append(check_replay.fixture(directory,n,options.c_replay,options.high_replay))
    if cloud:
        import certifi, launch
        shutil.copyfile(certifi.where(),directory/'ca.pem')
        uploads.append(directory/'ca.pem')
        payload+=json.dumps(launch.config()).encode()
        ttl=165
        provider=' -provider-stdin'
    remote=run('mktemp -d /tmp/a2web.XXXXXX').splitlines()[-1]
    if not re.fullmatch(r'/tmp/a2web\.[a-zA-Z0-9]{6}',remote):raise RuntimeError('Unexpected tmp path')
    print('ephemeral test:',remote,flush=True)
    service=stub=None
    try:
        subprocess.run(['scp','-O',*opts,'-P','44033',*map(str,uploads),dest+':'+remote+'/'],check=True,timeout=50)
        ca='test.pem' if options.review_stub else 'ca.pem'
        cmd=f'cd {remote} && ulimit -c 0 && chmod 700 a2d-arm && read -r A2_PAIR && export A2_PAIR SSL_CERT_FILE={remote}/{ca} && exec ./a2d-arm -listen {ip}:18443 -cert test.pem -tls-key test.key -ttl {ttl}s{provider}'
        if options.replay or options.c_replay or options.review_stub:cmd+=f' -source venc -media-socket {remote}/video.sock'
        if options.review_stub:
            stub=subprocess.Popen([*ssh,f'cd {remote} && chmod 700 reviewstub-arm && exec ./reviewstub-arm'],stdin=subprocess.DEVNULL)
        service=subprocess.Popen([*ssh,cmd],stdin=subprocess.PIPE,stdout=subprocess.PIPE)
        service.stdin.write(payload);service.stdin.close()
        time.sleep(2)
        if service.poll() is not None:raise RuntimeError('Service failed to start')
        origin='https://'+ip+':18443'
        if options.review_stub:
            if stub.poll() is not None:raise RuntimeError('Review stub failed to start')
            check_review.board(origin,code,pin,ssh,remote,rehearse=options.agent_stub)
        elif options.replay or options.c_replay:check_replay.check(origin,code,pin,ssh,remote,options.c_replay,options.high_replay)
        else:test(origin,code=code,pin=pin,sequence=cloud)
        print(run('free').splitlines()[-3:])
    finally:
        if service is not None:service.wait(timeout=ttl+7)
        if stub is not None:stub.wait(timeout=37)
        run(f'cd {remote} && rm -f test.pem test.key a2d-arm ca.pem replay-arm mock-arm reviewstub-arm key4.a2v key5.a2v key4.au key5.au video.sock && rmdir {remote}')
        print('temporary files removed')
