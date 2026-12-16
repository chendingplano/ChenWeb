"""The chat on every page, /send-page and agent page actions (OpenSpec
send-page-and-page-actions), against the local Vite server.

Run from web/: python3 scripts/test-page-chat.py
Sign-in, the chat settings, the harness gateway and the agent doc API are
stubbed, so no login, database or harness is needed. Screenshots go to
CHENWEB_TEST_SHOTS (default: the system temp folder).
"""
import base64
import json
import os
import tempfile
from urllib.parse import urlparse
from playwright.sync_api import sync_playwright, expect

BASE = os.environ.get('CHENWEB_TEST_URL', 'http://localhost:5173')
SHOTS = os.environ.get('CHENWEB_TEST_SHOTS', tempfile.gettempdir())
SESSION = 'session-page-chat'
DOC_ID = '20261216-99-feature'
PAGE = '/semos'


def sse(*events):
    return ''.join(f'data: {json.dumps(e)}\n\n' for e in events)


def identity(admin):
    return {'session': {'active': True, 'identity': {
        'id': 'u-1', 'state': 'active', 'traits': {'email': 'admin@example.com', 'name': {'first': 'Ada', 'last': 'Admin'}},
        'metadata_public': {'admin': admin, 'roles': ['admin'] if admin else []}}}, 'base_url': BASE}


def labels(locale):
    with open(os.path.join('messages', 'en.json' if locale == 'en' else 'zh-cn.json'), encoding='utf-8') as f:
        msgs = json.load(f)
    return {k: msgs[f'page_chat_{k}'] for k in ('open', 'close', 'remove_page')} | {
        'send': msgs['chatter_01_send'], 'doc_close': msgs['agent_doc_window_close']}


