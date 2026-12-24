"""Compare system trust with temporary CA bundle. No provider credential read."""
import ipaddress, os, pathlib, re, subprocess, sys, tomllib, urllib.parse
import certifi

root = pathlib.Path(__file__).resolve().parent
cfg = pathlib.Path(os.environ.get('CODEX_HOME') or pathlib.Path.home()/'.codex')/'config.toml'
data = tomllib.loads(cfg.read_text(encoding='utf-8-sig'))
url = urllib.parse.urlsplit(data['model_providers'][data['model_provider']]['base_url'])
if url.scheme != 'https' or not re.fullmatch(r'[a-z0-9.-]+', url.hostname or ''):
    raise ValueError('Expected a DNS name on HTTPS')
target = f'{url.hostname}:{url.port or 443}'
dest = 'root@'+str(ipaddress.IPv4Address(sys.argv[1]))
opts = ['-o','BatchMode=yes','-o','ConnectTimeout=6','-o','StrictHostKeyChecking=yes']
ssh = ['ssh',*opts,'-p','44033',dest]
remote = subprocess.check_output([*ssh,'mktemp -d /tmp/a2tls.XXXXXX'],timeout=12).decode().strip()
if not re.fullmatch(r'/tmp/a2tls\.[a-zA-Z0-9]{6}',remote): raise RuntimeError('Unexpected tmp path')
try:
    for file,name in [(root/'probe-arm','probe'),(certifi.where(),'ca.pem')]:
        subprocess.run(['scp','-O',*opts,'-P','44033',str(file),dest+':'+remote+'/'+name],check=True,timeout=30)
    for env in ['', 'SSL_CERT_FILE=./ca.pem ']:
        print('Temporary CA:' if env else 'System CA:',flush=True)
        result=subprocess.run([*ssh,f'cd {remote} && chmod 700 probe && {env}./probe {target}'],timeout=15)
    result.check_returncode()
finally:
    subprocess.run([*ssh,f'cd {remote} && rm -f probe ca.pem && rmdir {remote}'],check=True,timeout=12)
