"""Harness Sessions page (OpenSpec harness-sessions-index), against the local Vite server.

Run from web/: python3 scripts/test-harness-sessions-page.py
The index API is stubbed, so no login, database or gateway is needed. Screenshots
go to CHENWEB_TEST_SHOTS (default: the system temp folder).
"""
import json
import os
import tempfile
from urllib.parse import urlparse, parse_qs
from playwright.sync_api import sync_playwright, expect

BASE = os.environ.get('CHENWEB_TEST_URL', 'http://localhost:5173')
SHOTS = os.environ.get('CHENWEB_TEST_SHOTS', tempfile.gettempdir())
PAGE = '/development?view=system-admin&child=sysadmin-llm-harness-sessions'
OTHER = '/development?view=system-admin&child=sysadmin-llm-chat-sessions'

LABELS = {
    'en': {'title': 'Harness Sessions', 'search': 'Search', 'sync': 'Sync now', 'retention': '90 days', 'delete': 'Delete from index',
           'confirm': 'Confirm: delete from index', 'deleted': 'Removed from the index.', 'select': 'Select a session to read it.',
           'unknown': 'unknown', 'placeholder': 'Search titles and messages', 'tool': 'Tool call: Bash', 'chat': 'Open in Chat'},
    'zh-cn': {'title': 'Harness 会话', 'search': '搜索', 'sync': '立即同步', 'retention': '90 天', 'delete': '从索引中删除',
              'confirm': '确认：从索引中删除', 'deleted': '已从索引中移除。', 'select': '选择一个会话查看内容。',
              'unknown': '未知', 'placeholder': '搜索标题和消息', 'tool': '工具调用：Bash', 'chat': '在聊天中打开'},
}

NOW = 1764100000000
SESSIONS = [
    {'harness': 'claude-code', 'session_id': 'c1', 'title': 'Review the supply agreement', 'first_prompt': 'x', 'provider': 'anthropic', 'model': 'm-a',
     'directory': '/work', 'turns': 2, 'message_count': 3, 'updated': NOW, 'synced_at': NOW, 'truncated': False},
    {'harness': 'pi', 'session_id': 'p1', 'title': '检查合同违约责任', 'first_prompt': 'x', 'provider': 'deepseek', 'model': 'deepseek:m-b',
     'directory': '/work', 'turns': 1, 'message_count': 2, 'updated': NOW - 3600_000, 'synced_at': NOW, 'truncated': False},
    {'harness': 'codex', 'session_id': 'x1', 'title': 'Fix the build', 'first_prompt': 'x', 'provider': 'unknown', 'model': '',
     'directory': '/work', 'turns': 4, 'message_count': 9, 'updated': NOW - 7200_000, 'synced_at': 0, 'truncated': False},
]
MESSAGES = [
    {'index': 0, 'role': 'user', 'message': {'uuid': 'u', 'role': 'user', 'blocks': [{'type': 'text', 'text': 'please run the tests'}]}},
    {'index': 1, 'role': 'assistant', 'message': {'uuid': 'a', 'role': 'assistant', 'blocks': [
        {'type': 'text', 'text': 'Running them **now**.'},
        {'type': 'tool_use', 'id': 't', 'name': 'Bash', 'input': {'command': 'go test ./...'}},
    ]}},
]


