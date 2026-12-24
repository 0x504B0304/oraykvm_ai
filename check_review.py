"""Check VENC review with generated video only. Cloud tests are opt-in."""
import argparse, json, os, re, struct, subprocess, tempfile, threading, time
from pathlib import Path
from playwright.sync_api import sync_playwright, expect
from check_replay import fixture


def observe(page, origin, code=None, rehearse=False):
    errors, uploads, leases, actions = [], [], [], []
    page.on('pageerror', lambda e: errors.append(type(e).__name__))
    def record(req):
        if req.method != 'POST': return
        path = req.url.rsplit('/', 1)[-1]
        if path == 'decide': uploads.append(req.post_data_json)
        elif path == 'lease': leases.append(req.post_data_json)
        elif path in ('prepare', 'action', 'receipt'): actions.append(path)
    page.on('request', record)
    page.goto(origin)
    if code:
        page.locator('#code').fill(code)
        page.locator('#auth button').click()
    if rehearse:
        expect(page.locator('#manual')).to_be_visible()
        page.locator('#mode').select_option('cloud')
    else:
        expect(page.locator('#manual')).to_be_hidden()
        expect(page.locator('#mode')).to_be_hidden()
    expect(page.locator('#send')).to_have_text('预览截图')
    page.locator('#task').fill('定位绿色按钮' if rehearse else '哪个数字按钮是绿色高亮的？请只回答一个阿拉伯数字。')
    return errors, uploads, leases, actions


def preview(page):
    page.locator('#crop').click()
    overlay = page.locator('#overlay')
    overlay.scroll_into_view_if_needed()
    rect = overlay.bounding_box()
    def move(x, y):
        page.mouse.move(rect['x']+rect['width']*x/960, rect['y']+rect['height']*y/540)
    move(930, 520); page.mouse.down(); move(275, 80); page.mouse.up()
    page.locator('#send').click()
    expect(page.locator('#upload')).to_be_enabled()
    assert page.evaluate('document.documentElement.scrollWidth<=innerWidth')
    width, height = page.locator('#still').evaluate('i=>[i.naturalWidth,i.naturalHeight]')
    assert abs(width-655)<5 and abs(height-440)<5
    return page.locator('#still').get_attribute('src')


def submit(page, state, picture):
    errors, uploads, leases, actions = state
    assert not uploads and not actions and all(set(v)=={'cloud','frame','epoch'} for v in leases)
    assert page.evaluate('''()=>{
        const ctx=document.querySelector('canvas').getContext('2d');
        const at=x=>ctx.getImageData(x*4/3,400,1,1).data[0];return at(330)<80 && at(541)>200
    }''')
    base = leases[-1]['frame']
    with page.expect_response('**/api/decide',timeout=47000) as res:
        page.locator('#upload').evaluate('b=>{b.click();b.click()}')
    assert res.value.status == 200, res.value.status
    expect(page.locator('#review')).to_be_hidden()
    assert len(uploads)==1 and uploads[0]['image']==picture and uploads[0]['frame']==base
    assert abs(uploads[0]['left']-275)<5 and abs(uploads[0]['top']-80)<5
    answer=page.locator('#feed p').last.inner_text()
    assert answer.startswith(f'截图 #{base} · ') and re.findall('[1-9]',answer.split(' · ',1)[1])==['4']
    assert not errors and not actions and not page.locator('#still').get_attribute('src')
    print('PASS single frozen crop, matched JPEG and frame, double click -> one submission, answer 4, no actions',flush=True)


def approve(page,state,picture):
    errors,uploads,leases,actions=state
    assert not uploads and not actions and len(leases)==1
    with page.expect_response('**/api/decide') as decision:
        page.locator('#upload').evaluate('b=>{b.click();b.click()}')
    assert decision.value.status==200,decision.value.status
    p=decision.value.json()['pending']
    assert abs(p['x']-390)<5 and abs(p['y']-300)<5 and p['based']==leases[0]['frame']
    expect(page.locator('#candidate')).to_contain_text(f"({p['x']}, {p['y']})")
    expect(page.locator('#cancel')).to_be_focused()
    assert len(uploads)==1 and uploads[0]['image']==picture and not actions
    with page.expect_response('**/api/action') as commit:
        page.locator('#approve').evaluate('b=>{b.click();b.click()}')
    result=commit.value.json()
    assert result['checked']>p['issuedAtFrame'] and result['dry']['reports']==3 and not result['clicks']
    expect(page.locator('#feed')).to_contain_text('演练完成')
    assert actions==['action'] and not errors and not page.locator('#still').get_attribute('src')
    print('PASS crop -> loopback suggestion -> approved once -> dry HID -> new frame:',result,flush=True)


