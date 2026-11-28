<script lang="ts">
	// System Admin → LLM → Harness Sessions: one list of every harness's sessions,
	// with filters and BM25 search (openspec change harness-sessions-index). The
	// harnesses keep the sessions; this page reads an index of them.
	import { m } from '$lib/paraglide/messages.js';
	import { onMount, tick } from 'svelte';
	import RefreshCwIcon from '@lucide/svelte/icons/refresh-cw';
	import SearchIcon from '@lucide/svelte/icons/search';
	import FolderOpenIcon from '@lucide/svelte/icons/folder-open';
	import Clock3Icon from '@lucide/svelte/icons/clock-3';
	import MarkdownViewer from '$lib/components/shared-ui/markdown-viewer/markdown-viewer.svelte';
	import {
		deleteFromIndex,
		getIndexedSession,
		getSyncStatus,
		listIndexedSessions,
		startSync,
		type HarnessSyncStatus,
		type IndexedMessage,
		type IndexedSession,
		type SessionDetail,
		type SyncStatus
	} from '$lib/services/harnessSessionsService';
	import { chatOpen } from '$lib/stores/chat-open.svelte';
	import { agentForHarness } from '$lib/services/harnessFrontendService';

	let { darkMode = true, onOpenChat = () => {} }: { darkMode?: boolean; onOpenChat?: () => void } = $props();

	// Chat can run a session only through one of its four harnesses.
	function openInChat() {
		if (!detail) return;
		chatOpen.ask({
			harness: detail.session.harness,
			sessionId: detail.session.session_id,
			title: detail.session.title || detail.session.first_prompt || ''
		});
		onOpenChat();
	}

	const PAGE_SIZE = 50;
	const STATE_KEY = 'harnessSessionsView';

	// What the user entered, restored when they come back through the menu.
	let query = $state('');
	let harness = $state('');
	let provider = $state('');
	let model = $state('');
	let from = $state('');
	let to = $state('');
	let page = $state(0);
	let selected = $state<{ harness: string; id: string; messageIndex?: number } | null>(null);

	let sessions = $state<IndexedSession[]>([]);
	let total = $state(0);
	let loading = $state(true);
	let error = $state<string | null>(null);
	let detail = $state<SessionDetail | null>(null);
	let detailLoading = $state(false);
	let detailError = $state<string | null>(null);
	let status = $state<SyncStatus | null>(null);
	let syncError = $state<string | null>(null);
	let confirmDelete = $state(false);
	let notice = $state<string | null>(null);
	let listEl: HTMLElement | undefined = $state();
	let detailEl: HTMLElement | undefined = $state();
	let poll: ReturnType<typeof setInterval> | undefined;
	let mounted = false;

	let pageCount = $derived(Math.max(1, Math.ceil(total / PAGE_SIZE)));
	let anyRunning = $derived(status?.harnesses.some((h) => h.running) ?? false);

	let pageBg = $derived(darkMode ? '#171B26' : '#F2F4F7');
	let cardBg = $derived(darkMode ? '#1F2333' : '#FFFFFF');
	let surface = $derived(darkMode ? '#252A3A' : '#ECEEF2');
	let border = $derived(darkMode ? '#2D3348' : '#E4E6EB');
	let accent = $derived(darkMode ? '#818CF8' : '#6366F1');
	let accentTint = $derived(darkMode ? 'rgba(129,140,248,0.15)' : 'rgba(99,102,241,0.10)');
	let text = $derived(darkMode ? '#E2E8F0' : '#111827');
	let secondary = $derived(darkMode ? '#94A3B8' : '#6B7280');
	let muted = $derived(darkMode ? '#64748B' : '#9CA3AF');
	let hitBg = $derived(darkMode ? 'rgba(250,204,21,0.28)' : 'rgba(250,204,21,0.45)');

	function remember() {
		if (!mounted) return;
		try {
			sessionStorage.setItem(
				STATE_KEY,
				JSON.stringify({
					query, harness, provider, model, from, to, page, selected,
					listScroll: listEl?.scrollTop ?? 0,
					detailScroll: detailEl?.scrollTop ?? 0
				})
			);
		} catch {
			/* storage is optional */
		}
	}

	function restore(): { listScroll: number; detailScroll: number } {
		try {
			const saved = JSON.parse(sessionStorage.getItem(STATE_KEY) ?? 'null');
			if (saved && typeof saved === 'object') {
				query = String(saved.query ?? '');
				harness = String(saved.harness ?? '');
				provider = String(saved.provider ?? '');
				model = String(saved.model ?? '');
				from = String(saved.from ?? '');
				to = String(saved.to ?? '');
				page = Number(saved.page) || 0;
				selected = saved.selected?.id ? saved.selected : null;
				return { listScroll: Number(saved.listScroll) || 0, detailScroll: Number(saved.detailScroll) || 0 };
			}
		} catch {
			/* nothing to restore */
		}
		return { listScroll: 0, detailScroll: 0 };
	}

	function errorMessage(err: unknown): string {
		return err instanceof Error ? err.message : String(err);
	}

	async function load() {
		loading = true;
		error = null;
		try {
			const result = await listIndexedSessions({
				q: query.trim(),
				harness, provider, model, from, to,
				limit: PAGE_SIZE,
				offset: page * PAGE_SIZE
			});
			sessions = result.sessions;
			total = result.total;
			if (!sessions.length && page > 0 && total > 0) {
				page = Math.max(0, Math.ceil(total / PAGE_SIZE) - 1);
				return load();
			}
		} catch (err) {
			error = errorMessage(err);
		} finally {
			loading = false;
		}
		remember();
	}

	async function loadStatus() {
		try {
			status = await getSyncStatus();
		} catch {
			/* the list reports its own errors */
		}
	}

	async function openSession(h: string, id: string, messageIndex?: number) {
		selected = { harness: h, id, messageIndex };
		confirmDelete = false;
		notice = null;
		detailLoading = true;
		detailError = null;
		try {
			detail = await getIndexedSession(h, id);
		} catch (err) {
			detail = null;
			detailError = errorMessage(err);
		} finally {
			detailLoading = false;
		}
		await tick();
		const target = messageIndex !== undefined ? detailEl?.querySelector(`[data-msg="${messageIndex}"]`) : null;
		if (target) target.scrollIntoView({ block: 'center' });
		remember();
	}

	function search(event?: Event) {
		event?.preventDefault();
		page = 0;
		load();
	}

	function clearFilters() {
		query = harness = provider = model = from = to = '';
		page = 0;
		load();
	}

	function setPage(next: number) {
		page = Math.max(0, Math.min(next, pageCount - 1));
		load();
	}

	async function syncNow() {
		syncError = null;
		try {
			await startSync();
		} catch (err) {
			syncError = errorMessage(err);
			return;
		}
		await loadStatus();
		watchSync();
	}

	// Polls while a sync runs, then refreshes the list once.
	function watchSync() {
		clearInterval(poll);
		poll = setInterval(async () => {
			await loadStatus();
			if (!anyRunning) {
				clearInterval(poll);
				await load();
			}
		}, 2000);
	}

	async function removeFromIndex() {
		if (!selected) return;
		const { harness: h, id } = selected;
		try {
			await deleteFromIndex(h, id);
		} catch (err) {
			detailError = errorMessage(err);
			return;
		}
		selected = null;
		detail = null;
		confirmDelete = false;
		notice = m.hsv_deleted();
		await Promise.all([load(), loadStatus()]);
	}

	function formatTime(ms: number | string | undefined): string {
		if (!ms) return m.hsv_never();
		return new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' }).format(new Date(ms));
	}

	function syncLine(h: HarnessSyncStatus): string {
		const last = h.last_success ?? (h.last_synced_at_ms ? h.last_synced_at_ms : undefined);
		return m.hsv_sync_last({ time: formatTime(last) });
	}

	function roleLabel(role: string): string {
		if (role === 'user') return m.hsv_role_user();
		if (role === 'assistant') return m.hsv_role_assistant();
		return role;
	}

	function toolInput(input: unknown): string {
		try {
			return JSON.stringify(input, null, 2);
		} catch {
			return String(input);
		}
	}

	function blocksOf(message: IndexedMessage) {
		return message.message.blocks ?? [];
	}

	onMount(() => {
		const saved = restore();
		mounted = true;
		(async () => {
			await Promise.all([load(), loadStatus()]);
			await tick();
			if (listEl) listEl.scrollTop = saved.listScroll;
			if (selected) {
				await openSession(selected.harness, selected.id, selected.messageIndex);
				if (detailEl && !selected.messageIndex) detailEl.scrollTop = saved.detailScroll;
			}
			if (anyRunning) watchSync();
		})();
		return () => {
			clearInterval(poll);
			remember();
		};
	});
