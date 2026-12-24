"""Offline form/stop regression. All traffic is routed to a synthetic origin."""
import os
from pathlib import Path
from urllib.parse import urlsplit

from playwright.sync_api import expect, sync_playwright


def run():
    web = Path(__file__).resolve().parent / 'web'
    starts, stops, captures, errors = [], [], [], []

    def serve(route):
        req = route.request
        path = urlsplit(req.url).path
        if path in ('/', '/style.css', '/app.js', '/mac.js'):
            return route.fulfill(path=web / (path.lstrip('/') or 'index.html'))
        if path == '/api/caps':
            return route.fulfill(json=dict(source='venc', macTrial=True, browserTasks=True,
                                           model='offline', destination='offline.test'))
        if path == '/api/mac/start':
            starts.append(req.post_data_json)
            return route.fulfill(json=f'test{len(starts)}')
        if path == '/api/mac/heartbeat':
            return route.fulfill(json=True)
        if path == '/api/mac/capture':
            captures.append(route)  # Deliberately stall until the user cancels.
            return
        if path == '/api/mac/stop':
            stops.append(req.post_data_json['lease'])
            return route.fulfill(json=True)
        errors.append(path)
        route.abort()

    with sync_playwright() as pw:
        browser = pw.chromium.launch(channel=os.getenv('A2_BROWSER', 'msedge'))
        page = browser.new_page()
        page.route('**/*', serve)
        page.on('pageerror', lambda e: errors.append(e.message))
        page.goto('https://offline.test/')
        domain, goal = page.locator('#domain'), page.locator('#task')
        send, stop = page.locator('#send'), page.locator('#stop')
        expect(domain).to_be_visible()
        domain.fill('x.org/path')
        goal.fill('test')
        send.click()
        expect(domain).to_be_focused()
        expect(domain).to_have_attribute('aria-invalid','true')
        domain.fill('example.org')
        goal.fill('   ')
        send.click()
        expect(goal).to_be_focused()
        expect(goal).to_have_attribute('aria-invalid','true')
        assert not starts
        for i, width in enumerate((1340,390), 1):
            page.set_viewport_size(dict(width=width,height=820))
            assert page.evaluate('document.documentElement.scrollWidth <= innerWidth')
            goal.fill('读图' if i == 2 else '访问')
            if i == 2:
                domain.fill('')
            with page.expect_request('**/api/mac/capture'):
                send.focus()
                page.keyboard.press('Enter')
            expect(send).to_be_disabled()
            expect(stop).to_be_focused()
            with page.expect_request('**/api/mac/stop'):
                if i == 1:
                    page.keyboard.press('Space')
                else:
                    page.evaluate("window.dispatchEvent(new Event('pagehide'))")
            expect(send).to_be_enabled()
            expect(page.locator('#status')).to_have_text('已停止')
            expect(goal).to_be_editable()
            captures[-1].abort('aborted')
        assert [s['domain'] for s in starts] == ['example.org','']
        assert stops == ['test1','test2'] and len(captures)==2 and not errors, (stops,errors)
        print('PASS invalid input, keyboard, 390px, stop, pagehide, fresh task')

        # Offline only: a synthetic acknowledgement plus a changing toolbar
        # must not be enough to claim that the page body moved.
        events = []
        def fake_step(route):
            op = urlsplit(route.request.url).path.rsplit('/', 1)[-1]
            events.append(op)
            if op in ('capture', 'verify'):
                return route.fulfill(body=b'x', headers={'X-Nonce': 'offline', 'X-Codec': 'offline'})
            if op == 'decide':
                return route.fulfill(json=dict(scene='page_body', action='page_down', note='test', nonce='offline'))
            return route.fulfill(json=2)

        page.route('**/api/mac/{capture,verify,decide,apply}', fake_step)
        page.evaluate('''() => {
          let n = 0;
          window.VideoDecoder = class {
            constructor({output}) { this.output = output }
            configure() {}
            decode() {
              const f = document.createElement('canvas');
              f.width = f.displayWidth = 1920;
              f.height = f.displayHeight = 1080;
              f.close = () => {};
              const ctx = f.getContext('2d');
              ctx.fillRect(0,0,1920,1080);
              if (++n === 3) { ctx.fillStyle = 'white'; ctx.fillRect(0,0,1920,120) }
              this.output(f);
            }
            flush() {}
            close() {}
          }
        }''')
        domain.fill('example.org')
        goal.fill('离线翻页测试')
        send.click()
        expect(page.locator('#feed')).to_contain_text('翻页后没有检测到明显内容变化')
        expect(page.locator('#status')).to_have_text('已停止')
        assert events == ['capture', 'decide', 'verify', 'apply', 'capture'] and not errors, (events,errors)
        print('PASS toolbar-only change stops after one synthetic scroll')


if __name__ == '__main__':
    run()