def run(browser, locale, admin=True):
    L = labels(locale)
    context = browser.new_context(viewport={'width': 1600, 'height': 1000})
    context.add_cookies([{'name': 'PARAGLIDE_LOCALE', 'value': locale, 'url': BASE}])
    page = context.new_page()
    errors, turns, answers, script = [], [], [], []

    def chatter(route):
        path = urlparse(route.request.url).path
        if path.endswith('/settings'):
            route.fulfill(json={'settings': {'agents': ['Claude Code', 'Codex'], 'models': [], 'slashCommands': ['/help']}})
        elif path.endswith('/sessions'):
            route.fulfill(json={'sessions': []})
        else:
            route.fulfill(json={})

    def harness(route):
        path = urlparse(route.request.url).path
        if path.endswith('/turns'):
            turns.append(json.loads(route.request.post_data or '{}'))
            route.fulfill(status=200, headers={'Content-Type': 'text/event-stream'}, body=script.pop(0))
        elif '/page-actions/' in path:
            answers.append((path.rsplit('/', 1)[1], json.loads(route.request.post_data or '{}')))
            route.fulfill(json={'ok': True})
        elif path.endswith('/models'):
            route.fulfill(json={'models': []})
        else:
            route.fulfill(json={})

    def diaries(route):
        path = urlparse(route.request.url).path
        if path.endswith(f'/by-document-id/{DOC_ID}'):
            route.fulfill(json={'id': 7, 'document_id': DOC_ID, 'title': 'Window test doc', 'summary': 'A summary.',
                                'keywords': ['k1'], 'content': '# Heading\n\nBody text of the doc.', 'diary_type': 'feature',
                                'action': 'none', 'status': 'drafting', 'created_at': '2026-12-16T00:00:00Z',
                                'updated_at': '2026-12-16T00:00:00Z'})
        elif '/by-document-id/' in path:
            route.fulfill(status=404, json={'error': 'not found'})
        else:
            route.fulfill(json=[])

    page.on('pageerror', lambda err: errors.append(str(err)))
    context.route('**/auth/me', lambda r: r.fulfill(json=identity(admin)))
    context.route('**/api/v1/chatter/**', chatter)
    context.route('**/api/v1/harness-frontend/**', harness)
    context.route('**/api/v1/research/diaries/**', diaries)

    # Not on the sign-in page.
    page.goto(BASE + '/login')
    page.wait_for_timeout(1500)
    expect(page.get_by_role('button', name=L['open'], exact=True)).to_have_count(0)

    # The desktop keeps its own chat: no floating button, and its composer works.
    page.goto(BASE + '/semos/desktop')
    expect(page.locator('[data-page-chat] textarea')).to_be_visible(timeout=30000)
    expect(page.get_by_role('button', name=L['open'], exact=True)).to_have_count(0)

    page.goto(BASE + PAGE)
    button = page.get_by_role('button', name=L['open'], exact=True)
    if not admin:
        page.wait_for_timeout(2000)
        expect(button).to_have_count(0)
        context.close()
        return errors
    expect(button).to_be_visible(timeout=30000)
    composer = page.locator('[data-page-chat] textarea')
    expect(composer).to_be_hidden()
    button.click()
    expect(composer).to_be_visible()

    # /send-page attaches the page to the next message; nothing goes to the agent yet.
    send = page.locator('[data-page-chat]').get_by_role('button', name=L['send'], exact=True)
    composer.fill('/send-page')
    send.click()
    chip = page.get_by_role('button', name=L['remove_page'], exact=True)
    expect(chip).to_be_visible(timeout=30000)
    assert turns == [], turns
    page.screenshot(path=os.path.join(SHOTS, f'page-chat-{locale}-attached.png'))

    # The next message carries the description and the picture; the agent opens a doc window.
    script.append(sse(
        {'type': 'session', 'sessionId': SESSION, 'model': 'default', 'cwd': '/w', 'permissionMode': 'default'},
        {'type': 'page_action', 'requestId': 'r1', 'action': 'open_agent_doc', 'args': {'document_id': DOC_ID}},
        {'type': 'page_action', 'requestId': 'r2', 'action': 'open_agent_doc', 'args': {'document_id': '20261216-98-feature'}},
        {'type': 'page_action', 'requestId': 'r3', 'action': 'open_page', 'args': {'path': 'https://example.com/x'}},
        {'type': 'text', 'text': 'Opened it.'},
        {'type': 'result', 'status': 'completed', 'sessionId': SESSION, 'durationMs': 5, 'numTurns': 1, 'costUsd': 0}))
    composer.fill('what is on this page?')
    send.click()
    expect(chip).to_have_count(0, timeout=30000)
    expect(page.locator('dialog[open]').filter(has_text='Window test doc')).to_be_visible(timeout=30000)
    assert len(turns) == 1, turns
    message = turns[0]['message']
    assert message.startswith('what is on this page?'), message[:200]
    assert PAGE in message, message[:2000]
    image = turns[0].get('image')
    assert image and image['media_type'] == 'image/jpeg', {k: v for k, v in turns[0].items() if k != 'message'}
    raw = base64.b64decode(image['data'])
    assert raw[:3] == b'\xff\xd8\xff', raw[:4]
    with open(os.path.join(SHOTS, f'page-chat-{locale}-sent.jpg'), 'wb') as f:
        f.write(raw)

    for _ in range(50):
        if len(answers) == 3:
            break
        page.wait_for_timeout(200)
    got = dict(answers)
    assert got.get('r1', {}).get('ok') is True, answers
    assert got.get('r2', {}).get('ok') is False, answers
    assert got.get('r3', {}).get('ok') is False, answers
    page.screenshot(path=os.path.join(SHOTS, f'page-chat-{locale}-doc-window.png'))

    # The window moves by its title bar, stays put when clicked, and closes; the chat stays.
    window = page.locator('dialog[open]').filter(has_text='Window test doc')
    title = window.locator('header').first
    box = title.bounding_box()
    page.mouse.move(box['x'] + 100, box['y'] + 10)
    page.mouse.down()
    page.mouse.move(box['x'] + 260, box['y'] + 130, steps=8)
    page.mouse.up()
    moved = title.bounding_box()
    assert abs(moved['x'] - box['x'] - 160) < 4 and abs(moved['y'] - box['y'] - 120) < 4, (box, moved)
    window.locator('article').first.click()
    assert abs(title.bounding_box()['y'] - moved['y']) < 2, 'clicking the window must not move it'
    window.get_by_role('button', name=L['doc_close'], exact=True).first.click()
    expect(window).to_have_count(0)

    # Hide and show again: the conversation is kept.
    page.get_by_role('button', name=L['close'], exact=True).click()
    expect(composer).to_be_hidden()
    page.get_by_role('button', name=L['open'], exact=True).click()
    expect(composer).to_be_visible()

    context.close()
    return errors


with sync_playwright() as p:
    browser = p.chromium.launch()
    problems = []
    for locale in ('en', 'zh-cn'):
        problems += run(browser, locale)
    problems += run(browser, 'en', admin=False)
    browser.close()
    print('page errors:', problems if problems else 'none')
    print('ok')
