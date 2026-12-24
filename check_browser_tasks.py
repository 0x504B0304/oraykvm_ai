"""Submit goals through the paired web UI. No access to HID or action endpoints."""
import argparse
import os
import time

from playwright.sync_api import sync_playwright
from deploy import Board


def submit(page, goal, domain):
    page.locator('#domain').fill(domain)
    page.locator('#task').fill(goal)
    feed = page.locator('#feed p')
    seen = feed.count()
    page.locator('#send').click()
    page.wait_for_function("n => document.querySelectorAll('#feed p').length > n", arg=seen, timeout=3000)
    deadline = time.monotonic() + 390
    while time.monotonic() < deadline:
        done = page.locator('#send').is_enabled()
        rows = feed.all_text_contents()
        for row in rows[seen:]:
            print(row.strip(), flush=True)
        seen = len(rows)
        if done:
            status = page.locator('#status').inner_text()
            print(status, page.locator('#stream').inner_text(), flush=True)
            return status
        page.wait_for_timeout(450)
    raise TimeoutError('Agent timeout')


def run(board, args):
    idle = 'idle at time of inspection'
    if board.run('/tmp/status-arm -check-idle') != idle:
        raise RuntimeError('MPP busy')
    remote, code, pin = board.start('venc', 540, allow_provider=True, browser_tasks=True)
    try:
        with sync_playwright() as pw:
            browser = pw.chromium.launch(channel=os.getenv('A2_BROWSER', 'msedge'),
                args=['--ignore-certificate-errors-spki-list='+pin])
            page = browser.new_page()
            page.on('pageerror', lambda e: print('UI error:', e.message[:160], flush=True))
            page.goto(board.origin)
            page.locator('#code').fill(code)
            page.locator('#auth button').click()
            page.locator('#domain').wait_for(timeout=12000)
            print('Agent:', page.locator('#stats').inner_text(), flush=True)
            if args.read_first and submit(page, '仅观察当前画面，概括前台应用或屏保状态，不要操作。', '') != '已回答':
                return False
            status = submit(page, args.goal, args.domain)
            return status == ('已验证' if args.domain else '已回答')
    finally:
        board.stop(remote)
        if board.run('/tmp/status-arm -check-idle') != idle:
            raise RuntimeError('MPP not idle after task')
        print('Temporary session removed; MPP idle.', flush=True)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('ip')
    parser.add_argument('--real-mac-agent', required=True, action='store_true')
    parser.add_argument('--goal', required=True)
    parser.add_argument('--domain', default='')
    parser.add_argument('--read-first', action='store_true')
    args = parser.parse_args()
    raise SystemExit(0 if run(Board(args.ip), args) else 1)
