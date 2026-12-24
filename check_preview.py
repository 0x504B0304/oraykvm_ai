"""End-to-end external source tests using deterministic, non-desktop images."""
import os, pathlib, struct, subprocess, threading, time, urllib.request
from playwright.sync_api import sync_playwright, expect

root=pathlib.Path(__file__).resolve().parent
binary=root/os.getenv('A2_BINARY','a2d.exe' if os.name=='nt' else 'a2d')
origin='http://127.0.0.1:8313'

def feed(proc,kind,stop,button):
    data=(root/'fixture'/f"{button}.{'jpg' if kind=='jpeg' else 'au'}").read_bytes()
    seq=button*1000
    if kind=='jpeg':data=struct.pack('>I',len(data))+data
    try:
        while not stop.is_set():
            pos=0
            while pos<len(data):
                end=pos+4+struct.unpack_from('>I',data,pos)[0]
                packet=data[pos:end]
                if kind=='venc':
                    packet=struct.pack('>4sIIQ',b'A2V1',len(packet)-4,seq,seq*100000)+packet[4:]
                    seq+=1
                proc.stdin.write(packet);proc.stdin.flush();pos=end
                if stop.wait(.1):return
    except BrokenPipeError:
        if not stop.is_set():raise

def check(browser,kind):
    stop=threading.Event()
    proc=subprocess.Popen([str(binary),'-listen','127.0.0.1:8313','-source',kind,'-ttl','30s'],stdin=subprocess.PIPE)
    sender=None
    try:
        for _ in range(40):
            assert proc.poll() is None
            try:
                with urllib.request.urlopen(origin+'/api/caps',timeout=.5):break
            except OSError:time.sleep(.1)
        else: raise RuntimeError('preview did not start')
        errors=[];urls=[]
        page=browser.new_page();page.on('pageerror',lambda e: errors.append(str(e)))
        page.on('request',lambda r:urls.append(r.url))
        page.goto(origin)
        expect(page.locator('#state')).to_contain_text('信号暂停')
        expect(page.locator('#chat')).to_be_hidden()
        stream=page.locator('#stream')
        def pixel(x):return page.evaluate("x=>Array.from(document.querySelector('canvas').getContext('2d').getImageData(x,300,1,1).data)",x)
        for epoch,button in enumerate([4,5],1):
            stop=threading.Event()
            sender=threading.Thread(target=feed,args=(proc,kind,stop,button),daemon=True)
            sender.start()
            expect(stream).to_contain_text(f'E{epoch}',timeout=8000)
            expect(stream).to_contain_text('JPEG' if kind=='jpeg' else 'H.264')
            expect(stream).not_to_have_text(stream.inner_text())
            assert pixel(330 if button==4 else 541)[0]<80 and pixel(541 if button==4 else 330)[0]>200
            stop.set();sender.join(2)
            if epoch==2:proc.stdin.close()
            expect(page.locator('#state')).to_contain_text('信号暂停')
            assert pixel(330)==[0,0,0,0] and proc.poll() is None
            if epoch==1:page.wait_for_timeout(850)
        if kind!='jpeg':assert not any('/api/snapshot' in url for url in urls)
        assert not errors,errors
        for endpoint,status in [('lease',403),('prepare',403),('action',403),('receipt',403),('decide',503)]:
            assert page.evaluate("async path=>(await fetch('/api/'+path,{method:'POST',headers:{'Content-Type':'application/json'},body:'{}'})).status",endpoint)==status
        page.close();print('PASS',kind,'cold start, read-only, clear, recovery 4 -> 5, EOF')
    finally:
        stop.set();proc.terminate();proc.wait(timeout=5)
        if sender:sender.join(2)
        proc.stdin.close()

with sync_playwright() as pw:
    browser=pw.chromium.launch(channel=os.getenv('A2_BROWSER','msedge'),headless=True)
    for kind in ['annexb','jpeg','venc']:check(browser,kind)
    browser.close()
