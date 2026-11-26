"""Page tabs in the Chat page (OpenSpec open-page-chat-tab), against the local Vite server.

Run from web/: python3 scripts/test-open-page-tab.py
The harness gateway and the Deployment page's APIs are stubbed, so no login,
database or harness is needed. Screenshots go to CHENWEB_TEST_SHOTS (default:
the system temp folder).
"""
import json
import os
import re
import tempfile
from urllib.parse import urlparse
from playwright.sync_api import sync_playwright, expect

BASE = os.environ.get('CHENWEB_TEST_URL', 'http://localhost:5173')
SHOTS = os.environ.get('CHENWEB_TEST_SHOTS', tempfile.gettempdir())
DEPLOY = '/development?view=system-admin&child=sysadmin-system-deployment'
MARKER = '[ChenWeb page context — added automatically]'
SESSION = 'session-abc'

LABELS = {
    'en': {'close_shelf': 'Close context panel', 'send': 'Send', 'assign': 'Assign IDs', 'show': 'Show IDs', 'hide': 'Hide IDs', 'reload': 'Reload page', 'context': 'Page context',
           'chat': 'Chat', 'folder': 'Agents', 'elsewhere': 'My Agents', 'monitor': 'System Monitor', 'other_site': 'Only pages of this site can be opened.'},
    'zh-cn': {'close_shelf': '关闭上下文面板', 'send': '发送', 'assign': '分配 ID', 'show': '显示 ID', 'hide': '隐藏 ID', 'reload': '重新加载页面', 'context': '页面上下文',
              'chat': '对话', 'folder': '智能体', 'elsewhere': '我的智能体', 'monitor': '系统监控', 'other_site': '只能打开本站点的页面。'},
}


def sse(*events):
    return ''.join(f'data: {json.dumps(e)}\n\n' for e in events)


