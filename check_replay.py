"""Bounded A2V1 replay on the board. Uses only the existing keypad fixtures."""
from fractions import Fraction
import os, struct, subprocess
from pathlib import Path
import av
from PIL import Image
from playwright.sync_api import sync_playwright, expect


def fixture(directory, number, c_packer=False, high=False):
    path = directory / f'key{number}.{"au" if c_packer else "a2v"}'
    size,fps,gop,kbps=((1920,1080),30,15,6000) if high else ((1280,720),10,10,1800)
    image = Image.open(Path(__file__).parent / 'fixture' / f'{number}.jpg').convert('RGB').resize(size)
    codec = av.CodecContext.create('libx264','w')
    codec.width, codec.height, codec.pix_fmt = *size, 'yuv420p'
    codec.time_base, codec.framerate = Fraction(1,fps), Fraction(fps,1)
    codec.bit_rate = kbps*1000
    codec.options = {'preset':'veryfast','tune':'zerolatency','profile':'baseline',
                     'x264-params':f'keyint={gop}:scenecut=0:repeat-headers=1:nal-hrd=cbr:vbv-maxrate={kbps}:vbv-bufsize={kbps}'}
    with path.open('wb') as output:
        for seq in range(5*fps):
            canvas=image
            if high:
                canvas=image.copy();x=seq*11
                canvas.paste('white',(x,10,x+200,490))
            frame = av.VideoFrame.from_image(canvas)
            frame.pts = seq
            packet, = codec.encode(frame)
            assert packet.is_keyframe == (seq%gop==0) and packet.size<=256*1024
            output.write(struct.pack('>I',packet.size) if c_packer else
                         struct.pack('>4sIIQ',b'A2V1',packet.size,seq,2**32+seq*1000000//fps))
            output.write(bytes(packet))
    rate=path.stat().st_size*8/5/1e6
    assert .91<rate*1000/kbps<1.09,rate
    print(f'key {number}: {rate:.3f} Mbps',flush=True)
    return path


def check(origin, code, pin, ssh, remote, c_packer=False, high=False):
    from check_hdmi import METER
    count,fps,scale,dimensions=(150,30,2,'1920 × 1080') if high else (50,10,4/3,'1280 × 720')
    with sync_playwright() as pw:
        browser=pw.chromium.launch(channel=os.getenv('A2_BROWSER','msedge'),headless=True,
            args=['--ignore-certificate-errors-spki-list='+pin])
        page=browser.new_page()
        errors=[];packets=[]
        page.on('pageerror',lambda e:errors.append(str(e)))
        page.on('websocket',lambda ws:ws.on('framereceived',lambda b:packets.append(struct.unpack_from('>IIQB',b))))
        page.goto(origin)
        page.locator('#code').fill(code)
        page.locator('#auth button').click()
        state=page.locator('#state')
        expect(state).to_contain_text('信号暂停')
        expect(page.locator('#chat')).to_be_hidden()
        def caps():return page.evaluate("async()=> (await fetch('/api/caps')).json()")
        def pixel(x):return page.evaluate("([x,y])=>Array.from(document.querySelector('canvas').getContext('2d').getImageData(x,y,1,1).data)",[x*scale,300*scale])
        assert caps()['source']=='venc' and not caps()['model']
        page.evaluate(METER)
        for epoch,n in enumerate((4,) if high else (4,5),1):
            producer = (f'chmod 700 mock-arm && ./mock-arm --socket-fixture < key{n}.au' if c_packer else
                        f'chmod 700 replay-arm && ./replay-arm {"--high" if high else ""} < key{n}.a2v')
            with subprocess.Popen([*ssh,f'cd {remote} && {producer}']) as proc:
                expect(page.locator('#stream')).to_contain_text(f'E{epoch}',timeout=7500)
                expect(page.locator('#stream')).to_contain_text('H.264 / '+dimensions)
                assert pixel(330 if n==4 else 541)[0]<80 and pixel(541 if n==4 else 330)[0]>200
                assert proc.wait(timeout=8)==0
            expect(state).to_contain_text('信号暂停')
            v=caps()
            assert pixel(330)==[0,0,0,0] and not v['live'] and v['epoch']==epoch and v['frame']==epoch*count,v
            rows=[r for r in packets if r[0]==epoch]
            m=page.evaluate('window.meter')
            print('gateway',v['frame'],'WSS',len(rows),'presented',m,flush=True)
            assert len(rows)>=15 and rows[0][3]==1
            assert all(pts==2**32+(fid-1-(epoch-1)*count)*1000000//fps for _,fid,pts,_ in rows)
            first,last=rows[0][1],rows[-1][1]
            gaps=last-first+1-len(rows)
            assert gaps==0 and all(b[1]==a[1]+1 for a,b in zip(rows,rows[1:])),(first,last,gaps)
            if high:assert m['count']>=135 and m['gaps']==0 and m['changes']>=2,m
            print(f'PASS E{epoch}: WSS {len(rows)}/{count} #{first}..{last} gaps={gaps}, 64-bit PTS, {dimensions} key {n}, clear',flush=True)
        assert not errors,errors
        browser.close()
