<script lang="ts">
	import { onMount, tick } from 'svelte';
	import { m } from '$lib/paraglide/messages.js';
	import { getLocale } from '$lib/paraglide/runtime';
	import GlobeIcon from '@lucide/svelte/icons/globe';
	import RefreshCwIcon from '@lucide/svelte/icons/refresh-cw';
	import { listKnowledgeStores, type KnowledgeStoreRecord } from '$lib/services/kbService';
	import {
		CRAWL_STATE_KEY,
		crawlStateKey,
		crawlStates,
		crawlURLs,
		restoreCrawlState,
		createCrawlJob,
		getCrawlConfig,
		getCrawlJob,
		listCrawlJobs,
		listCrawlSites,
		addCrawlSite,
		setCrawlSiteActive,
		NotCollectableError,
		type NotCollectableMatch,
		type CrawlSite,
		type CrawlSiteRestriction,
		type CrawlConfig,
		type CrawlDetail,
		type CrawlDraft,
		type CrawlJob,
		type CrawlState
	} from './crawl-client';

	let { darkMode = true }: { darkMode?: boolean } = $props();
	let draft = $state<CrawlDraft>(restoreCrawlState(null));
	let stores = $state<KnowledgeStoreRecord[]>([]);
	let jobs = $state<CrawlJob[]>([]);
	let detail = $state<CrawlDetail | null>(null);
	let config = $state<CrawlConfig>({ available: false, can_submit: false, max_urls: 200 });
	let loading = $state(true);
	let detailLoading = $state(false);
	let submitting = $state(false);
	let error = $state('');
	let notice = $state('');
	let viewport: HTMLDivElement;
	let jobsViewport: HTMLDivElement;
	let detailViewport = $state<HTMLDivElement>();
	let mounted = false;
	let stateKey: string | null = null;
	let disposed = false;
	let detailRequest = 0;
	let loadRequest = 0;
	// Addresses on not-collectable sites, waiting for the user's decision.
	let askMatches = $state<NotCollectableMatch[]>([]);
	let askDialog = $state<HTMLDialogElement>();
	let askURLs: string[] = [];
	// Site lists (administrators).
	let sites = $state<CrawlSite[]>([]);
	let sitesLoaded = $state(false);
	let sitesBusy = $state(false);
	let sitesError = $state('');
	let siteFilter = $state<'all' | CrawlSiteRestriction>('all');
	let showSwitchedOff = $state(false);
	let newSite = $state({
		host: '',
		restriction: 'not_collectable' as CrawlSiteRestriction,
		reason: 'legal' as 'legal' | 'admin',
		note: ''
	});
	let shownSites = $derived(
		sites.filter(
			(site) =>
				(siteFilter === 'all' || site.restriction === siteFilter) &&
				(showSwitchedOff || site.is_active)
		)
	);
	let enteredURLs = $derived(crawlURLs(draft.urls));
	let writableStores = $derived(
		stores.filter((store) => store.accessible && store.status === 'active')
	);
	let canSubmit = $derived(
		config.available &&
			config.can_submit &&
			!loading &&
			!submitting &&
			draft.storeId !== null &&
			writableStores.some((store) => store.id === draft.storeId) &&
			enteredURLs.length > 0 &&
			enteredURLs.length <= config.max_urls
	);
	let shownPages = $derived(
		detail?.urls.filter((url) => draft.outcome === 'all' || url.state === draft.outcome) ?? []
	);
	let colors = $derived(
		darkMode
			? '--bg:#151b27;--panel:#1c2433;--line:#344155;--text:#e2e8f0;--muted:#a3b2c8;--accent:#5eead4;--tint:#153b3c;--warn:#fcd34d'
			: '--bg:#f5f7f9;--panel:#fff;--line:#d7dee7;--text:#182334;--muted:#536479;--accent:#0f766e;--tint:#e0f2ee;--warn:#92400e'
	);

	function remember() {
		if (!mounted || !stateKey) return;
		try {
			sessionStorage.setItem(stateKey, JSON.stringify(draft));
		} catch {
			/* Browser storage is optional. */
		}
	}
	$effect(() => {
		JSON.stringify(draft);
		remember();
	});

	function label(state: string): string {
		switch (state) {
			case 'pending':
				return m.crawl_pending();
			case 'running':
				return m.crawl_running();
			case 'completed':
				return m.crawl_completed();
			case 'collected':
				return m.crawl_collected();
			case 'unchanged':
				return m.crawl_unchanged();
			case 'rejected':
				return m.crawl_rejected();
			case 'robots_blocked':
				return m.crawl_robots_blocked();
			default:
				return m.crawl_failed();
		}
	}
	function date(value: string) {
		return new Date(value).toLocaleString(getLocale());
	}
	function storeName(id: number) {
		return stores.find((store) => store.id === id)?.name ?? String(id);
	}

	async function selectJob(id: number, keepScroll = false) {
		draft.selectedId = id;
		if (!keepScroll) {
			draft.detailScrollTop = 0;
			draft.outcome = 'all';
		}
		const sequence = ++detailRequest;
		detailLoading = true;
		try {
			const result = await getCrawlJob(id);
			if (disposed || sequence !== detailRequest) return;
			detail = result;
			detailLoading = false;
			await tick();
			if (disposed || sequence !== detailRequest) return;
			if (detailViewport) detailViewport.scrollTop = draft.detailScrollTop;
		} catch (err) {
			if (!disposed && sequence === detailRequest) {
				detail = null;
				error =
					err instanceof Error && err.message
						? err.message
						: m.crawl_request_failed() + ' (MID-20261207-29)';
			}
		} finally {
			if (!disposed && sequence === detailRequest) detailLoading = false;
		}
	}

	async function load() {
		const sequence = ++loadRequest;
		loading = true;
		error = '';
		try {
			const [settings, storeList, jobList] = await Promise.all([
				getCrawlConfig(),
				listKnowledgeStores(),
				listCrawlJobs()
			]);
			if (disposed || sequence !== loadRequest) return;
			const nextKey = crawlStateKey(settings.user_id);
			if (stateKey !== nextKey) {
				detailRequest++;
				detailLoading = false;
				detail = null;
				notice = '';
				draft = restoreCrawlState(null);
				try {
					if (nextKey) draft = restoreCrawlState(sessionStorage.getItem(nextKey));
				} catch {
					/* Browser storage is optional. */
				}
				stateKey = nextKey;
			}
			config = settings;
			stores = storeList.results ?? [];
			jobs = jobList;
			if (draft.selectedId !== null) await selectJob(draft.selectedId, true);
			if (disposed || sequence !== loadRequest) return;
			loading = false;
			await tick();
			if (viewport) viewport.scrollTop = draft.scrollTop;
			if (jobsViewport) jobsViewport.scrollTop = draft.jobsScrollTop;
		} catch (err) {
			if (!disposed && sequence === loadRequest)
				error =
					err instanceof Error && err.message
						? err.message
						: m.crawl_request_failed() + ' (MID-20261207-75)';
		} finally {
			if (!disposed && sequence === loadRequest) loading = false;
		}
	}

	async function submit(urls: string[] = enteredURLs, confirmed = false) {
		if (!canSubmit || draft.storeId === null) return;
		submitting = true;
		error = '';
		notice = '';
		try {
			const id = await createCrawlJob(draft.storeId, urls, confirmed);
			if (disposed) return;
			draft.urls = '';
			draft.selectedId = id;
			notice = m.crawl_submitted({ id }) + ' (MID-20261207-91)';
			await load();
		} catch (err) {
			if (disposed) return;
			if (err instanceof NotCollectableError) {
				askURLs = urls;
				askMatches = err.matches;
				return;
			}
			error =
				err instanceof Error && err.message
					? err.message
					: m.crawl_request_failed() + ' (MID-20261207-98)';
		} finally {
			if (!disposed) submitting = false;
		}
	}

	function decideNotCollectable(choice: 'anyway' | 'remove' | 'cancel') {
		const listed = new Set(askMatches.map((match) => match.url));
		askMatches = [];
		askDialog?.close();
		if (choice === 'anyway') void submit(askURLs, true);
		if (choice === 'remove') {
			const rest = askURLs.filter((url) => !listed.has(url));
			if (rest.length === 0) {
				notice = m.crawl_nothing_left() + ' (MID-20261208-48)';
				return;
			}
			draft.urls = rest.join('\n');
			void submit(rest, true);
		}
	}

	$effect(() => {
		if (askDialog && askMatches.length > 0 && !askDialog.open) askDialog.showModal();
	});

	function reasonLabel(reason: string): string {
		switch (reason) {
			case 'unreachable':
				return m.crawl_reason_unreachable();
			case 'refused':
				return m.crawl_reason_refused();
			case 'legal':
				return m.crawl_reason_legal();
			case 'robots':
				return m.crawl_reason_robots();
			default:
				return m.crawl_reason_admin();
		}
	}

	function listLabel(restriction: CrawlSiteRestriction): string {
		return restriction === 'blocked_in_china'
			? m.crawl_list_blocked_in_china()
			: m.crawl_list_not_collectable();
	}

	function shortTime(value: string): string {
		const time = new Date(value);
		return Number.isNaN(time.getTime()) ? '' : time.toLocaleString(getLocale());
	}

	async function loadSites() {
		sitesBusy = true;
		sitesError = '';
		try {
			sites = await listCrawlSites();
			sitesLoaded = true;
		} catch (err) {
			sitesError =
				err instanceof Error && err.message
					? err.message
					: m.crawl_request_failed() + ' (MID-20261208-96)';
		} finally {
			sitesBusy = false;
		}
	}

	async function saveSite() {
		if (!newSite.host.trim()) return;
		sitesBusy = true;
		sitesError = '';
		try {
			const saved = await addCrawlSite(
				newSite.host.trim(),
				newSite.restriction,
				newSite.reason,
				newSite.note
			);
			sites = [saved, ...sites.filter((site) => site.id !== saved.id)];
			newSite.host = '';
			newSite.note = '';
		} catch (err) {
			sitesError =
				err instanceof Error && err.message
					? err.message
					: m.crawl_request_failed() + ' (MID-20261208-20)';
		} finally {
			sitesBusy = false;
		}
	}

	async function switchSite(site: CrawlSite) {
		sitesBusy = true;
		sitesError = '';
		try {
			const saved = await setCrawlSiteActive(site.id, !site.is_active);
			sites = sites.map((entry) => (entry.id === saved.id ? saved : entry));
		} catch (err) {
			sitesError =
				err instanceof Error && err.message
					? err.message
					: m.crawl_request_failed() + ' (MID-20261208-36)';
		} finally {
			sitesBusy = false;
		}
	}

	onMount(() => {
		try {
			sessionStorage.removeItem(CRAWL_STATE_KEY);
		} catch {
			/* Browser storage is optional. */
		}
		mounted = true;
		void load();
		return () => {
			remember();
			disposed = true;
			mounted = false;
			detailRequest++;
			loadRequest++;
		};
	});