def run(browser, locale, theme):
    L = LABELS[locale]
    context = browser.new_context(viewport={'width': 1920, 'height': 1080})
    context.add_cookies([{'name': 'PARAGLIDE_LOCALE', 'value': locale, 'url': BASE}])
    context.add_init_script(f"localStorage.setItem('chenweb-theme', '{theme}')")
    page = context.new_page()
    errors, turns = [], []
    script = []  # SSE replies for the next turns, in order
    session_routes = []

    def chatter(route):
        path = urlparse(route.request.url).path
        if path.endswith('/settings'):
            route.fulfill(json={'settings': {'agents': ['Claude Code', 'Codex'], 'models': [], 'slashCommands': ['/help']}})
        elif path.endswith('/prompts'):
            route.fulfill(json={'prompts': []})
        elif path.endswith('/slash-commands'):
            route.fulfill(json={'commands': ['/help']})
        elif path.endswith('/sessions'):
            # Hold stored chats until settings have created the harness tab.
            if not session_routes:
                session_routes.append(route)
            else:
                route.fulfill(json={'sessions': [{'id': 'stored-chat', 'title': 'Stored chat'}]})
        else:
            route.fulfill(json={})

    def harness(route):
        path = urlparse(route.request.url).path
        if path.endswith('/models'):
            route.fulfill(json={'models': [{'value': 'default', 'displayName': 'Default', 'description': ''}]})
        elif path.endswith('/turns'):
            turns.append(json.loads(route.request.post_data or '{}'))
            route.fulfill(status=200, headers={'Content-Type': 'text/event-stream'}, body=script.pop(0))
        elif path.endswith('/messages'):
            route.fulfill(json={'messages': [
                {'uuid': 'u1', 'role': 'user', 'parentToolUseId': None,
                 'blocks': [{'type': 'text', 'text': turns[0]['message'] if turns else 'hello'}]},
                {'uuid': 'a1', 'role': 'assistant', 'parentToolUseId': None, 'blocks': [{'type': 'text', 'text': 'Restored answer.'}]},
            ]})
        elif path.endswith('/sessions'):
            route.fulfill(json={'sessions': []})
        else:
            route.fulfill(json={})

    def deployment(route):
        path = urlparse(route.request.url).path
        if path.endswith('/status'):
            route.fulfill(json={'role': 'build', 'kind': '', 'active': None, 'recent': []})
        elif path.endswith('/processes'):
            route.fulfill(json={'processes': [{'id': 'chenweb', 'log_source': 'chenweb', 'active_state': 'active', 'can_restart': True}]})
        else:
            route.fulfill(json={})

    page.on('pageerror', lambda err: errors.append(str(err)))
    context.route('**/api/v1/chatter/**', chatter)
    context.route('**/api/v1/harness-frontend/**', harness)
    context.route('**/api/v1/system-admin/deployment/**', deployment)
    context.route('**/api/v1/system-admin/system-monitor**', lambda r: r.fulfill(json={'sources': [
        {'id': 'chenweb', 'content': '2026-11-25T10:00:00Z started\n2026-11-25T10:00:01Z ready', 'state': 'ok', 'truncated': False, 'restartable': True}]}))
    context.route('**/api/v1/releases**', lambda r: r.fulfill(json={'next_build': '', 'pending': []}))
    context.route('**/api/v1/page-config/**', lambda r: r.fulfill(json={'entries': [], 'hidden': []}))

    page.goto(BASE + '/development?view=chat')
    composer = page.locator('textarea').first
    expect(composer).to_be_visible(timeout=30000)
    send = page.get_by_role('button', name=L['send'], exact=True)

    # Stored (non-harness) conversations arriving after settings must not
    # replace the selected harness's tab and make Send silently do nothing.
    new_session = 'New Session' if locale == 'en' else '新会话'
    expect(page.get_by_role('button', name=new_session, exact=True)).to_have_count(2)
    assert len(session_routes) == 1
    with page.expect_response('**/api/v1/chatter/sessions/stored-chat/dialogs'):
        session_routes[0].fulfill(json={'sessions': [{'id': 'stored-chat', 'title': 'Stored chat'}]})

    # A command for another site is refused and stays in the message box.
    composer.fill('/open-page https://example.com/x')
    send.click()
    expect(page.locator('[data-command-notice]')).to_contain_text(L['other_site'])
    expect(composer).to_have_value('/open-page https://example.com/x')
    assert turns == [], turns

    # Open the Deployment page by command, with a tab name containing spaces.
    composer.fill(f'/open-page {DEPLOY[1:]} Deploy page')
    send.click()
    expect(composer).to_have_value('')
    tab = page.locator('[data-page-tab]:visible')
    expect(tab).to_have_count(1)
    expect(page.get_by_role('button', name=re.compile('Deploy page'))).to_be_visible()
    expect(tab.locator('[data-page-address]')).to_have_text(DEPLOY)
    frame = page.frame_locator('[data-page-tab]:visible iframe')
    # Make room: the Chat page's right panel and the embedded dashboard's side panel.
    page.get_by_role('button', name=L['close_shelf'], exact=True).click()
    frame.get_by_role('button', name=L['close_shelf'], exact=True).first.click(timeout=30000)
    expect(frame.locator('[data-cid="p-1"]')).to_be_visible(timeout=30000)
    expect(frame.locator('[data-cid="r-1"]')).to_be_visible(timeout=30000)
    assert turns == [], 'the command must not reach the harness'

    # Show IDs: badges for page and reusable-component IDs.
    tab.get_by_role('button', name=L['show'], exact=True).click()
    badges = tab.locator('[data-badge]')
    expect(tab.locator('[data-badge="p-1-1"]')).to_be_visible()
    expect(tab.locator('[data-badge="p-1-2"]')).to_be_visible()
    expect(tab.locator('[data-badge="r-1-1"]')).to_be_visible()
    assert badges.count() >= 10, badges.count()
    assert tab.locator('[data-conflict]').count() == 0
    page.screenshot(path=os.path.join(SHOTS, f'open-page-{locale}-{theme}-ids.png'))

    # A badge follows its element when the page scrolls, and goes when scrolled away.
    before = tab.locator('[data-badge="p-1-2"]').bounding_box()
    frame.locator('[data-cid="p-20"]').scroll_into_view_if_needed()
    page.wait_for_timeout(400)
    if tab.locator('[data-badge="p-1-2"]').count():
        after = tab.locator('[data-badge="p-1-2"]').bounding_box()
        assert after['y'] < before['y'], (before, after)
    frame.locator('[data-cid="p-1"]').scroll_into_view_if_needed()
    expect(tab.locator('[data-badge="p-1-2"]')).to_be_visible()

    # Elements covered by the restart dialog lose their badges; the dialog has its own.
    frame.locator('[data-cid="p-22"]').click()
    expect(frame.locator('[data-cid="p-24"]')).to_be_visible()
    expect(tab.locator('[data-badge="p-1-24"]')).to_be_visible()
    covered = frame.locator('body').evaluate('''() => {
        const box = document.querySelector('[data-cid="p-24"]').getBoundingClientRect();
        return [...document.querySelectorAll('[data-cid]')].filter((el) => {
            if (el.closest('[data-cid="p-24"]')) return false;
            const r = el.getBoundingClientRect();
            const x = r.left + r.width / 2, y = r.top + r.height / 2;
            return r.width > 0 && r.left >= box.left && r.right <= box.right && r.top >= box.top && r.bottom <= box.bottom;
        }).map((el) => el.getAttribute('data-cid'));
    }''')
    for cid in covered:
        n = cid.split('-')[1]
        expect(tab.locator(f'[data-badge^="{cid[0]}-1-{n}"]')).to_have_count(0)
    frame.locator('[data-cid="p-25"]').click()
    expect(frame.locator('[data-cid="p-24"]')).to_have_count(0)

    # Click to insert: the ID goes in at the cursor with a trailing space.
    composer.fill('make')
    tab.locator('[data-badge="p-1-2"]').click()
    expect(composer).to_have_value('make p-1-2 ')
    expect(composer).to_be_focused()

    # An edit turn: the message carries the page context, and the page reloads.
    frame.locator('body').evaluate('() => { window.__notReloaded = true; }')
    script.append(sse(
        {'type': 'session', 'sessionId': SESSION, 'model': 'default', 'cwd': '/w', 'permissionMode': 'default'},
        {'type': 'tool_use', 'id': 't1', 'name': 'Edit', 'input': {'file_path': 'deployment-view.svelte'}, 'parentToolUseId': None},
        {'type': 'tool_result', 'toolUseId': 't1', 'isError': False, 'text': 'ok'},
        {'type': 'text', 'text': 'Made it wider.'},
        {'type': 'result', 'status': 'completed', 'sessionId': SESSION, 'durationMs': 5, 'numTurns': 1, 'costUsd': 0}))
    composer.fill('make p-1-2 wider, and what about r-1-7 and p-1-99?')
    send.click()
    strip = tab.locator('[data-conversation-strip]')
    expect(strip).to_contain_text('Made it wider.')
    message = turns[-1]['message']
    assert message.startswith('make p-1-2 wider'), message
    assert MARKER in message, message
    assert 'Page: view=system-admin, child=sysadmin-system-deployment' in message, message
    assert re.search(r'- p-1-2: <button> "[^"]+" at src/lib/components/home3/deployment-view\.svelte:\d+', message), message
    assert re.search(r'- r-1-7: <button> "[^"]*" at src/lib/components/home3/system-monitor-view\.svelte:\d+ \(reusable component\)', message), message
    assert '- p-1-99: not visible on this page' in message, message
    expect(frame.locator('[data-cid="p-1"]')).to_be_visible(timeout=30000)
    page.wait_for_function('''() => {
        const f = document.querySelector('[data-page-tab] iframe');
        return f && f.contentWindow && f.contentWindow.__notReloaded === undefined && f.contentDocument.querySelector('[data-cid="p-1"]');
    }''', timeout=30000)
    details = strip.locator('[data-page-context]')
    expect(details).to_have_count(1)
    expect(details.locator('summary')).to_have_text(L['context'])

    # A question-only turn keeps the page (and an open dialog) as it is.
    expect(frame.locator('[data-cid="p-22"]')).to_be_visible(timeout=30000)
    frame.locator('[data-cid="p-22"]').click()
    expect(frame.locator('[data-cid="p-24"]')).to_be_visible()
    frame.locator('body').evaluate('() => { window.__notReloaded = true; }')
    script.append(sse({'type': 'text', 'text': 'It restarts the process.'},
                      {'type': 'result', 'status': 'completed', 'sessionId': SESSION, 'durationMs': 5, 'numTurns': 1, 'costUsd': 0}))
    composer.fill('what does p-1-24 do?')
    send.click()
    expect(strip).to_contain_text('It restarts the process.')
    assert turns[-1]['session_id'] == SESSION, turns[-1]
    page.wait_for_timeout(500)
    assert frame.locator('body').evaluate('() => window.__notReloaded === true')
    expect(frame.locator('[data-cid="p-24"]')).to_be_visible()
    expect(tab.locator('[data-reload-hint]')).to_have_count(0)

    # A shell-only turn highlights Reload instead of reloading.
    script.append(sse({'type': 'tool_use', 'id': 't2', 'name': 'Bash', 'input': {'command': 'ls'}, 'parentToolUseId': None},
                      {'type': 'text', 'text': 'Listed.'},
                      {'type': 'result', 'status': 'completed', 'sessionId': SESSION, 'durationMs': 5, 'numTurns': 1, 'costUsd': 0}))
    composer.fill('list the files')
    send.click()
    expect(strip).to_contain_text('Listed.')
    expect(tab.locator('[data-reload-hint]')).to_have_count(1)
    assert frame.locator('body').evaluate('() => window.__notReloaded === true')
    frame.locator('[data-cid="p-25"]').click()

    # Navigate inside the tab: the address follows within a second; Back returns.
    frame.get_by_text(L['monitor'], exact=True).first.click()
    expect(tab.locator('[data-page-address]')).to_have_text(re.compile('child=sysadmin-system-monitor'), timeout=3000)
    tab.get_by_role('button', name='Back' if locale == 'en' else '后退', exact=True).click()
    expect(tab.locator('[data-page-address]')).to_have_text(DEPLOY, timeout=3000)

    # Leave through the menu and come back: the page was not reloaded.
    expect(frame.locator('[data-cid="p-1"]')).to_be_visible(timeout=30000)
    frame.locator('body').evaluate('() => { window.__notReloaded = true; }')
    page.locator('nav').get_by_text(L['folder'], exact=True).first.click()
    page.locator('nav').get_by_text(L['elsewhere'], exact=True).first.click()
    expect(page.locator('[data-retained-chat]')).to_be_hidden()
    page.locator('nav').get_by_text(L['chat'], exact=True).first.click()
    expect(page.locator('[data-page-tab]:visible')).to_have_count(1)
    assert frame.locator('body').evaluate('() => window.__notReloaded === true'), 'page tab reloaded after menu navigation'
    page.screenshot(path=os.path.join(SHOTS, f'open-page-{locale}-{theme}-conversation.png'))

    # Browser reload: the tab, its address, Show IDs and its conversation come back.
    page.reload()
    expect(page.locator('[data-page-tab]:visible')).to_have_count(1, timeout=30000)
    tab = page.locator('[data-page-tab]:visible')
    expect(tab.locator('[data-page-address]')).to_have_text(DEPLOY)
    expect(tab.locator('[data-conversation-strip]')).to_contain_text('Restored answer.')
    expect(tab.locator('[data-page-context]')).to_have_count(1)
    expect(tab.get_by_role('button', name=L['hide'], exact=True)).to_be_visible()
    expect(tab.locator('[data-badge="p-1-1"]')).to_be_visible(timeout=30000)

    # Older page: reusable IDs exist, but its own page IDs are missing.
    # Remove only the page attributes to reproduce a pre-ID page without editing source.
    frame.locator('body').evaluate('''() => {
        document.querySelectorAll('[data-cid^="p-"]').forEach(el => el.removeAttribute('data-cid'));
    }''')
    expect(frame.locator('[data-cid^="p-"]')).to_have_count(0)
    expect(frame.locator('[data-cid="r-1"]')).to_be_visible(timeout=30000)
    composer.fill('Keep my unfinished draft')
    script.append(sse({'type': 'text', 'text': 'Assigned missing page IDs.'},
                      {'type': 'result', 'status': 'completed', 'sessionId': SESSION, 'durationMs': 5, 'numTurns': 1, 'costUsd': 0}))
    assign = tab.get_by_role('button', name=L['assign'], exact=True)
    expect(assign).to_be_enabled()
    assert assign.bounding_box()['x'] < tab.get_by_role('button', name=L['hide'], exact=True).bounding_box()['x']
    assign.click()
    expect(tab.locator('[data-conversation-strip]')).to_contain_text('Assigned missing page IDs.')
    expect(composer).to_have_value('Keep my unfinished draft')
    assert turns[-1]['session_id'] == SESSION
    assert 'Assign missing component IDs' in turns[-1]['message']
    assert 'Preserve every existing ID' in turns[-1]['message']
    assert f'Address: {DEPLOY}' in turns[-1]['message']

    # Assignment targets the frame's current child after internal navigation.
    frame.get_by_text(L['monitor'], exact=True).first.click()
    expect(tab.locator('[data-page-address]')).to_have_text(re.compile('child=sysadmin-system-monitor'), timeout=3000)
    script.append(sse({'type': 'text', 'text': 'Existing monitor IDs preserved.'},
                      {'type': 'result', 'status': 'completed', 'sessionId': SESSION, 'durationMs': 5, 'numTurns': 1, 'costUsd': 0}))
    assign.click()
    expect(tab.locator('[data-conversation-strip]')).to_contain_text('Existing monitor IDs preserved.')
    assert 'child=sysadmin-system-monitor' in turns[-1]['message']
    expect(composer).to_have_value('Keep my unfinished draft')

    assert not errors, errors
    context.close()
    print(f'PASS {locale} {theme}')


with sync_playwright() as p:
    browser = p.chromium.launch(headless=True)
    run(browser, 'en', 'light')
    run(browser, 'zh-cn', 'dark')
    browser.close()