def run(browser, locale, theme):
    L = LABELS[locale]
    context = browser.new_context(viewport={'width': 1600, 'height': 1000})
    context.add_cookies([{'name': 'PARAGLIDE_LOCALE', 'value': locale, 'url': BASE}])
    context.add_init_script(f"localStorage.setItem('chenweb-theme', '{theme}')")
    page = context.new_page()
    errors, lists, deletes, syncs = [], [], [], []
    state = {'removed': set(), 'running': False, 'polls': 0, 'offline': False}
    # The dev server's hot-reload socket can fail to open; that is not the page.
    page.on('pageerror', lambda err: errors.append(str(err)) if 'WebSocket' not in str(err) else None)

    def index(route):
        request = route.request
        parsed = urlparse(request.url)
        path = parsed.path.removeprefix('/api/v1/harness-sessions')
        query = {k: v[0] for k, v in parse_qs(parsed.query).items()}
        if path == '' and request.method == 'GET':
            lists.append(query)
            rows = [dict(s) for s in SESSIONS if s['session_id'] not in state['removed'] and (not query.get('harness') or s['harness'] == query['harness'])]
            if query.get('q'):
                rows = [dict(r, snippet=[{'text': '检查合同'}, {'text': '违约', 'hit': True}, {'text': '责任'}], message_index=1) for r in rows if r['harness'] == 'pi']
            route.fulfill(json={'sessions': rows, 'total': len(rows)})
        elif path == '/status':
            if state['running']:
                state['polls'] += 1
                if state['polls'] >= 2:
                    state['running'] = False
            route.fulfill(json={
                'harnesses': [
                    {'harness': 'claude-code', 'running': state['running'], 'listed': 3, 'synced': 1, 'failed': 0, 'sessions': 1, 'last_synced_at_ms': NOW},
                    {'harness': 'pi', 'running': False, 'listed': 0, 'synced': 0, 'failed': 0, 'sessions': 1, 'last_error': 'pi gateway unreachable'},
                ],
                'retention_days': 90, 'providers': ['anthropic', 'deepseek', 'unknown'], 'models': ['deepseek:m-b', 'm-a']})
        elif path == '/sync':
            syncs.append(request.post_data)
            state['running'], state['polls'] = True, 0
            route.fulfill(status=202, json={'status': 'started'})
        elif request.method == 'DELETE':
            deletes.append(path)
            state['removed'].add(path.rsplit('/', 1)[1])
            route.fulfill(json={'status': 'deleted_from_index'})
        elif request.method == 'GET':
            sid = path.rsplit('/', 1)[1]
            session = next(s for s in SESSIONS if s['session_id'] == sid)
            route.fulfill(json={'session': session, 'messages': MESSAGES})
        else:
            route.fulfill(status=404, json={'error': 'nope'})

    context.route('**/api/v1/harness-sessions**', index)
    opened = []

    def frontend(route):
        url = route.request.url
        if state['offline']:
            route.fulfill(status=503, json={'error': 'restarting'})
            return
        if '/messages' in url:
            opened.append(url)
            route.fulfill(json={'messages': [{'uuid': 'u', 'role': 'user', 'parentToolUseId': None, 'blocks': [{'type': 'text', 'text': '\n\n'.join(f'History line {i}' for i in range(100))}]}]})
        elif '/sessions' in url:
            route.fulfill(json={'sessions': [{'sessionId': 'c2', 'title': 'Second conversation', 'lastModified': NOW, 'live': False}]})
        elif '/models' in url:
            route.fulfill(json={'models': []})
        else:
            route.fulfill(json={})

    context.route('**/api/v1/harness-frontend/**', frontend)
    def chatter(route):
        if state['offline']:
            route.fulfill(status=503, json={'error': 'restarting'})
        elif route.request.url.endswith('/settings'):
            route.fulfill(json={'settings': {'agents': ['Claude Code', 'Codex', 'pi'], 'models': []}})
        elif route.request.url.endswith('/sessions'):
            route.fulfill(json={'sessions': []})
        else:
            route.fulfill(json={'prompts': [], 'commands': [], 'dialogs': []})
    context.route('**/api/v1/chatter/**', chatter)
    context.route('**/api/v1/page-config/**', lambda r: r.fulfill(json={'entries': [], 'hidden': []}))
    context.route('**/api/v1/releases**', lambda r: r.fulfill(json={'next_build': '', 'pending': []}))

    page.goto(BASE + PAGE)
    expect(page.get_by_role('heading', name=L['title'], exact=True)).to_be_visible(timeout=30000)
    expect(page.get_by_text(L['retention'], exact=False).first).to_be_visible()
    rows = page.locator('button.row')
    expect(rows).to_have_count(3)
    expect(page.get_by_text(L['select'])).to_be_visible()
    # Providers: known ones by name, an unknown one in the user's language.
    expect(rows.nth(2)).to_contain_text(L['unknown'])
    # A gateway that could not be reached is flagged without hiding the others.
    expect(page.locator('.syncs li.bad')).to_have_count(1)
    # Text on the page can be selected (frontend rule).
    assert page.evaluate("getComputedStyle(document.querySelector('.hsv')).userSelect") != 'none'

    # Open a session: messages render, a tool call is collapsed.
    rows.nth(0).click()
    expect(page.locator('article.msg')).to_have_count(2)
    expect(page.locator('details.tool summary')).to_have_text(L['tool'])
    expect(page.locator('details.tool pre')).not_to_be_visible()
    expect(page.locator('article.msg strong')).to_have_text('now')

    # Open in Chat: the Chat page opens and loads this session through its harness.
    page.get_by_role('button', name=L['chat'], exact=True).click()
    expect(page.locator('[data-retained-chat]')).to_be_visible(timeout=15000)
    expect(page.locator('[data-session-harness]')).to_have_text(
        'Harness: Claude Code' if locale == 'en' else 'Harness：Claude Code')
    expect(page.locator('[data-session-harness]')).to_be_visible()
    page.screenshot(path=os.path.join(SHOTS, f'harness-chat-{locale}-{theme}.png'))
    page.wait_for_timeout(1500)
    assert any('/claude-code/sessions/c1/messages' in u for u in opened), opened
    # The harness stays visible when leaving Chat and returning through the menu.
    page.get_by_role('button', name=L['title'], exact=True).click()
    expect(page.get_by_role('heading', name=L['title'], exact=True)).to_be_visible()
    page.get_by_role('button', name='Chat' if locale == 'en' else '对话', exact=True).click()
    expect(page.locator('[data-session-harness]')).to_be_visible()
    expect(page.locator('[data-session-harness]')).to_have_attribute('data-session-harness', 'claude-code')

    # Both open conversations, the active tab, draft and reading position survive reload.
    sessions_label = 'Sessions' if locale == 'en' else '会话'
    page.get_by_role('button', name=sessions_label, exact=True).click()
    page.get_by_role('menuitem', name='Second conversation', exact=False).click()
    page.get_by_role('button', name='Review the supply agreement', exact=True).click()
    composer = page.locator('textarea').first
    composer.fill('Draft to keep across restart')
    pane = page.locator('[data-chat-conversation]')
    pane.evaluate('(el) => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(() => { el.scrollTop = 350; el.dispatchEvent(new Event("scroll")); resolve(); })))')
    page.wait_for_timeout(100)
    page.reload()
    expect(page.locator('[data-session-harness]')).to_have_text(
        'Harness: Claude Code' if locale == 'en' else 'Harness：Claude Code')
    expect(composer).to_have_value('Draft to keep across restart')
    expect(page.get_by_role('button', name='Second conversation', exact=True)).to_be_visible()
    expect(page.get_by_role('button', name='Review the supply agreement', exact=True)).to_have_attribute('aria-pressed', 'true')
    expect(pane).to_contain_text('History line 99')
    page.wait_for_timeout(200)
    assert abs(pane.evaluate('(el) => el.scrollTop') - 350) < 2, page.evaluate('({top: document.querySelector("[data-chat-conversation]").scrollTop, saved: sessionStorage.getItem("chenweb.chat.view.v1:anonymous")})')

    # Refresh during backend downtime retains references and drafts; recovery reloads history.
    state['offline'] = True
    page.reload()
    expect(composer).to_have_value('Draft to keep across restart')
    expect(page.locator('[data-session-harness]')).to_be_visible()
    expect(page.get_by_role('button', name='Second conversation', exact=True)).to_be_visible()
    state['offline'] = False
    page.reload()
    expect(pane).to_contain_text('History line 99')
    expect(composer).to_have_value('Draft to keep across restart')
    # Closing a tab updates the saved set rather than resurrecting it on refresh.
    page.get_by_role('button', name='Second conversation', exact=True).locator('svg').click()
    page.reload()
    expect(page.get_by_role('button', name='Second conversation', exact=True)).to_have_count(0)
    expect(page.get_by_role('button', name='Review the supply agreement', exact=True)).to_have_attribute('aria-pressed', 'true')

    page.goto(BASE + PAGE)
    expect(page.get_by_role('heading', name=L['title'], exact=True)).to_be_visible(timeout=30000)
    rows.nth(0).click()
    expect(page.locator('article.msg')).to_have_count(2)

    # Search: the query reaches the API, the hit is highlighted, the matched message is marked.
    box = page.get_by_placeholder(L['placeholder'])
    box.fill('违约')
    page.get_by_role('button', name=L['search'], exact=True).click()
    expect(rows).to_have_count(1)
    assert lists[-1].get('q') == '违约', lists[-1]
    expect(rows.first.locator('mark')).to_have_text('违约')
    rows.first.click()
    expect(page.locator('article.msg.matched')).to_have_count(1)
    assert page.locator('article.msg.matched').get_attribute('data-msg') == '1'
    page.screenshot(path=os.path.join(SHOTS, f'harness-sessions-{locale}-{theme}-search.png'))

    # Filters and leave-and-return: state survives navigating away and back.
    harness_filter = page.locator('select').first
    harness_filter.select_option('pi')
    expect(rows).to_have_count(1)
    assert lists[-1].get('harness') == 'pi', lists[-1]
    page.goto(BASE + OTHER)
    page.goto(BASE + PAGE)
    expect(page.get_by_role('heading', name=L['title'], exact=True)).to_be_visible(timeout=30000)
    expect(box).to_have_value('违约')
    expect(page.locator('select').first).to_have_value('pi')
    expect(page.locator('article.msg.matched')).to_have_count(1)

    # Delete from the index needs a second click and removes only the index row.
    page.get_by_role('button', name=L['delete'], exact=True).click()
    expect(page.get_by_role('button', name=L['confirm'], exact=True)).to_be_visible()
    page.get_by_role('button', name=L['confirm'], exact=True).click()
    expect(page.get_by_text(L['deleted'])).to_be_visible()
    assert deletes == ['/pi/p1'], deletes
    expect(page.get_by_text(L['select'])).to_be_visible()

    # Sync now starts a sync and the button is busy until the status says it finished.
    page.get_by_role('button', name='Clear filters' if locale == 'en' else '清除筛选').click()
    expect(rows).to_have_count(2)
    page.get_by_role('button', name=L['sync'], exact=True).click()
    expect(page.locator('button.btn[disabled]')).to_have_count(1)
    expect(page.get_by_role('button', name=L['sync'], exact=True)).to_be_enabled(timeout=15000)
    assert syncs == ['{}'], syncs
    page.screenshot(path=os.path.join(SHOTS, f'harness-sessions-{locale}-{theme}-final.png'))

    assert not errors, errors
    context.close()


with sync_playwright() as p:
    browser = p.chromium.launch()
    for locale, theme in (('en', 'dark'), ('zh-cn', 'light')):
        run(browser, locale, theme)
        print('ok', locale, theme)
    browser.close()