</script>

<div
	class="crawler select-text"
	class:light={!darkMode}
	style={colors}
	bind:this={viewport}
	onscroll={() => {
		draft.scrollTop = viewport.scrollTop;
	}}
>
	<header>
		<div class="heading">
			<GlobeIcon size={22} />
			<div>
				<h1>{m.crawl_title()}</h1>
				<p>{m.crawl_description()}</p>
			</div>
		</div>
		<button type="button" class="refresh" onclick={load} disabled={loading || submitting}
			><RefreshCwIcon size={15} />{m.crawl_refresh()}</button
		>
	</header>
	{#if error}<p class="message error" role="alert">{error}</p>{/if}
	{#if notice}<p class="message" role="status">{notice}</p>{/if}
	{#if !loading && !config.available}<p class="message unavailable" role="status">
			{m.crawl_unavailable({ loc: '(MID-20261207-46)' })}
		</p>{/if}
	<section class="intake" aria-label={m.crawl_new_job()}>
		<form
			onsubmit={(event) => {
				event.preventDefault();
				void submit();
			}}
		>
			<div class="form-heading">
				<h2>{m.crawl_new_job()}</h2>
				<span class="badge">{m.crawl_selected_pages()}</span>
			</div>
			<label for="crawl-store">{m.crawl_store()}</label>
			<select id="crawl-store" bind:value={draft.storeId} disabled={loading || submitting}>
				<option value={null}>{m.crawl_choose_store()}</option>
				{#each writableStores as store (store.id)}<option value={store.id}>{store.name}</option
					>{/each}
			</select>
			{#if !loading && writableStores.length === 0}<p class="hint">{m.crawl_no_stores()}</p>{/if}
			<label for="crawl-urls">{m.crawl_urls()}</label>
			<textarea
				id="crawl-urls"
				bind:value={draft.urls}
				disabled={submitting}
				rows="6"
				spellcheck="false"
				placeholder={m.crawl_urls_placeholder()}
			></textarea>
			<div class="input-footer">
				<span class:over-limit={enteredURLs.length > config.max_urls}
					>{m.crawl_url_count({ count: enteredURLs.length, limit: config.max_urls })}</span
				><span>{m.crawl_public_only()}</span>
			</div>
			<label class="robots"
				><input type="checkbox" checked disabled />{m.crawl_robots_enabled()}</label
			>
			<div class="submit-row">
				<p>{m.crawl_admin_only()}</p>
				<button class="primary" type="submit" disabled={!canSubmit}
					>{submitting ? m.crawl_submitting() : m.crawl_submit()}</button
				>
			</div>
		</form>
	</section>
	<section class="history" aria-label={m.crawl_jobs()}>
		<div class="jobs-column">
			<h2>{m.crawl_jobs()}</h2>
			<div
				class="job-list"
				bind:this={jobsViewport}
				onscroll={() => {
					draft.jobsScrollTop = jobsViewport.scrollTop;
				}}
				aria-busy={loading}
			>
				{#if loading && jobs.length === 0}<p class="empty">{m.crawl_loading()}</p>
				{:else if jobs.length === 0}<p class="empty">{m.crawl_no_jobs()}</p>
				{:else}{#each jobs as job (job.id)}
						<button
							class="job"
							class:selected={draft.selectedId === job.id}
							type="button"
							onclick={() => selectJob(job.id)}
							aria-pressed={draft.selectedId === job.id}
						>
							<span class="job-top"
								><strong>{m.crawl_job_number({ id: job.id })}</strong><span class="badge"
									>{label(job.status)}</span
								></span
							>
							<span class="store">{storeName(job.knowledge_store_id)}</span><time
								datetime={job.created_at}>{date(job.created_at)}</time
							>
						</button>
					{/each}{/if}
			</div>
		</div>
		<div class="details-column">
			<h2>{m.crawl_job_details()}</h2>
			{#if detailLoading}<p class="empty" role="status">{m.crawl_loading()}</p>
			{:else if detail}
				<div class="detail-heading">
					<strong>{m.crawl_job_number({ id: detail.job.id })}</strong><span
						>{storeName(detail.job.knowledge_store_id)}</span
					>
				</div>
				<div class="counts" aria-label={m.crawl_outcomes()}>
					{#each crawlStates as state}<span class="count"
							><b>{detail.counts[state] ?? 0}</b>{label(state)}</span
						>{/each}
				</div>
				<label class="filter" for="crawl-outcome"
					>{m.crawl_outcomes()}<select id="crawl-outcome" bind:value={draft.outcome}
						><option value="all">{m.crawl_all_outcomes()}</option
						>{#each crawlStates as state}<option value={state}>{label(state)}</option
							>{/each}</select
					></label
				>
				<div
					class="outcomes"
					bind:this={detailViewport}
					onscroll={(e) => {
						draft.detailScrollTop = e.currentTarget.scrollTop;
					}}
				>
					{#each shownPages as item (item.canonical_url)}
						<article class="outcome">
							<div class="outcome-header">
								<span class="badge">{label(item.state)}</span>{#if item.input_id}<a
										href={`/home3/inputs?record_id=${item.input_id}`}
										>{m.crawl_open_document({ id: item.input_id })}</a
									>{/if}
							</div>
							<p class="url">{item.requested_url}</p>
 {#each (item.requested_urls ?? []).slice(1) as alias}<p class="url">{alias}</p>{/each}
							{#if item.canonical_url !== item.requested_url}<p class="url canonical">
									{item.canonical_url}
								</p>{/if}{#if item.reason}<p class="reason">{item.reason}</p>{/if}
						</article>
					{:else}<p class="empty">{m.crawl_no_outcomes()}</p>{/each}
				</div>
			{:else}<p class="empty">{m.crawl_select_job()}</p>{/if}
		</div>
	</section>
	{#if config.can_submit}
		<details
			class="sites"
			ontoggle={(event) => {
				if (event.currentTarget.open && !sitesLoaded) void loadSites();
			}}
		>
			<summary><h2>{m.crawl_sites_title()}</h2></summary>
			<p class="hint">{m.crawl_sites_description()}</p>
			{#if sitesError}<p class="message error" role="alert">{sitesError}</p>{/if}
			<form
				class="site-form"
				onsubmit={(event) => {
					event.preventDefault();
					void saveSite();
				}}
			>
				<input
					aria-label={m.crawl_site_host()}
					placeholder={m.crawl_site_host_placeholder()}
					bind:value={newSite.host}
					disabled={sitesBusy}
				/>
				<select aria-label={m.crawl_site_list()} bind:value={newSite.restriction} disabled={sitesBusy}>
					<option value="not_collectable">{m.crawl_list_not_collectable()}</option>
					<option value="blocked_in_china">{m.crawl_list_blocked_in_china()}</option>
				</select>
				<select aria-label={m.crawl_site_reason()} bind:value={newSite.reason} disabled={sitesBusy}>
					<option value="legal">{m.crawl_reason_legal()}</option>
					<option value="admin">{m.crawl_reason_admin()}</option>
				</select>
				<input
					aria-label={m.crawl_site_note()}
					placeholder={m.crawl_site_note()}
					bind:value={newSite.note}
					disabled={sitesBusy}
				/>
				<button class="primary" type="submit" disabled={sitesBusy || !newSite.host.trim()}
					>{m.crawl_site_add()}</button
				>
			</form>
			<div class="site-filters">
				<select aria-label={m.crawl_site_list()} bind:value={siteFilter}>
					<option value="all">{m.crawl_sites_all_lists()}</option>
					<option value="not_collectable">{m.crawl_list_not_collectable()}</option>
					<option value="blocked_in_china">{m.crawl_list_blocked_in_china()}</option>
				</select>
				<label class="filter"
					><input type="checkbox" bind:checked={showSwitchedOff} />{m.crawl_sites_show_off()}</label
				>
			</div>
			{#if !sitesLoaded && sitesBusy}<p class="empty">{m.crawl_loading()}</p>
			{:else if shownSites.length === 0}<p class="empty">{m.crawl_sites_empty()}</p>
			{:else}
				<table>
					<thead
						><tr
							><th>{m.crawl_site_host()}</th><th>{m.crawl_site_list()}</th><th
								>{m.crawl_site_reason()}</th
							><th>{m.crawl_site_source()}</th><th>{m.crawl_site_changed()}</th><th></th></tr
						></thead
					>
					<tbody>
						{#each shownSites as site (site.id)}
							<tr class:off={!site.is_active}>
								<td
									><strong>{site.host}</strong>{#if site.note}<span class="note">{site.note}</span
										>{/if}</td
								>
								<td>{listLabel(site.restriction)}</td>
								<td>{reasonLabel(site.reason)}</td>
								<td
									>{site.origin === 'admin' ? m.crawl_site_origin_admin() : m.crawl_site_origin_learned()}
									<span class="note">{site.learned_by}</span></td
								>
								<td>{shortTime(site.update_time)}</td>
								<td
									><button type="button" disabled={sitesBusy} onclick={() => switchSite(site)}
										>{site.is_active ? m.crawl_site_switch_off() : m.crawl_site_switch_on()}</button
									></td
								>
							</tr>
						{/each}
					</tbody>
				</table>
			{/if}
		</details>
	{/if}
	<dialog
		class="ask"
		bind:this={askDialog}
		aria-labelledby="crawl-ask-title"
		oncancel={() => decideNotCollectable('cancel')}
	>
		<h2 id="crawl-ask-title">{m.crawl_ask_title()}</h2>
		<p>{m.crawl_ask_body({ count: askMatches.length })}</p>
		<ul>
			{#each askMatches as match (match.url)}
				<li>
					<span class="url">{match.url}</span>
					<span class="note"
						>{reasonLabel(match.reason)}{#if match.note}: {match.note}{/if} · {shortTime(
							match.update_time
						)}</span
					>
				</li>
			{/each}
		</ul>
		<div class="ask-actions">
			<button type="button" onclick={() => decideNotCollectable('cancel')}>{m.crawl_ask_cancel()}</button>
			<button type="button" onclick={() => decideNotCollectable('remove')}>{m.crawl_ask_remove()}</button>
			<button type="button" class="primary" onclick={() => decideNotCollectable('anyway')}
				>{m.crawl_ask_anyway()}</button
			>
		</div>
	</dialog>
</div>

<style>
	.crawler {
		height: 100%;
		overflow: auto;
		background: var(--bg);
		color: var(--text);
		padding: 24px;
		scrollbar-width: thin;
		font-size: 13px;
	}
	header,
	.heading,
	.refresh,
	.form-heading,
	.input-footer,
	.submit-row,
	.job-top,
	.outcome-header,
	.detail-heading {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
	}
	header {
		margin-bottom: 22px;
	}
	.heading {
		justify-content: flex-start;
		align-items: flex-start;
	}
	.heading :global(svg) {
		color: var(--accent);
		margin-top: 5px;
		flex-shrink: 0;
	}
	h1 {
		font-size: 23px;
		letter-spacing: -0.6px;
		font-weight: 650;
		margin: 0;
	}
	h2 {
		font-size: 14px;
		font-weight: 650;
		margin: 0;
	}
	header p {
		color: var(--muted);
		margin: 5px 0 0;
		max-width: 630px;
		line-height: 1.6;
	}
	button {
		cursor: pointer;
	}
	button:disabled {
		cursor: not-allowed;
		opacity: 0.5;
	}
	button,
	input,
	textarea,
	select {
		font: inherit;
	}
	button,
	textarea,
	select {
		border: 1px solid var(--line);
		border-radius: 7px;
		background: var(--panel);
		color: var(--text);
	}
	button {
		padding: 8px 12px;
	}
	button:hover:not(:disabled) {
		border-color: var(--accent);
	}
	button:focus-visible,
	textarea:focus-visible,
	select:focus-visible {
		outline: 2px solid var(--accent);
		outline-offset: 2px;
	}
	.refresh {
		flex-shrink: 0;
		justify-content: center;
	}
	.intake,
	.history {
		background: var(--panel);
		border: 1px solid var(--line);
		border-radius: 10px;
	}
	.intake {
		padding: 20px;
		margin-bottom: 24px;
	}
	.form-heading {
		margin-bottom: 16px;
	}
	.badge {
		font-size: 11px;
		padding: 3px 7px;
		line-height: 1.4;
		background: var(--tint);
		color: var(--accent);
		border-radius: 4px;
	}
	label:not(.robots):not(.filter) {
		display: block;
		font-size: 12px;
		font-weight: 600;
		margin: 15px 0 7px;
	}
	select {
		padding: 9px 10px;
		min-width: 200px;
	}
	textarea {
		display: block;
		padding: 11px;
		resize: vertical;
		width: 100%;
		line-height: 1.7;
		font-family: ui-monospace, monospace;
		min-height: 110px;
	}
	.input-footer {
		color: var(--muted);
		font-size: 11px;
		margin-top: 7px;
	}
	.over-limit {
		color: var(--warn);
	}
	.hint {
		color: var(--muted);
		margin-top: 8px;
	}
	.robots {
		display: flex;
		align-items: center;
		gap: 8px;
		margin-top: 16px;
		font-size: 12px;
	}
	.robots input {
		accent-color: var(--accent);
	}
	.submit-row {
		margin-top: 18px;
		border-top: 1px solid var(--line);
		padding-top: 15px;
	}
	.submit-row p {
		color: var(--muted);
		font-size: 12px;
		margin: 0;
	}
	.primary {
		background: var(--accent);
		border-color: var(--accent);
		color: var(--bg);
		font-weight: 650;
		min-width: 140px;
	}
	.light .primary {
		color: white;
	}
	.message {
		padding: 12px 15px;
		border-radius: 7px;
		background: var(--tint);
		margin-bottom: 16px;
		line-height: 1.6;
	}
	.unavailable {
		border-left: 3px solid var(--warn);
		color: var(--warn);
	}
	.error {
		border-left: 3px solid #ef4444;
	}
	.history {
		display: grid;
		grid-template-columns: minmax(210px, 29%) minmax(0, 1fr);
		min-height: 360px;
	}
	.jobs-column,
	.details-column {
		padding: 18px;
		min-width: 0;
	}
	.jobs-column {
		border-right: 1px solid var(--line);
	}
	.job-list {
		margin-top: 15px;
		max-height: 600px;
		overflow: auto;
		scrollbar-width: thin;
	}
	.job {
		display: block;
		text-align: left;
		width: 100%;
		padding: 12px;
		margin-bottom: 8px;
	}
	.job.selected {
		border-color: var(--accent);
		background: var(--tint);
	}
	.job-top {
		gap: 8px;
	}
	.job-top strong {
		font-size: 12px;
	}
	.store,
	time {
		display: block;
		font-size: 11px;
		color: var(--muted);
		margin-top: 7px;
	}
	.detail-heading {
		margin-top: 18px;
		font-size: 12px;
	}
	.detail-heading > span {
		color: var(--muted);
	}
	.counts {
		display: flex;
		gap: 8px;
		flex-wrap: wrap;
		margin: 16px 0;
	}
	.count {
		border: 1px solid var(--line);
		border-radius: 5px;
		padding: 8px;
		font-size: 10px;
		color: var(--muted);
		display: flex;
		gap: 5px;
		align-items: center;
	}
	.count b {
		color: var(--text);
		font-size: 16px;
		font-variant-numeric: tabular-nums;
	}
	.filter {
		font-size: 11px;
		display: flex;
		align-items: center;
		gap: 12px;
		padding-bottom: 13px;
	}
	.filter select {
		min-width: 0;
		padding: 6px 8px;
		font-size: 11px;
	}
	.outcomes {
		max-height: 520px;
		overflow: auto;
		scrollbar-width: thin;
	}
	.outcome {
		padding: 14px 0;
		border-top: 1px solid var(--line);
	}
	.outcome-header {
		font-size: 11px;
	}
	.outcome a {
		color: var(--accent);
		text-decoration: underline;
		text-underline-offset: 3px;
	}
	.url {
		overflow-wrap: anywhere;
		line-height: 1.6;
		font-family: ui-monospace, monospace;
		font-size: 11px;
		margin: 8px 0 0;
	}
	.canonical,
	.reason {
		color: var(--muted);
	}
	.reason {
		font-size: 11px;
		line-height: 1.6;
		margin: 8px 0 0;
	}
	.empty {
		padding: 28px 6px;
		color: var(--muted);
		font-size: 12px;
		line-height: 1.7;
	}
	@media (max-width: 900px) {
		.crawler {
			padding: 16px;
		}
		.history {
			grid-template-columns: 1fr;
		}
		.jobs-column {
			border-right: 0;
			border-bottom: 1px solid var(--line);
		}
		.job-list {
			max-height: 240px;
		}
		.input-footer {
			align-items: flex-start;
			flex-direction: column;
		}
		.submit-row {
			align-items: flex-start;
			flex-direction: column;
		}
		header {
			align-items: flex-start;
		}
		h1 {
			font-size: 21px;
		}
	}
	.sites {
		background: var(--panel);
		border: 1px solid var(--line);
		border-radius: 10px;
		padding: 16px 20px;
		margin-top: 24px;
	}
	.sites summary {
		cursor: pointer;
		list-style: revert;
	}
	.sites summary h2 {
		display: inline;
	}
	.site-form,
	.site-filters {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 8px;
		margin: 14px 0;
	}
	.site-form input {
		padding: 9px 10px;
		flex: 1 1 180px;
	}
	.sites table {
		width: 100%;
		border-collapse: collapse;
	}
	.sites th,
	.sites td {
		text-align: left;
		padding: 7px 8px;
		border-top: 1px solid var(--line);
		vertical-align: top;
	}
	.sites th {
		font-size: 11px;
		color: var(--muted);
		font-weight: 600;
	}
	.sites tr.off td {
		color: var(--muted);
	}
	.note {
		display: block;
		color: var(--muted);
		font-size: 11px;
	}
	.ask {
		background: var(--panel);
		color: var(--text);
		border: 1px solid var(--line);
		border-radius: 10px;
		padding: 20px;
		max-width: 560px;
	}
	.ask::backdrop {
		background: rgb(0 0 0 / 0.45);
	}
	.ask ul {
		margin: 12px 0;
		padding-left: 18px;
		max-height: 260px;
		overflow: auto;
	}
	.ask li {
		margin-bottom: 8px;
		word-break: break-all;
	}
	.ask-actions {
		display: flex;
		justify-content: flex-end;
		gap: 8px;
	}
</style>
