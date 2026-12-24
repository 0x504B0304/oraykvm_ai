"""Pass only the active Responses provider to a local server over stdin."""
import json, os, pathlib, struct, subprocess, sys, time, tomllib, urllib.parse


def config():
    path = pathlib.Path(os.environ.get('CODEX_HOME') or pathlib.Path.home()/'.codex')/'config.toml'
    data = tomllib.loads(path.read_text(encoding='utf-8-sig'))
    p = data['model_providers'][data['model_provider']]
    url = urllib.parse.urlsplit(p['base_url'])
    if p['wire_api'] != 'responses' or url.scheme != 'https' or not url.hostname or url.username or url.query or url.fragment:
        raise ValueError('Expected HTTPS Responses provider')
    key = p.get('experimental_bearer_token') or os.environ.get(p.get('env_key','OPENAI_API_KEY'))
    if not key:
        raise ValueError('Missing provider credential')
    return dict(url=p['base_url'].rstrip('/')+'/responses',model=data['model'],key=key)


def demo_review(binary):
    # Only embedded test video, fixed loopback address and a bounded lifespan.
    raw = binary.with_name('fixture').joinpath('4.au').read_bytes()
    frames = []
    offset = 0
    while offset < len(raw):
        size, = struct.unpack_from('>I', raw, offset)
        offset += 4
        frames.append(raw[offset:offset+size])
        offset += size
    if not frames or offset != len(raw):
        raise ValueError('Invalid test video')
    header = json.dumps(config()).encode()+b'\n'
    with subprocess.Popen([str(binary), '-provider-stdin', '-source', 'venc', '-review-only',
                           '-listen', '127.0.0.1:8317', '-ttl', '1h'], stdin=subprocess.PIPE) as server:
        try:
            server.stdin.write(header)
            i = 0
            while server.poll() is None:
                frame = frames[i % len(frames)]
                server.stdin.write(struct.pack('>4sIIQ', b'A2V1', len(frame), i, i*100000)+frame)
                server.stdin.flush()
                i += 1
                time.sleep(.1)
        except KeyboardInterrupt:
            server.terminate()
        except BrokenPipeError:
            pass
        return server.wait(timeout=5)


if __name__ == '__main__':
    binary = pathlib.Path(__file__).resolve().with_name('a2d.exe' if os.name=='nt' else 'a2d')
    if sys.argv[1:] == ['--demo-review']:
        sys.exit(demo_review(binary))
    sys.exit(subprocess.run([str(binary),'-provider-stdin',*sys.argv[1:]],
                            input=json.dumps(config()).encode()+b'\n').returncode)
