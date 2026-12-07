<script lang="ts">
	import { onMount } from 'svelte';
	import { m } from '$lib/paraglide/messages.js';
	import {
		getKbFrontendConfig,
		saveDocProcessorDefaults,
		type KbFrontendConfig
	} from '$lib/services/kbService';

	let { darkMode = true }: { darkMode?: boolean } = $props();

	let availableProcessors = $state<string[]>([]);
	let mandatoryProcessors = $state<string[]>([]);
	let visibleSet = $state<Record<string, boolean>>({});
	let defaultSet = $state<Record<string, boolean>>({});
	let savedRequired = $state<string[]>([]);
	let savedDefaults = $state<string[]>([]);

	let loading = $state(true);
	let saving = $state(false);
	let errorMessage = $state('');
	let saved = $state(false);

	let processorLabels: Record<string, string> = $derived({
		blocking: m.doc_processor_dashboard_name_blocking(),
		static_analyzer: m.doc_processor_dashboard_name_static_analyzer(),
		chunking: m.doc_processor_dashboard_name_chunking(),
		extract_doc_metadata: m.doc_processor_dashboard_name_extract_doc_metadata(),
		generate_scene_blocks: m.doc_processor_dashboard_name_generate_scene_blocks(),
		extract_metrics: m.doc_processor_dashboard_name_extract_metrics(),
		extract_metrics_simple: m.doc_processor_dashboard_name_extract_metrics_simple(),
		extract_references: m.doc_processor_dashboard_name_extract_references(),
		extract_provisions: m.doc_processor_dashboard_name_extract_provisions(),
		extract_semantic_projections: m.doc_processor_dashboard_name_extract_semantic_projections(),
		extract_entity: m.doc_processor_dashboard_name_extract_entity(),
		extract_relation: m.doc_processor_dashboard_name_extract_relation(),
		extract_products: m.doc_processor_dashboard_name_extract_products(),
		generate_topics: m.doc_processor_dashboard_name_generate_topics(),
		extract_inventory_items: m.doc_processor_dashboard_name_extract_inventory_items(),
		extract_metric_definitions: m.doc_processor_dashboard_name_extract_metric_definitions(),
		extract_test_methods: m.doc_processor_dashboard_name_extract_test_methods(),
		extract_product_structure: m.doc_processor_dashboard_name_extract_product_structure(),
		normalize_assertions: m.doc_processor_dashboard_name_normalize_assertions(),
		associate_semantics: m.doc_processor_dashboard_name_associate_semantics(),
		project_semantics: m.doc_processor_dashboard_name_project_semantics(),
		extract_summaries: m.doc_processor_dashboard_name_extract_summaries(),
		generate_summaries: m.doc_proc_defaults_name_generate_summaries(),
		extract_structured_knowledge: m.doc_proc_defaults_name_extract_structured_knowledge(),
		analyze_images: m.doc_proc_defaults_name_analyze_images()
	});

	function humanizeId(id: string): string {
		return id.replace(/_/g, ' ').replace(/\b\w/g, (c) => c.toUpperCase());
	}

	function labelFor(id: string): string {
		return processorLabels[id] ?? humanizeId(id);
	}

	function normalizeId(id: string): string {
		return id.trim().toLowerCase().replace(/-/g, '_');
	}

	function applyConfig(cfg: KbFrontendConfig) {
		const mandatory = ['blocking', ...(cfg.mandatory_processors ?? []).map(normalizeId)];
		const mandatoryUnique = [...new Set(mandatory)];
		const mandatoryLookup = new Set(mandatoryUnique);

		const req = (cfg.required_processors ?? [])
			.map(normalizeId)
			.filter((id) => id !== '' && !mandatoryLookup.has(id));
		const availSource =
			cfg.available_processors && cfg.available_processors.length > 0
				? cfg.available_processors
				: req;
		const avail = [...new Set([...availSource.map(normalizeId), ...req])].filter(
			(id) => id !== '' && !mandatoryLookup.has(id)
		);

		const reqSet = new Set(req);
		const defaults = (cfg.default_processors ?? [])
			.map(normalizeId)
			.filter((id) => reqSet.has(id));
		const defSet = new Set(defaults);

		mandatoryProcessors = mandatoryUnique;
		availableProcessors = avail;
		savedRequired = avail.filter((id) => reqSet.has(id));
		savedDefaults = avail.filter((id) => defSet.has(id));
		visibleSet = Object.fromEntries(avail.map((id) => [id, reqSet.has(id)]));
		defaultSet = Object.fromEntries(avail.map((id) => [id, defSet.has(id)]));
	}

	let selectedVisible = $derived(availableProcessors.filter((id) => visibleSet[id]));
	let selectedDefaults = $derived(
		availableProcessors.filter((id) => visibleSet[id] && defaultSet[id])
	);

	let hasChanges = $derived(
		JSON.stringify(selectedVisible) !== JSON.stringify(savedRequired) ||
			JSON.stringify(selectedDefaults) !== JSON.stringify(savedDefaults)
	);

	function toggleVisible(id: string, checked: boolean) {
		visibleSet = { ...visibleSet, [id]: checked };
		if (!checked && defaultSet[id]) {
			defaultSet = { ...defaultSet, [id]: false };
		}
		saved = false;
		errorMessage = '';
	}

	function toggleDefault(id: string, checked: boolean) {
		if (checked && !visibleSet[id]) {
			visibleSet = { ...visibleSet, [id]: true };
		}
		defaultSet = { ...defaultSet, [id]: checked };
		saved = false;
		errorMessage = '';
	}

	function showAll() {
		visibleSet = Object.fromEntries(availableProcessors.map((id) => [id, true]));
		saved = false;
		errorMessage = '';
	}

	function hideAll() {
		visibleSet = Object.fromEntries(availableProcessors.map((id) => [id, false]));
		defaultSet = Object.fromEntries(availableProcessors.map((id) => [id, false]));
		saved = false;
		errorMessage = '';
	}

	function clearDefaults() {
		defaultSet = Object.fromEntries(availableProcessors.map((id) => [id, false]));
		saved = false;
		errorMessage = '';
	}

	function resetChanges() {
		const reqSet = new Set(savedRequired);
		const defSet = new Set(savedDefaults);
		visibleSet = Object.fromEntries(availableProcessors.map((id) => [id, reqSet.has(id)]));
		defaultSet = Object.fromEntries(availableProcessors.map((id) => [id, defSet.has(id)]));
		saved = false;
		errorMessage = '';
	}

	async function load() {
		loading = true;
		errorMessage = '';
		try {
			const cfg = await getKbFrontendConfig();
			applyConfig(cfg);
		} catch (err) {
			errorMessage =
				err instanceof Error && err.message
					? err.message
					: m.doc_proc_defaults_load_error();
		} finally {
			loading = false;
		}
	}

	async function save() {
		saving = true;
		errorMessage = '';
		saved = false;
		try {
			const updated = await saveDocProcessorDefaults(selectedVisible, selectedDefaults);
			if (updated) {
				applyConfig(updated);
			} else {
				savedRequired = [...selectedVisible];
				savedDefaults = [...selectedDefaults];
			}
			saved = true;
			window.dispatchEvent(new CustomEvent('kb-doc-processor-config-updated'));
		} catch (err) {
			errorMessage =
				err instanceof Error && err.message
					? err.message
					: m.doc_proc_defaults_save_error();
		} finally {
			saving = false;
		}
	}

	onMount(() => {
		void load();
	});
