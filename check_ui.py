"""Run only on the isolated synthetic source. --cloud spends one vision request."""
import argparse, os, re, sys
from pathlib import Path
from playwright.sync_api import sync_playwright, expect

def test(origin, code='', cloud=False, pin='', shot=None, sequence=False, crop=False):
    with sync_playwright() as pw:
        browser=pw.chromium.launch(channel=os.getenv('A2_BROWSER','msedge'),headless=True,
            args=['--ignore-certificate-errors-spki-list='+pin] if pin else [])
        page=browser.new_page(viewport={'width':1340,'height':820})
        errors=[]
        page.on('pageerror',lambda e: errors.append(str(e)))
        page.set_default_timeout(6000)
        page.goto(origin)
        if code:
            page.locator('#code').fill(code)
            page.locator('#auth button').click()
        expect(page.locator('#stream')).to_contain_text('H.264')
        def state():
            v=page.evaluate("async()=> (await fetch('/api/caps')).json()")
            assert v['source']=='simulator'
            return v
        v=state()
        print(v, page.locator('#stream').inner_text(),flush=True)
        actions=[];receipts=[];images=[]
        def observe(request):
            if request.url==origin+'/api/action':actions.append(request.post_data_json)
            if request.url==origin+'/api/receipt':receipts.append(request.post_data_json)
            if crop and request.url==origin+'/api/decide':
                import base64,io
                from PIL import Image
                data=request.post_data_json
                with Image.open(io.BytesIO(base64.b64decode(data['image'].split(',',1)[1]))) as im:
                    images.append((data['left'],data['top'],*im.size))
        page.on('request',observe)
        if shot: page.screenshot(path=str(shot))
        if crop:
            assert not code and not sequence
            cloud=True
            page.locator('#mode').select_option('cloud')
            def drag(x,y,w,h):
                page.locator('#crop').click()
                r=page.locator('#overlay').bounding_box()
                def move(a,b):page.mouse.move(r['x']+r['width']*a/960,r['y']+r['height']*b/540)
                move(x,y);page.mouse.down();move(x+w,y+h);page.mouse.up()
            drag(280,220,420,300)
            drag(325,250,5,5)
            expect(page.locator('#notice')).to_contain_text('暂停上传')
            page.locator('#task').fill('点击数字 7');page.locator('#send').click()
            expect(page.locator('#feed p').last).to_contain_text('请先完成框选')
            assert not images and not actions
            drag(700,520,-420,-300)
            expect(page.locator('#notice')).to_contain_text('上传亮区')
        if sequence:
            page.locator('#mode').select_option('cloud')
            page.locator('#multi').check()
            page.locator('#task').fill('在模拟九宫格中先点击数字 3，再点击数字 7。完成这两步后报告完成。')
            page.locator('#send').click()
        for i in ([3,7] if sequence else [7] if cloud else range(1,10)):
            if not sequence:
                if cloud: page.locator('#mode').select_option('cloud')
                page.locator('#task').fill('点击数字 '+str(i))
                page.locator('#send').click()
            expect(page.locator('#approve:visible, #send:enabled:visible')).to_be_visible(timeout=46000)
            if not page.locator('#approve').is_visible():
                raise RuntimeError(page.locator('#feed p').last.inner_text()[:120])
            assert state()['clicks']==v['clicks']
            before=len(actions)
            x,y=map(int,re.findall(r'\d+',page.locator('#candidate').inner_text()))
            print('candidate',i,x,y,flush=True)
            if crop:
                assert len(images)==1 and all(abs(a-b)<=2 for a,b in zip(images[0],(280,220,420,300))), images
                print('PASS invalid selection blocked; cropped JPEG left/top/width/height:',images[0])
            assert abs(x-390-(i-1)%3*211)<95 and abs(y-160-(i-1)//3*140)<61
            page.locator('#approve').click()
            expect(page.locator('#stats')).to_contain_text(f'上次命中 {i}')
            expect(page.locator('#feed p').last).to_contain_text('已验证')
            after=state();assert after['active']==i and after['clicks']==v['clicks']+1
            assert len(actions)==before+1 and set(actions[-1])=={'lease','id','checked'}
            v=after
            page.wait_for_timeout(120)
        if sequence:
            expect(page.locator('#feed p').last).to_contain_text('模型报告完成',timeout=46000)
            print('PASS cloud observations, 3 -> 7 -> finish')
        elif not cloud:
            page.locator('#multi').check()
            page.locator('#task').fill('依次点击 2、8、5')
            page.locator('#send').click()
            for step,button in enumerate([2,8,5],1):
                expect(page.locator('#status')).to_contain_text(f'第 {step} 步')
                assert state()['clicks']==v['clicks']+step-1
                page.locator('#approve').click()
                expect(page.locator('#stats')).to_contain_text(f'上次命中 {button}')
            expect(page.locator('#feed p').last).to_contain_text('已验证全部 3 步')
            page.wait_for_timeout(150)
            page.locator('#send').click()
            expect(page.locator('#status')).to_contain_text('第 1 步')
            page.locator('#approve').click()
            expect(page.locator('#status')).to_contain_text('第 2 步')
            page.locator('#cancel').click()
            expect(page.locator('#approve')).to_be_hidden()
            page.wait_for_timeout(150)
            after=state();assert after['active']==2 and after['clicks']==v['clicks']+4
            v=after
            print('PASS three approvals and cancellation before second click')
            if not code:
                def drop_reply(route):
                    result=route.fetch()
                    assert result.status==200
                    route.abort('failed')
                page.route('**/api/action',drop_reply,times=1)
                before=len(actions)
                page.locator('#multi').uncheck()
                page.locator('#manual').click()
                rect=page.locator('#overlay').bounding_box()
                page.mouse.click(rect['x']+rect['width']*812/960,rect['y']+rect['height']*440/540)
                expect(page.locator('#approve')).to_be_visible()
                assert len(actions)==before
                page.locator('#approve').click()
                expect(page.locator('#feed p').last).to_contain_text('已验证：按钮 9')
                assert len(actions)==before+1 and len(receipts)==1 and receipts[0]['id']==actions[-1]['id']
                after=state();assert after['clicks']==v['clicks']+1 and after['active']==9
                v=after
                print('PASS manual approval + dropped response: 1 action, 1 receipt query, 1 hit')
        page.goto(origin+'/?jpeg')
        expect(page.locator('#stream')).to_contain_text('JPEG')
        page.set_viewport_size({'width':390,'height':844})
        assert page.evaluate('document.documentElement.scrollWidth<=innerWidth')
        page.locator('#task').fill('点击数字 5');page.locator('#send').click()
        expect(page.locator('#approve')).to_be_visible();page.locator('#stop').click()
        expect(page.locator('#approve')).to_be_hidden();assert state()['clicks']==v['clicks']
        assert not errors, errors
        print('PASS video, approval, visual confirmation, JPEG, mobile, STOP')
        browser.close()

if __name__=='__main__':
    sys.stdout.reconfigure(encoding='utf-8')
    args=argparse.ArgumentParser();args.add_argument('--cloud',action='store_true');args.add_argument('--shot',type=Path)
    args.add_argument('--port',type=int,default=8311)
    args.add_argument('--cloud-sequence',action='store_true',help='two clicks and a final observation, three vision requests')
    args.add_argument('--cloud-crop',action='store_true',help='one synthetic vision request, reverse drag plus invalid selection test; needs Pillow')
    opt=args.parse_args();test(f'http://127.0.0.1:{opt.port}',cloud=opt.cloud,shot=opt.shot,sequence=opt.cloud_sequence,crop=opt.cloud_crop)
