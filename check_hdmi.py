"""Physical A2 -> HTTPS/WSS -> isolated Edge. No model, screenshots or HID."""
import argparse
import os
import struct
import subprocess

from playwright.sync_api import sync_playwright, expect
from deploy import Board
from check_frames import require, PROFILES


# Only aggregate counters leave the page. Count actual screen presentations,
# not network reads: decoder errors and skipped delta frames must be visible.
METER = r'''() => {
  const src = document.querySelector('canvas'), dst = document.createElement('canvas');
  dst.width=160; dst.height=90;
  const ctx=dst.getContext('2d',{willReadFrequently:true});
  const label=document.querySelector('#stream');
  const m=window.meter={count:0, epochs:{}, gaps:0, changes:0, contrast:0};
  let prev,previousEpoch;
  new MutationObserver(()=>{
    const match=label.textContent.match(/#(\d+)/);
    if(!match){prev=null;ctx.clearRect(0,0,160,90);return}
    const id=Number(match[1]);
    const epoch=label.textContent.match(/E(\d+)/)[1];
    if(epoch!==previousEpoch){prev=null;previousEpoch=epoch}
    const row=m.epochs[epoch]??={first:id,last:id-1,count:0};
    m.gaps+=Math.abs(id-row.last-1);
    row.last=id;row.count++;m.count++;
    ctx.drawImage(src,0,0,160,90);
    const p=ctx.getImageData(0,0,160,90).data;
    let min=255,max=0,diff=0;
    for(let i=0;i<p.length;i+=4){
      const y=(p[i]+2*p[i+1]+p[i+2])>>2;
      min=Math.min(min,y);max=Math.max(max,y);
      p[i]=y;
      if(prev && Math.abs(y-prev[i])>20)diff++;
    }
    if(diff>=40)m.changes++;
    m.contrast=Math.max(m.contrast,max-min);prev=p;
  }).observe(label,{childList:true});
}'''