def board(origin,code,pin,ssh,remote,cloud=False,rehearse=False):
    assert not (cloud and rehearse)
    with sync_playwright() as pw:
        browser=pw.chromium.launch(channel=os.getenv('A2_BROWSER','msedge'),headless=True,
            args=['--ignore-certificate-errors-spki-list='+pin])
        page=browser.new_page()
        state=observe(page,origin,code,rehearse)
        expect(page.locator('#state')).to_contain_text('信号暂停')
        def caps():return page.evaluate("async()=> (await fetch('/api/caps')).json()")
        v=caps()
        if not (v['source']=='venc' and v['review']==(not rehearse) and bool(v.get('rehearse'))==rehearse and not v['live'] and v['frame']==0):
            raise RuntimeError('Expected empty private review session')
        with subprocess.Popen([*ssh,f'cd {remote} && chmod 700 replay-arm && exec ./replay-arm --review'],stdin=subprocess.PIPE) as proc:
            try:
                expect(page.locator('#stream')).to_contain_text('H.264 / 1280 × 720',timeout=6000)
                if not cloud:page.wait_for_timeout(5200) # exercise fixture wrap
                picture=preview(page)
                v=caps()
                if proc.poll() is not None or not v['live'] or v['epoch']!=1 or v.get('quality'):
                    raise RuntimeError('Unexpected producer')
                if not cloud:expect(page.locator('#recipient')).to_contain_text('127.0.0.1:18444 / offline-test')
                if rehearse:approve(page,state,picture)
                else:submit(page,state,picture)
            finally:
                proc.stdin.close()
            assert proc.wait(timeout=7)==0
        expect(page.locator('#state')).to_contain_text('信号暂停')
        v=caps()
        assert v['review']==(not rehearse) and not v['live'] and v['epoch']==1 and 0<v['frame']<=550 and v['clicks']==0
        if rehearse:assert v['dryRuns']==1
        if not cloud:assert v['frame']>50
        print('PASS board HTTPS/WSS +', 'cloud' if cloud else 'loopback stub',v['frame'],'frames, zero clicks, clear',flush=True)
        browser.close()


def board_cloud(ip):
    from deploy import Board, ROOT
    b=Board(ip)
    with tempfile.TemporaryDirectory() as tmp:
        video=fixture(Path(tmp),4)
        remote,code,pin=b.start('venc',120,allow_provider=True,single_review=True)
        try:
            b.upload(ROOT/'replay-arm',remote+'/replay-arm')
            b.upload(video,remote+'/key4.a2v')
            board(b.origin,code,pin,b.ssh,remote,cloud=True)
        finally:
            try:b.run(f'cd {remote} && rm -f key4.a2v replay-arm')
            finally:b.stop(remote)
            print('Temporary board session removed',flush=True)


def local(cloud):
    root=Path(__file__).resolve().parent
    binary=root/os.getenv('A2_BINARY','a2d.exe' if os.name=='nt' else 'a2d')
    config=dict(url='https://stub.invalid/responses',key='unused',model='offline')
    if cloud:
        import launch
        config=launch.config()
    with tempfile.TemporaryDirectory() as tmp:
        raw=fixture(Path(tmp),4).read_bytes()
    packets=[]; pos=0
    while pos<len(raw):
        size=struct.unpack_from('>I',raw,pos+4)[0]
        packets.append(raw[pos+20:pos+20+size]); pos+=20+size
    assert len(packets)==50
    def packet(i):
        au=packets[i%50]
        return struct.pack('>4sIIQ',b'A2V1',len(au),i,2**32+i*100000)+au
    with sync_playwright() as pw:
        browser=pw.chromium.launch(channel=os.getenv('A2_BROWSER','msedge'),headless=True)
        page=browser.new_page()
        address='127.0.0.1:8318'
        proc=subprocess.Popen([str(binary),'-listen',address,'-source','venc','-review-only',
                               '-provider-stdin','-ttl','90s'],stdin=subprocess.PIPE)
        halt=threading.Event(); pause=threading.Event()
        def feed():
            i=1
            while not halt.wait(.1):
                if pause.is_set():
                    i=(i+9)//10*10
                    continue
                proc.stdin.write(packet(i));proc.stdin.flush();i+=1
        sender=threading.Thread(target=feed,daemon=True)
        try:
            proc.stdin.write(json.dumps(config).encode()+b'\n'+packet(0));proc.stdin.flush()
            sender.start();time.sleep(.2)
            assert proc.poll() is None
            state=observe(page,'http://'+address)
            errors,uploads,leases,actions=state
            expect(page.locator('#stream')).to_contain_text('E1',timeout=8000)
            page.locator('#send').click()
            expect(page.locator('#feed p').last).to_contain_text('先框选')
            assert not leases
            preview(page)
            with page.expect_response('**/api/stop'):page.locator('#discard').click()
            assert not uploads and not page.locator('#still').get_attribute('src')
            page.locator('#reset').click();page.locator('#send').click()
            expect(page.locator('#upload')).to_be_enabled()
            pause.set()
            expect(page.locator('#state')).to_contain_text('信号暂停')
            expect(page.locator('#review')).to_be_hidden()
            assert not uploads and not page.locator('#still').get_attribute('src')
            pause.clear()
            expect(page.locator('#stream')).to_contain_text('E2',timeout=8000)
            expect(page.locator('#notice')).to_contain_text('请先框选')
            page.set_viewport_size({'width':390,'height':844})
            picture=preview(page)
            page.wait_for_timeout(1300)
            assert not errors and not uploads and not actions and len(leases)==3
            print('PASS 720p, selection required, discard, signal loss, E2 reset, mobile, no pre-upload',flush=True)
            if cloud:submit(page,state,picture)
            else:page.locator('#discard').click()
        finally:
            halt.set()
            if sender.is_alive():sender.join(2)
            proc.terminate();proc.wait(timeout=5);proc.stdin.close();browser.close()


if __name__=='__main__':
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--cloud',action='store_true',help='one synthetic image to the local Codex provider')
    parser.add_argument('--board',metavar='IP',help='single synthetic review via temporary A2 gateway')
    parser.add_argument('--allow-provider-in-board-ram',action='store_true',help='send provider via verified SSH stdin for one synthetic request')
    args=parser.parse_args()
    if not __debug__:parser.error('Do not disable test assertions')
    if bool(args.board)!=args.allow_provider_in_board_ram or args.board and args.cloud:
        parser.error('Use --board IP together with --allow-provider-in-board-ram and without --cloud')
    if args.board:board_cloud(args.board)
    else:local(args.cloud)