</script>

<div
	class="hsv select-text"
	style="--page-bg:{pageBg}; --card-bg:{cardBg}; --surface:{surface}; --border:{border}; --accent:{accent}; --accent-tint:{accentTint}; --text:{text}; --secondary:{secondary}; --muted:{muted}; --hit:{hitBg};"
>
	<header class="head">
		<div>
			<p class="eyebrow">{m.hsv_eyebrow()}</p>
			<h1>{m.hsv_title()}</h1>
			<p class="intro">{m.hsv_intro()}</p>
		</div>
		<button class="btn" onclick={syncNow} disabled={anyRunning}>
			<RefreshCwIcon size={15} class={anyRunning ? 'spin' : ''} />
			{anyRunning ? m.hsv_syncing() : m.hsv_sync_now()}
		</button>
	</header>

	<p class="notice warn">
		{status && status.retention_days > 0
			? m.hsv_retention_days({ days: status.retention_days })
			: m.hsv_retention_forever()}
	</p>
	{#if syncError}<p class="notice error">{m.hsv_sync_failed({ error: syncError })}</p>{/if}
	{#if notice}<p class="notice ok">{notice}</p>{/if}

	{#if status}
		<ul class="syncs">
			{#each status.harnesses as h (h.harness)}
				<li class:bad={!!h.last_error} title={h.last_error ?? ''}>
					<strong>{h.harness}</strong>
					<span>{m.hsv_sync_indexed({ count: h.sessions })}</span>
					<span>{syncLine(h)}</span>
					{#if h.last_error}<span class="err">{m.hsv_sync_unreachable({ error: h.last_error })}</span>{/if}
				</li>
			{/each}
		</ul>
	{/if}

	<form class="filters" onsubmit={search}>
		<div class="searchbox">
			<SearchIcon size={15} />
			<input type="search" bind:value={query} placeholder={m.hsv_search_placeholder()} aria-label={m.hsv_search_placeholder()} />
		</div>
		<select bind:value={harness} onchange={search} aria-label={m.hsv_all_harnesses()}>
			<option value="">{m.hsv_all_harnesses()}</option>
			{#each status?.harnesses ?? [] as h (h.harness)}<option value={h.harness}>{h.harness}</option>{/each}
		</select>
		<select bind:value={provider} onchange={search} aria-label={m.hsv_all_providers()}>
			<option value="">{m.hsv_all_providers()}</option>
			{#each status?.providers ?? [] as p (p)}<option value={p}>{p === 'unknown' ? m.hsv_provider_unknown() : p}</option>{/each}
		</select>
		<select bind:value={model} onchange={search} aria-label={m.hsv_all_models()}>
			<option value="">{m.hsv_all_models()}</option>
			{#each status?.models ?? [] as md (md)}<option value={md}>{md}</option>{/each}
		</select>
		<label class="date">{m.hsv_from()}<input type="date" bind:value={from} onchange={search} /></label>
		<label class="date">{m.hsv_to()}<input type="date" bind:value={to} onchange={search} /></label>
		<button class="btn primary" type="submit">{m.hsv_search()}</button>
		<button class="btn" type="button" onclick={clearFilters}>{m.hsv_clear_filters()}</button>
	</form>

	{#if error}<p class="notice error">{m.hsv_error_load({ error })}</p>{/if}

	<div class="work">
		<aside class="list" bind:this={listEl} onscroll={remember}>
			<div class="list-head"><span>{m.hsv_total({ total })}</span></div>
			{#if loading && !sessions.length}
				<div class="state">{m.hsv_loading()}</div>
			{:else if !sessions.length}
				<div class="state">{m.hsv_no_sessions()}</div>
			{:else}
				{#each sessions as s (s.harness + '/' + s.session_id)}
					<button
						class="row"
						class:sel={selected?.harness === s.harness && selected?.id === s.session_id}
						onclick={() => openSession(s.harness, s.session_id, s.message_index)}
					>
						<span class="tags">
							<span class="tag">{s.harness}</span>
							<span class="tag prov">{s.provider === 'unknown' ? m.hsv_provider_unknown() : s.provider}</span>
							{#if s.model}<span class="tag mdl">{s.model}</span>{/if}
						</span>
						<span class="title">{s.title || m.hsv_untitled()}</span>
						{#if s.snippet?.length}
							<span class="snip">
								{#each s.snippet as part, i (i)}{#if part.hit}<mark>{part.text}</mark>{:else}{part.text}{/if}{/each}
							</span>
						{/if}
						<span class="meta">
							<Clock3Icon size={12} />{formatTime(s.updated)}
							<span>{m.hsv_messages_count({ count: s.message_count })}</span>
						</span>
					</button>
				{/each}
				{#if total > PAGE_SIZE}
					<div class="pager">
						<button class="btn" onclick={() => setPage(page - 1)} disabled={page === 0}>{m.hsv_prev()}</button>
						<span>{m.hsv_page_of({ page: page + 1, pages: pageCount })}</span>
						<button class="btn" onclick={() => setPage(page + 1)} disabled={page >= pageCount - 1}>{m.hsv_next()}</button>
					</div>
				{/if}
			{/if}
		</aside>

		<section class="detail" bind:this={detailEl} onscroll={remember} aria-live="polite">
			{#if detailLoading}
				<div class="state">{m.hsv_detail_loading()}</div>
			{:else if detailError}
				<div class="state err">{m.hsv_detail_error({ error: detailError })}</div>
			{:else if !detail}
				<div class="state">{m.hsv_select_prompt()}</div>
			{:else}
				<div class="dhead">
					<div>
						<h2>{detail.session.title || m.hsv_untitled()}</h2>
						<code>{detail.session.harness} · {detail.session.session_id}</code>
					</div>
					<div class="facts">
						<span class="tag prov">{detail.session.provider === 'unknown' ? m.hsv_provider_unknown() : detail.session.provider}</span>
						{#if detail.session.model}<span class="tag mdl">{detail.session.model}</span>{/if}
						<span>{m.hsv_turns_count({ count: detail.session.turns })}</span>
						<span>{m.hsv_messages_count({ count: detail.session.message_count })}</span>
						<span><Clock3Icon size={12} /> {formatTime(detail.session.updated)}</span>
					</div>
				</div>
				{#if detail.session.directory}
					<div class="dir"><FolderOpenIcon size={13} />{m.hsv_directory()}: {detail.session.directory}</div>
				{/if}
				{#if detail.session.truncated}<p class="notice warn">{m.hsv_truncated()}</p>{/if}
				<div class="actions">
					{#if agentForHarness(detail.session.harness)}
						<button class="btn" onclick={openInChat}>{m.hsv_open_in_chat()}</button>
					{/if}
					{#if !confirmDelete}
						<button class="btn" onclick={() => (confirmDelete = true)}>{m.hsv_delete_index()}</button>
					{:else}
						<button class="btn danger" onclick={removeFromIndex}>{m.hsv_delete_confirm()}</button>
						<button class="btn" onclick={() => (confirmDelete = false)}>{m.hsv_cancel()}</button>
						<span class="hint">{m.hsv_delete_note()}</span>
					{/if}
				</div>
				{#if !detail.messages.length}
					<div class="state">{m.hsv_empty_session()}</div>
				{/if}
				{#each detail.messages as message (message.index)}
					<article
						class="msg role-{message.role}"
						class:matched={selected?.messageIndex === message.index}
						data-msg={message.index}
					>
						<div class="mlabel">
							<span>{roleLabel(message.role)}</span>
							<span>#{message.index + 1}</span>
						</div>
						{#each blocksOf(message) as block, i (i)}
							{#if block.type === 'text'}
								<MarkdownViewer source={block.text} breaks />
							{:else if block.type === 'tool_use'}
								<details class="tool">
									<summary>{m.hsv_tool_call({ name: block.name })}</summary>
									<pre>{toolInput(block.input)}</pre>
								</details>
							{:else if block.type === 'tool_result'}
								<details class="tool" class:bad={block.isError}>
									<summary>{block.isError ? m.hsv_tool_error() : m.hsv_tool_result()}</summary>
									<pre>{block.text}</pre>
								</details>
							{:else if block.type === 'image'}
								<span class="hint">{m.hsv_image()}</span>
							{/if}
						{/each}
					</article>
				{/each}
			{/if}
		</section>
	</div>
</div>

<style>
	.hsv { height: 100%; min-height: 0; box-sizing: border-box; display: flex; flex-direction: column; gap: 10px; padding: 18px 22px; background: var(--page-bg); color: var(--text); overflow: hidden; }
	.head { display: flex; justify-content: space-between; align-items: flex-start; gap: 16px; }
	.eyebrow { margin: 0; font-size: 11px; letter-spacing: 0.06em; text-transform: uppercase; color: var(--muted); }
	h1 { margin: 2px 0 4px; font-size: 22px; }
	.intro { margin: 0; color: var(--secondary); font-size: 13px; max-width: 70ch; }
	.notice { margin: 0; padding: 8px 12px; border-radius: 8px; font-size: 12.5px; background: var(--surface); color: var(--secondary); }
	.notice.warn { border: 1px solid rgba(245, 158, 11, 0.5); }
	.notice.error { border: 1px solid rgba(239, 68, 68, 0.6); color: #ef4444; }
	.notice.ok { border: 1px solid rgba(34, 197, 94, 0.5); }
	.syncs { display: flex; flex-wrap: wrap; gap: 8px; margin: 0; padding: 0; list-style: none; font-size: 12px; }
	.syncs li { display: flex; gap: 8px; align-items: baseline; padding: 4px 10px; border: 1px solid var(--border); border-radius: 999px; background: var(--card-bg); color: var(--secondary); }
	.syncs li.bad { border-color: rgba(239, 68, 68, 0.6); }
	.syncs strong { color: var(--text); }
	.syncs .err { color: #ef4444; max-width: 32ch; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
	.filters { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; }
	.searchbox { display: flex; align-items: center; gap: 6px; flex: 1 1 260px; padding: 0 10px; border: 1px solid var(--border); border-radius: 8px; background: var(--card-bg); color: var(--muted); }
	.searchbox input { flex: 1; border: 0; outline: 0; background: transparent; color: var(--text); padding: 8px 0; font-size: 13px; }
	select, .date input { border: 1px solid var(--border); border-radius: 8px; background: var(--card-bg); color: var(--text); padding: 7px 8px; font-size: 12.5px; max-width: 220px; }
	.date { display: flex; align-items: center; gap: 6px; font-size: 12px; color: var(--secondary); }
	.btn { display: inline-flex; align-items: center; gap: 6px; border: 1px solid var(--border); border-radius: 8px; background: var(--card-bg); color: var(--text); padding: 7px 12px; font-size: 12.5px; cursor: pointer; }
	.btn:hover:not(:disabled) { border-color: var(--accent); }
	.btn:disabled { opacity: 0.55; cursor: default; }
	.btn.primary { background: var(--accent); border-color: var(--accent); color: #fff; }
	.btn.danger { border-color: #ef4444; color: #ef4444; }
	.work { flex: 1; min-height: 0; display: grid; grid-template-columns: minmax(300px, 400px) 1fr; gap: 12px; }
	.list, .detail { min-height: 0; overflow: auto; border: 1px solid var(--border); border-radius: 12px; background: var(--card-bg); }
	.list-head { position: sticky; top: 0; padding: 8px 12px; font-size: 12px; color: var(--secondary); background: var(--card-bg); border-bottom: 1px solid var(--border); }
	.row { display: flex; flex-direction: column; gap: 4px; width: 100%; text-align: left; padding: 10px 12px; border: 0; border-bottom: 1px solid var(--border); background: transparent; color: var(--text); cursor: pointer; }
	.row:hover { background: var(--surface); }
	.row.sel { background: var(--accent-tint); }
	.tags { display: flex; flex-wrap: wrap; gap: 4px; }
	.tag { padding: 1px 7px; border-radius: 999px; font-size: 11px; background: var(--surface); color: var(--secondary); }
	.tag.prov { background: var(--accent-tint); color: var(--accent); }
	.tag.mdl { font-family: ui-monospace, monospace; }
	.title { font-size: 13.5px; font-weight: 600; overflow: hidden; display: -webkit-box; -webkit-line-clamp: 2; line-clamp: 2; -webkit-box-orient: vertical; }
	.snip { font-size: 12px; color: var(--secondary); overflow: hidden; display: -webkit-box; -webkit-line-clamp: 3; line-clamp: 3; -webkit-box-orient: vertical; }
	mark { background: var(--hit); color: inherit; border-radius: 2px; }
	.meta { display: flex; align-items: center; gap: 8px; font-size: 11.5px; color: var(--muted); }
	.pager { display: flex; justify-content: center; align-items: center; gap: 10px; padding: 10px; font-size: 12px; color: var(--secondary); }
	.state { padding: 24px; text-align: center; color: var(--muted); font-size: 13px; }
	.state.err { color: #ef4444; }
	.detail { padding: 14px 16px; }
	.dhead { display: flex; justify-content: space-between; gap: 12px; align-items: flex-start; flex-wrap: wrap; }
	.dhead h2 { margin: 0 0 2px; font-size: 17px; }
	.dhead code { font-size: 11.5px; color: var(--muted); }
	.facts { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; font-size: 12px; color: var(--secondary); }
	.dir { display: flex; align-items: center; gap: 6px; margin: 8px 0; font-size: 12px; color: var(--secondary); }
	.actions { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; margin: 8px 0 12px; }
	.hint { font-size: 12px; color: var(--muted); }
	.msg { margin: 0 0 10px; padding: 10px 12px; border: 1px solid var(--border); border-radius: 10px; background: var(--surface); }
	.msg.role-user { border-left: 3px solid var(--accent); }
	.msg.matched { outline: 2px solid var(--accent); }
	.mlabel { display: flex; justify-content: space-between; margin-bottom: 6px; font-size: 11px; letter-spacing: 0.05em; text-transform: uppercase; color: var(--muted); }
	.tool { margin: 6px 0; font-size: 12px; }
	.tool summary { cursor: pointer; color: var(--secondary); }
	.tool.bad summary { color: #ef4444; }
	.tool pre { margin: 6px 0 0; padding: 8px; max-height: 320px; overflow: auto; white-space: pre-wrap; word-break: break-word; border-radius: 8px; background: var(--card-bg); font-size: 11.5px; }
	:global(.spin) { animation: hsv-spin 1s linear infinite; }
	@keyframes hsv-spin { to { transform: rotate(360deg); } }
	@media (max-width: 900px) { .work { grid-template-columns: 1fr; } }
</style>