def check(board, live, quality='eco', switch=None, rehearse=False):
    require(not rehearse or not (live or switch),'rehearsal is a separate 100-frame test')
    w,h,fps = PROFILES[quality]
    if switch:
        require(switch in PROFILES and switch!=quality and not live,'use a different trial preset')
    idle = 'idle at time of inspection'
    require(board.run('/tmp/status-arm -check-idle') == idle, 'MPP busy')
    status = board.run('/tmp/status-arm')
    print(status, flush=True)
    require('supported=true' in status, 'unsupported input')
    remote, code, pin = board.start('venc', 150 if live else 80, rehearse=rehearse)
    try:
        with sync_playwright() as pw:
            browser = pw.chromium.launch(channel=os.getenv('A2_BROWSER', 'msedge'), headless=True,
                args=['--ignore-certificate-errors-spki-list='+pin])
            page = browser.new_page(viewport={'width':390,'height':844})
            errors = []
            posts = []
            page.on('request',lambda r: posts.append(r.url.rsplit('/',1)[-1]) if r.method=='POST' else None)
            packets = []
            page.on('websocket',lambda ws:ws.on('framereceived',lambda data: packets.append(struct.unpack_from('>IIQB',data))))
            page.on('pageerror', lambda e: errors.append(type(e).__name__))
            page.goto(board.origin)
            page.locator('#code').fill(code)
            page.locator('#auth button').click()
            expect(page.locator('#state')).to_contain_text('信号暂停')
            def caps():
                return page.evaluate("async()=> (await fetch('/api/caps')).json()")
            v = caps()
            require(v['source']=='venc' and not v['model'] and not v['review'], 'expected offline VENC')
            require(bool(v.get('rehearse')) == rehearse, 'unexpected click mode')
            if rehearse:page.locator('#task').fill('点击中心')
            page.evaluate(METER)
            def diagnostics():
                v=caps()
                m=page.evaluate('window.meter')
                print('gateway frames:',v['frame'],'epoch:',v['epoch'],'WSS:',len(packets),
                      'first/last:',(packets[0][1],packets[-1][1]) if packets else None,
                      'keys:',sum(p[3] for p in packets),'browser:',m,'errors:',errors,flush=True)
                return v,m
            mode = '-exclusive-live -duration 60s' if live else '-exclusive-trial'
            cmd = f'/tmp/status-arm {mode} -quality {quality} -media-socket {remote}/video.sock'
            with subprocess.Popen([*board.ssh, cmd], stdin=subprocess.DEVNULL,
                                  stdout=subprocess.DEVNULL, stderr=subprocess.PIPE) as p:
                try:
                    def check_mode(name,epoch):
                        width,height,_=PROFILES[name]
                        expect(page.locator('#stream')).to_contain_text(f'E{epoch}',timeout=7500)
                        expect(page.locator('#stream')).to_contain_text(f'H.264 / {width} × {height}')
                        expect(page.locator('#quality')).to_have_value(name)
                        require(page.evaluate('document.documentElement.scrollWidth <= innerWidth'), 'mobile overflow')
                        require(page.locator('canvas').first.evaluate('c=>[c.width,c.height]')==[width,height],'not native')
                        print('rendered',name,width,height,'epoch',epoch,flush=True)
                    check_mode(quality,1)
                    if rehearse:
                        page.locator('#send').click(timeout=1500)
                        expect(page.locator('#candidate')).to_contain_text('(480, 270)',timeout=1500)
                        require('action' not in posts and 'decide' not in posts, 'premature request')
                        page.locator('#approve').evaluate('b=>{b.click();b.click()}')
                        expect(page.locator('#feed')).to_contain_text('演练完成', timeout=2600)
                        print(page.locator('#feed p').last.inner_text(),flush=True)
                    if switch:
                        page.locator('#quality').select_option(switch)
                        page.locator('#applyQuality').click()
                        check_mode(switch,2)
                    _, err = p.communicate(timeout=72 if live else 26)
                except AssertionError:
                    if live and p.poll() is None:p.terminate()
                    _,err=p.communicate(timeout=24)
                    print('capture exit:',p.returncode,err[-480:].decode(errors='replace'),flush=True)
                    diagnostics()
                    raise
                except BaseException:
                    p.terminate()  # close local SSH, never force-kill MPP
                    raise
                for line in err.decode(errors='replace').splitlines():
                    if line.startswith(('VI ', 'VENC ')):
                        print(line, flush=True)
                if p.returncode:diagnostics()
                require(p.returncode == 0, err[-300:].decode(errors='replace'))
            expect(page.locator('#state')).to_contain_text('信号暂停')
            v,m = diagnostics()
            require(not errors and not v['live'] and not v['clicks'] and v['epoch']==1+bool(switch), 'unexpected session state')
            require((55*fps <= v['frame'] <= 63*fps) if live else v['frame']==100, 'unexpected frame count')
            require(page.locator('canvas').first.evaluate('c=>c.getContext("2d").getImageData(0,0,c.width,c.height).data.every(x=>!x)'), 'screen not cleared')
            require(m['count'] >= v['frame']-2*fps-5-(2*PROFILES[switch][2] if switch else 0) and m['count']>=15,'too few rendered frames')
            print('PASS hardware transport, clear, no model or clicks',flush=True)
            if rehearse:
                require(v['dryRuns']==1 and posts.count('action')==1 and 'decide' not in posts, 'unexpected requests')
                print('PASS manual rehearsal only; dynamic acceptance not assessed')
                return
            require(m['contrast']>20 and m['changes']>=2,'flat or static picture; dynamic preview failed')
            print('PASS dynamic preview')
            browser.close()
    finally:
        board.stop(remote)
        require(board.run('/tmp/status-arm -check-idle') == idle, 'MPP not idle after capture')


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('ip')
    parser.add_argument('--quality',choices=PROFILES,default='eco')
    parser.add_argument('--switch',choices=PROFILES)
    parser.add_argument('--rehearse',action='store_true',help='separate offline approval test, no HID or model, not dynamic acceptance')
    parser.add_argument('--live', action='store_true', help='60 seconds; only after dynamic trial and cleanup pass')
    args = parser.parse_args()
    check(Board(args.ip), args.live,args.quality,args.switch,args.rehearse)
