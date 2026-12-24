import base64, json, pathlib, subprocess, time, urllib.request, urllib.error
import launch

root = pathlib.Path(__file__).resolve().parent
fixture = root / 'fixture' / '4.au'
raw = fixture.read_bytes()
size = int.from_bytes(raw[:4], 'big')
au = raw[4:4+size]
provider = launch.config()
server = subprocess.Popen([
    'ssh','-T','-L','18311:127.0.0.1:8311','-p','44033','-o','StrictHostKeyChecking=no',
    'root@192.168.10.249','/tmp/a2d-arm','-provider-stdin','-source','venc','-review-only',
    '-listen','127.0.0.1:8311','-ttl','90s'
], stdin=subprocess.PIPE, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
try:
    server.stdin.write(json.dumps(provider,separators=(',',':')).encode()+b'\n')
    server.stdin.write(b'A2V1'+len(au).to_bytes(4,'big')+(0).to_bytes(4,'big')+(1_000_000).to_bytes(8,'big')+au)
    server.stdin.flush()
    time.sleep(1.2)
    if server.poll() is not None:
        raise RuntimeError(f'board process exited {server.returncode}')
    def req(path, body=None):
        data = None if body is None else json.dumps(body,separators=(',',':')).encode()
        headers = {'Host':'127.0.0.1:8311','Origin':'http://127.0.0.1:8311'}
        if data: headers['Content-Type']='application/json'
        r = urllib.request.Request('http://127.0.0.1:18311'+path, data=data, method='POST' if data else 'GET', headers=headers)
        try:
            with urllib.request.urlopen(r, timeout=50) as resp:
                return resp.status, resp.read(), dict(resp.headers)
        except urllib.error.HTTPError as e:
            return e.code, e.read(), dict(e.headers)
    st, caps_raw, _ = req('/api/caps')
    caps = json.loads(caps_raw)
    frame = int(caps['frame']); epoch = int(caps['epoch'])
    st2, lease_raw, _ = req('/api/lease', {'cloud':True,'multi':False,'frame':frame,'epoch':epoch})
    lease = lease_raw.decode()
    image = base64.b64encode((root/'fixture'/'0.jpg').read_bytes()).decode()
    st3, answer_raw, _ = req('/api/decide', {'task':'请只读描述这张合成测试图片中可见的数字。','image':'data:image/jpeg;base64,'+image,'lease':lease,'frame':frame,'left':0,'top':0})
    print(json.dumps({'caps_status':st,'source':caps.get('source'),'review':caps.get('review'),'frame':frame,'epoch':epoch,'lease_status':st2,'decide_status':st3,'answer':answer_raw.decode('utf-8','replace')[:2000]}, ensure_ascii=False))
finally:
    try: server.stdin.close()
    except Exception: pass
    try:
        server.terminate(); server.wait(timeout=5)
    except Exception:
        server.kill()