</script>

<div class:light={!darkMode} class="page select-text">
	<header class="header">
		<p class="eyebrow">{m.doc_proc_defaults_eyebrow()}</p>
		<h1>{m.doc_proc_defaults_title()}</h1>
		<p class="intro">{m.doc_proc_defaults_intro()}</p>
	</header>

	{#if errorMessage}
		<div class="notice error" role="alert">
			<span>{errorMessage}</span>
			{#if availableProcessors.length === 0}
				<button type="button" class="btn-secondary" onclick={load}>
					{m.doc_proc_defaults_retry()}
				</button>
			{/if}
		</div>
	{/if}

	{#if saved}
		<div class="notice success" role="status">{m.doc_proc_defaults_saved()}</div>
	{/if}

	{#if loading}
		<p class="muted">{m.doc_proc_defaults_loading()}</p>
	{:else}
		<section class="card">
			<div class="section-head">
				<div>
					<h2>{m.doc_proc_defaults_mandatory_heading()}</h2>
					<p class="help">{m.doc_proc_defaults_mandatory_help()}</p>
				</div>
			</div>
			<div class="mandatory-grid">
				{#each mandatoryProcessors as id (id)}
					<div class="mandatory-item">
						<div class="proc-identity">
							<span class="proc-label">{labelFor(id)}</span>
							<code class="proc-id">{id}</code>
						</div>
						<span class="badge">{m.doc_processor_dashboard_mandatory()}</span>
					</div>
				{/each}
			</div>
		</section>

		<section class="card">
			<div class="section-head">
				<div>
					<h2>{m.doc_proc_defaults_configurable_heading()}</h2>
					<p class="help">
						{m.doc_proc_defaults_summary({
							visible: selectedVisible.length,
							total: availableProcessors.length,
							defaults: selectedDefaults.length
						})}
					</p>
				</div>
				<div class="actions">
					<button type="button" class="btn-secondary" onclick={showAll}>
						{m.doc_proc_defaults_show_all()}
					</button>
					<button type="button" class="btn-secondary" onclick={hideAll}>
						{m.doc_proc_defaults_hide_all()}
					</button>
					<button type="button" class="btn-secondary" onclick={clearDefaults}>
						{m.doc_proc_defaults_clear_defaults()}
					</button>
				</div>
			</div>

			{#if availableProcessors.length === 0}
				<p class="muted">{m.doc_proc_defaults_empty()}</p>
			{:else}
				<div class="table-wrap">
					<table class="proc-table">
						<thead>
							<tr>
								<th class="col-name">{m.doc_proc_defaults_col_processor()}</th>
								<th class="col-toggle">{m.doc_proc_defaults_col_visible()}</th>
								<th class="col-toggle">{m.doc_proc_defaults_col_default()}</th>
							</tr>
						</thead>
						<tbody>
							{#each availableProcessors as id (id)}
								{@const isVisible = !!visibleSet[id]}
								{@const isDefault = isVisible && !!defaultSet[id]}
								<tr class:row-active={isVisible} class:row-default={isDefault}>
									<td class="col-name">
										<div class="proc-identity">
											<span class="proc-label">{labelFor(id)}</span>
											<code class="proc-id">{id}</code>
										</div>
									</td>
									<td class="col-toggle">
										<label class="toggle-cell">
											<input
												type="checkbox"
												checked={isVisible}
												aria-label={m.doc_proc_defaults_aria_visible({ name: labelFor(id) })}
												onchange={(e) =>
													toggleVisible(id, (e.currentTarget as HTMLInputElement).checked)}
											/>
										</label>
									</td>
									<td class="col-toggle">
										<label class="toggle-cell" class:disabled={!isVisible}>
											<input
												type="checkbox"
												checked={isDefault}
												disabled={!isVisible}
												aria-label={m.doc_proc_defaults_aria_default({ name: labelFor(id) })}
												onchange={(e) =>
													toggleDefault(id, (e.currentTarget as HTMLInputElement).checked)}
											/>
										</label>
									</td>
								</tr>
							{/each}
						</tbody>
					</table>
				</div>
			{/if}
		</section>

		<footer class="footer">
			<p class="help">{m.doc_proc_defaults_footer_note()}</p>
			<div class="footer-actions">
				<button
					type="button"
					class="btn-secondary"
					onclick={resetChanges}
					disabled={!hasChanges || saving}
				>
					{m.doc_proc_defaults_reset()}
				</button>
				<button
					type="button"
					class="btn-primary"
					onclick={save}
					disabled={!hasChanges || saving}
				>
					{saving ? m.doc_proc_defaults_saving() : m.doc_proc_defaults_save()}
				</button>
			</div>
		</footer>
	{/if}
</div>

<style>
	.page {
		--bg: #171b26;
		--card: #1f2333;
		--surface: #252a3a;
		--border: #2d3348;
		--text: #e2e8f0;
		--muted: #94a3b8;
		--accent: #818cf8;
		--accent-tint: rgba(129, 140, 248, 0.14);
		--success: #34d399;
		--error: #f87171;
		color: var(--text);
		max-width: 1040px;
		padding: 28px 32px 48px;
	}
	.page.light {
		--bg: #f8f9fb;
		--card: #ffffff;
		--surface: #f1f3f7;
		--border: #e2e6ee;
		--text: #111827;
		--muted: #6b7280;
		--accent: #6366f1;
		--accent-tint: rgba(99, 102, 241, 0.08);
		--success: #10b981;
		--error: #ef4444;
	}
	.header {
		margin-bottom: 22px;
	}
	.eyebrow {
		color: var(--accent);
		text-transform: uppercase;
		letter-spacing: 0.12em;
		font-size: 11px;
		font-weight: 700;
		margin: 0 0 6px;
	}
	h1 {
		font-size: 24px;
		font-weight: 700;
		margin: 0 0 8px;
	}
	h2 {
		font-size: 16px;
		font-weight: 600;
		margin: 0 0 4px;
	}
	.intro,
	.help,
	.muted {
		color: var(--muted);
		font-size: 13px;
		line-height: 1.5;
		margin: 0;
	}
	.card {
		background: var(--card);
		border: 1px solid var(--border);
		border-radius: 12px;
		padding: 20px 22px;
		margin-bottom: 18px;
	}
	.section-head {
		display: flex;
		flex-wrap: wrap;
		align-items: flex-start;
		justify-content: space-between;
		gap: 12px;
		margin-bottom: 16px;
	}
	.actions,
	.footer-actions {
		display: flex;
		flex-wrap: wrap;
		gap: 8px;
	}
	.mandatory-grid {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(220px, 1fr));
		gap: 10px;
	}
	.mandatory-item {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 10px;
		background: var(--surface);
		border: 1px solid var(--border);
		border-radius: 8px;
		padding: 10px 12px;
		opacity: 0.85;
	}
	.proc-identity {
		display: flex;
		flex-direction: column;
		gap: 2px;
		min-width: 0;
	}
	.proc-label {
		font-size: 13px;
		font-weight: 500;
		color: var(--text);
	}
	.proc-id {
		font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
		font-size: 11px;
		color: var(--muted);
		word-break: break-all;
	}
	.badge {
		font-size: 10px;
		font-weight: 600;
		text-transform: uppercase;
		letter-spacing: 0.05em;
		color: var(--success);
		border: 1px solid color-mix(in srgb, var(--success) 35%, transparent);
		border-radius: 999px;
		padding: 2px 8px;
		white-space: nowrap;
	}
	.table-wrap {
		overflow-x: auto;
	}
	.proc-table {
		width: 100%;
		border-collapse: collapse;
	}
	.proc-table th {
		text-align: left;
		font-size: 11px;
		font-weight: 600;
		text-transform: uppercase;
		letter-spacing: 0.06em;
		color: var(--muted);
		padding: 10px 12px;
		border-bottom: 1px solid var(--border);
	}
	.proc-table td {
		padding: 10px 12px;
		border-bottom: 1px solid var(--border);
		vertical-align: middle;
	}
	.proc-table tbody tr:last-child td {
		border-bottom: 0;
	}
	.proc-table tbody tr.row-default {
		background: var(--accent-tint);
	}
	.col-toggle {
		width: 180px;
		text-align: center !important;
	}
	.toggle-cell {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		padding: 4px 10px;
		cursor: pointer;
	}
	.toggle-cell.disabled {
		opacity: 0.35;
		cursor: not-allowed;
	}
	.toggle-cell input[type='checkbox'] {
		width: 16px;
		height: 16px;
		accent-color: var(--accent);
		cursor: inherit;
	}
	.footer {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 16px;
		margin-top: 8px;
	}
	.btn-primary {
		background: var(--accent);
		color: #ffffff;
		border: 0;
		border-radius: 8px;
		padding: 9px 18px;
		font-size: 13px;
		font-weight: 600;
		cursor: pointer;
	}
	.btn-secondary {
		background: var(--surface);
		color: var(--text);
		border: 1px solid var(--border);
		border-radius: 8px;
		padding: 7px 12px;
		font-size: 12px;
		font-weight: 500;
		cursor: pointer;
	}
	button:disabled {
		opacity: 0.45;
		cursor: not-allowed;
	}
	.notice {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
		padding: 12px 14px;
		border-radius: 8px;
		font-size: 13px;
		margin-bottom: 16px;
	}
	.notice.success {
		border: 1px solid color-mix(in srgb, var(--success) 55%, transparent);
		background: color-mix(in srgb, var(--success) 10%, transparent);
		color: var(--success);
	}
	.notice.error {
		border: 1px solid color-mix(in srgb, var(--error) 55%, transparent);
		background: color-mix(in srgb, var(--error) 10%, transparent);
		color: var(--error);
	}
</style>
