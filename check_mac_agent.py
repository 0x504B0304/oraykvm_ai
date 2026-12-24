"""One autonomous Chrome trial using the board-hosted web agent and real Mac HID."""
import argparse
import os
import time
from playwright.sync_api import sync_playwright
from deploy import Board


def run(board, visible, resume_safari, verify_page):
    idle = 'idle at time of inspection'
    if board.run('/tmp/status-arm -check-idle') != idle:
        raise RuntimeError('MPP busy')
    state = board.run('/tmp/status-arm')
    print(state, flush=True)
    if 'supported=true' not in state or 'owner pid=' in state:
        raise RuntimeError('HDMI or UART unavailable')
    remote, code, pin = board.start('venc', 360, allow_provider=True, mac_trial=True, resume_safari=resume_safari,verify_page=verify_page)
    try:
        with sync_playwright() as pw:
            browser = pw.chromium.launch(channel=os.getenv('A2_BROWSER', 'msedge'), headless=not visible,
                args=['--ignore-certificate-errors-spki-list='+pin])
            page = browser.new_page()
            page.on('pageerror', lambda e: print('UI error:', e.message[:160], flush=True))
            page.goto(board.origin)
            page.locator('#code').fill(code)
            page.locator('#auth button').click()
            button = page.get_by_role('button', name='启动实机 Agent')
            button.wait_for(timeout=12000)
            print('Agent:', page.locator('#stats').inner_text(), flush=True)
            if not visible:
                button.click()  # No Mac actions or decisions in this harness.
            seen = 0
            deadline = time.monotonic() + 320
            while time.monotonic() < deadline:
                status = page.locator('#status').inner_text()
                rows = page.locator('#feed p').all_text_contents()
                for row in rows[seen:]:
                    print(row.strip(), flush=True)
                seen = len(rows)
                if status in ('已停止', '已验证', '仅内容已验证'):
                    print(status, page.locator('#stream').inner_text(), flush=True)
                    if visible:
                        page.wait_for_timeout(8000)
                    return status == '已验证'
                page.wait_for_timeout(400)
            raise TimeoutError('trial time limit')
    finally:
        board.stop(remote)
        if board.run('/tmp/status-arm -check-idle') != idle:
            raise RuntimeError('MPP not idle after trial')
        print('Temporary session removed; MPP idle.', flush=True)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('ip')
    parser.add_argument('--real-mac-chrome', required=True, action='store_true',
                        help='send desktop snapshots to configured model; allow real task-specific keyboard input')
    parser.add_argument('--visible', action='store_true', help='wait for user to start in the foreground Web UI')
    mode=parser.add_mutually_exclusive_group()
    mode.add_argument('--resume-safari-tab', action='store_true', help='continue after a prior confirmed Safari launch and new tab, without opening another tab')
    mode.add_argument('--verify-page', action='store_true', help='verify the existing page; at most one Cmd+L, no text or navigation')
    args = parser.parse_args()
    raise SystemExit(0 if run(Board(args.ip), args.visible, args.resume_safari_tab,args.verify_page) else 1)
