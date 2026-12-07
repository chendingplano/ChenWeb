<script lang="ts">
	import { onMount } from 'svelte';
	import { m } from '$lib/paraglide/messages.js';
	import {
		getAnalyzeImagesConfig,
		saveAnalyzeImagesConfig
	} from '$lib/services/kbService';

	let { darkMode = true }: { darkMode?: boolean } = $props();

	const INCLUDE_TYPE_ORDER = ['image', 'table-image', 'equation-image'] as const;
	const CONFIG_KEYS = [
		'ANALYZE_IMAGES_MODEL_NAME',
		'ANALYZE_IMAGES_PROMPT',
		'ANALYZE_IMAGES_CONCURRENCY',
		'ANALYZE_IMAGES_TIMEOUT',
		'ANALYZE_IMAGES_MAX_BYTES',
		'ANALYZE_IMAGES_REASONING'
	] as const;

	let values = $state<Record<string, string>>({});
	let savedValues = $state<Record<string, string>>({});
	let inherited = $state<Record<string, string>>({});
	let models = $state<string[]>([]);
	let prompts = $state<string[]>([]);

	let loading = $state(true);
	let loaded = $state(false);
	let saving = $state(false);
	let errorMessage = $state('');
	let saved = $state(false);

	function normalizeMap(raw: Record<string, string>): Record<string, string> {
		const out: Record<string, string> = {};
		for (const key of CONFIG_KEYS) {
			const v = (raw[key] ?? '').trim();
			if (v !== '') {
				out[key] = v;
			}
		}
		return out;
	}

	let hasChanges = $derived(
		JSON.stringify(normalizeMap(values)) !== JSON.stringify(normalizeMap(savedValues))
	);

	let effectiveModel = $derived(
		(values.ANALYZE_IMAGES_MODEL_NAME ?? '').trim() ||
			(inherited.ANALYZE_IMAGES_MODEL_NAME ?? '').trim()
	);
	let effectivePrompt = $derived(
		(values.ANALYZE_IMAGES_PROMPT ?? '').trim() ||
			(inherited.ANALYZE_IMAGES_PROMPT ?? '').trim()
	);

	let maxBytesPreview = $derived.by(() => {
		const raw =
			(values.ANALYZE_IMAGES_MAX_BYTES ?? '').trim() ||
			(inherited.ANALYZE_IMAGES_MAX_BYTES ?? '').trim();
		const parsed = Number(raw);
		if (!Number.isFinite(parsed) || parsed <= 0) return '';
		return `${(parsed / (1024 * 1024)).toFixed(1)} MiB`;
	});

	function setField(key: string, value: string) {
		values = { ...values, [key]: value };
		saved = false;
		errorMessage = '';
	}

	function resetChanges() {
		values = { ...savedValues };
		saved = false;
		errorMessage = '';
	}

	function includeTypeLabel(typeKey: string): string {
		if (typeKey === 'image') return m.analyze_images_config_type_image();
		if (typeKey === 'table-image') return m.analyze_images_config_type_table();
		return m.analyze_images_config_type_equation();
	}

	function includeTypeDesc(typeKey: string): string {
		if (typeKey === 'image') return m.analyze_images_config_type_image_desc();
		if (typeKey === 'table-image') return m.analyze_images_config_type_table_desc();
		return m.analyze_images_config_type_equation_desc();
	}

	async function load() {
		loading = true;
		errorMessage = '';
		try {
			const data = await getAnalyzeImagesConfig();
			const normalized = normalizeMap(data.config);
			values = { ...normalized };
			savedValues = { ...normalized };
			inherited = data.inherited;
			models = data.models;
			prompts = data.prompts;
			loaded = true;
		} catch (err) {
			errorMessage =
				err instanceof Error && err.message
					? err.message
					: m.analyze_images_config_load_error();
		} finally {
			loading = false;
		}
	}

	async function save() {
		saving = true;
		errorMessage = '';
		saved = false;
		try {
			const payload = normalizeMap(values);
			const persisted = await saveAnalyzeImagesConfig(payload);
			const normalized = normalizeMap(persisted);
			values = { ...normalized };
			savedValues = { ...normalized };
			saved = true;
		} catch (err) {
			errorMessage =
				err instanceof Error && err.message
					? err.message
					: m.analyze_images_config_save_error();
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
		<h1>{m.analyze_images_config_title()}</h1>
		<p class="intro">{m.analyze_images_config_intro()}</p>
	</header>

	{#if errorMessage}
		<div class="notice error" role="alert">
			<span>{errorMessage}</span>
			{#if !loaded}
				<button type="button" class="btn-secondary" onclick={load}>
					{m.doc_proc_defaults_retry()}
				</button>
			{/if}
		</div>
	{/if}

	{#if saved}
		<div class="notice success" role="status">{m.analyze_images_config_saved()}</div>
	{/if}

	{#if loading}
		<p class="muted">{m.analyze_images_config_loading()}</p>
	{:else if loaded}
		{#if !effectiveModel || !effectivePrompt}
			<div class="notice warn" role="status">
				{#if !effectiveModel && !effectivePrompt}
					{m.analyze_images_config_missing_both_warn()}
				{:else if !effectiveModel}
					{m.analyze_images_config_missing_model_warn()}
				{:else}
					{m.analyze_images_config_missing_prompt_warn()}
				{/if}
			</div>
		{/if}

		<form
			onsubmit={(event) => {
				event.preventDefault();
				void save();
			}}
		>
			<section class="card">
				<div class="section-head">
					<div>
						<h2>{m.analyze_images_config_model_section()}</h2>
						<p class="help">{m.analyze_images_config_model_section_help()}</p>
					</div>
				</div>

				<div class="fields">
					<div class="field">
						<label for="ai-model">{m.analyze_images_config_model_label()}</label>
						<select
							id="ai-model"
							value={values.ANALYZE_IMAGES_MODEL_NAME ?? ''}
							onchange={(e) =>
								setField('ANALYZE_IMAGES_MODEL_NAME', e.currentTarget.value)}
						>
							<option value="">
								{inherited.ANALYZE_IMAGES_MODEL_NAME
									? m.analyze_images_config_inherit_value({
											value: inherited.ANALYZE_IMAGES_MODEL_NAME
										})
									: m.analyze_images_config_inherit_unset()}
							</option>
							{#if values.ANALYZE_IMAGES_MODEL_NAME && !models.includes(values.ANALYZE_IMAGES_MODEL_NAME)}
								<option value={values.ANALYZE_IMAGES_MODEL_NAME}>
									{values.ANALYZE_IMAGES_MODEL_NAME}
								</option>
							{/if}
							{#each models as modelName (modelName)}
								<option value={modelName}>{modelName}</option>
							{/each}
						</select>
						<p class="field-hint">
							<code>ANALYZE_IMAGES_MODEL_NAME</code> — {m.analyze_images_config_model_hint()}
						</p>
					</div>

					<div class="field">
						<label for="ai-prompt">{m.analyze_images_config_prompt_label()}</label>
						<select
							id="ai-prompt"
							value={values.ANALYZE_IMAGES_PROMPT ?? ''}
							onchange={(e) => setField('ANALYZE_IMAGES_PROMPT', e.currentTarget.value)}
						>
							<option value="">
								{inherited.ANALYZE_IMAGES_PROMPT
									? m.analyze_images_config_inherit_value({
											value: inherited.ANALYZE_IMAGES_PROMPT
										})
									: m.analyze_images_config_inherit_unset()}
							</option>
							{#if values.ANALYZE_IMAGES_PROMPT && !prompts.includes(values.ANALYZE_IMAGES_PROMPT)}
								<option value={values.ANALYZE_IMAGES_PROMPT}>
									{values.ANALYZE_IMAGES_PROMPT}
								</option>
							{/if}
							{#each prompts as promptName (promptName)}
								<option value={promptName}>{promptName}</option>
							{/each}
						</select>
						<p class="field-hint">
							<code>ANALYZE_IMAGES_PROMPT</code> — {m.analyze_images_config_prompt_hint()}
						</p>
					</div>

					<div class="field">
						<label for="ai-reasoning">{m.analyze_images_config_reasoning_label()}</label>
						<select
							id="ai-reasoning"
							value={values.ANALYZE_IMAGES_REASONING ?? ''}
							onchange={(e) =>
								setField('ANALYZE_IMAGES_REASONING', e.currentTarget.value)}
						>
							<option value="">
								{m.analyze_images_config_inherit_value({
									value: inherited.ANALYZE_IMAGES_REASONING || 'off'
								})}
							</option>
							<option value="off">{m.analyze_images_config_reasoning_off()}</option>
							<option value="on">{m.analyze_images_config_reasoning_on()}</option>
						</select>
						<p class="field-hint">
							<code>ANALYZE_IMAGES_REASONING</code> — {m.analyze_images_config_reasoning_hint()}
						</p>
					</div>
				</div>
			</section>

			<section class="card">
				<div class="section-head">
					<div>
						<h2>{m.analyze_images_config_runtime_section()}</h2>
						<p class="help">{m.analyze_images_config_runtime_section_help()}</p>
					</div>
				</div>

				<div class="include-types-block">
					<div class="include-types-head">
						<div>
							<span class="field-title">{m.analyze_images_config_include_types_label()}</span>
							<p class="field-hint">
								<code>ANALYZE_IMAGES_INCLUDE_TYPES</code> — {m.analyze_images_config_include_types_hint()}
							</p>
						</div>
					</div>

					<div class="type-grid">
						{#each INCLUDE_TYPE_ORDER as typeKey (typeKey)}
							<div class="type-card type-active">
								<div class="type-meta">
									<div class="type-title-row">
										<span class="type-label">{includeTypeLabel(typeKey)}</span>
										<code class="type-code">{typeKey}</code>
									</div>
									<span class="type-desc">{includeTypeDesc(typeKey)}</span>
								</div>
							</div>
						{/each}
					</div>
				</div>

				<div class="fields">
					<div class="field">
						<label for="ai-concurrency">{m.analyze_images_config_concurrency_label()}</label>
						<input
							id="ai-concurrency"
							type="number"
							min="1"
							step="1"
							value={values.ANALYZE_IMAGES_CONCURRENCY ?? ''}
							placeholder={m.analyze_images_config_inherit_value({
								value: inherited.ANALYZE_IMAGES_CONCURRENCY || '4'
							})}
							oninput={(e) =>
								setField('ANALYZE_IMAGES_CONCURRENCY', e.currentTarget.value)}
						/>
						<p class="field-hint">
							<code>ANALYZE_IMAGES_CONCURRENCY</code> — {m.analyze_images_config_concurrency_hint()}
						</p>
					</div>

					<div class="field">
						<label for="ai-timeout">{m.analyze_images_config_timeout_label()}</label>
						<input
							id="ai-timeout"
							type="text"
							value={values.ANALYZE_IMAGES_TIMEOUT ?? ''}
							placeholder={m.analyze_images_config_inherit_value({
								value: inherited.ANALYZE_IMAGES_TIMEOUT || '90s'
							})}
							oninput={(e) => setField('ANALYZE_IMAGES_TIMEOUT', e.currentTarget.value)}
						/>
						<p class="field-hint">
							<code>ANALYZE_IMAGES_TIMEOUT</code> — {m.analyze_images_config_timeout_hint()}
						</p>
					</div>

					<div class="field">
						<label for="ai-max-bytes">
							{m.analyze_images_config_max_bytes_label()}
							{#if maxBytesPreview}
								<span class="size-pill">{maxBytesPreview}</span>
							{/if}
						</label>
						<input
							id="ai-max-bytes"
							type="number"
							min="1"
							step="1"
							value={values.ANALYZE_IMAGES_MAX_BYTES ?? ''}
							placeholder={m.analyze_images_config_inherit_value({
								value: inherited.ANALYZE_IMAGES_MAX_BYTES || '20971520'
							})}
							oninput={(e) => setField('ANALYZE_IMAGES_MAX_BYTES', e.currentTarget.value)}
						/>
						<p class="field-hint">
							<code>ANALYZE_IMAGES_MAX_BYTES</code> — {m.analyze_images_config_max_bytes_hint()}
						</p>
					</div>
				</div>
			</section>

			<footer class="footer">
				<p class="help">{m.analyze_images_config_footer_note()}</p>
				<div class="footer-actions">
					<button
						type="button"
						class="btn-secondary"
						onclick={resetChanges}
						disabled={!hasChanges || saving}
					>
						{m.doc_proc_defaults_reset()}
					</button>
					<button type="submit" class="btn-primary" disabled={!hasChanges || saving}>
						{saving ? m.doc_proc_defaults_saving() : m.doc_proc_defaults_save()}
					</button>
				</div>
			</footer>
		</form>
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
		--warn: #fbbf24;
		--error: #f87171;
		color: var(--text);
		box-sizing: border-box;
		width: 100%;
		max-width: 1040px;
		margin: 0 auto;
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
		--warn: #d97706;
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
	.fields {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(270px, 1fr));
		gap: 18px;
	}
	.field {
		display: flex;
		flex-direction: column;
		gap: 6px;
	}
	.field label,
	.field-title {
		display: inline-flex;
		align-items: center;
		gap: 8px;
		font-size: 13px;
		font-weight: 600;
		color: var(--text);
	}
	.field input,
	.field select {
		box-sizing: border-box;
		width: 100%;
		padding: 9px 11px;
		background: var(--surface);
		color: var(--text);
		border: 1px solid var(--border);
		border-radius: 8px;
		font-size: 13px;
	}
	.field input:focus,
	.field select:focus {
		outline: 2px solid color-mix(in srgb, var(--accent) 45%, transparent);
		border-color: var(--accent);
	}
	.field-hint {
		color: var(--muted);
		font-size: 11.5px;
		line-height: 1.45;
		margin: 0;
	}
	.field-hint code,
	.type-code {
		font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
		font-size: 11px;
		color: var(--muted);
	}
	.size-pill {
		font-size: 11px;
		font-weight: 500;
		color: var(--accent);
		background: var(--accent-tint);
		border-radius: 999px;
		padding: 1px 8px;
	}
	.include-types-block {
		margin-bottom: 20px;
		padding-bottom: 18px;
		border-bottom: 1px solid var(--border);
	}
	.include-types-head {
		display: flex;
		flex-wrap: wrap;
		align-items: flex-start;
		justify-content: space-between;
		gap: 10px;
		margin-bottom: 12px;
	}
	.type-grid {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(240px, 1fr));
		gap: 10px;
	}
	.type-card {
		display: flex;
		align-items: flex-start;
		gap: 10px;
		background: var(--surface);
		border: 1px solid var(--border);
		border-radius: 8px;
		padding: 11px 12px;
	}
	.type-card.type-active {
		border-color: color-mix(in srgb, var(--accent) 55%, var(--border));
		background: var(--accent-tint);
	}
	.type-meta {
		display: flex;
		flex-direction: column;
		gap: 3px;
		min-width: 0;
	}
	.type-title-row {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 6px;
	}
	.type-label {
		font-size: 13px;
		font-weight: 600;
		color: var(--text);
	}
	.type-desc {
		font-size: 11.5px;
		line-height: 1.4;
		color: var(--muted);
	}
	.footer {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 16px;
		margin-top: 8px;
	}
	.footer-actions {
		display: flex;
		flex-wrap: wrap;
		gap: 8px;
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
	.notice.warn {
		border: 1px solid color-mix(in srgb, var(--warn) 55%, transparent);
		background: color-mix(in srgb, var(--warn) 10%, transparent);
		color: var(--warn);
	}
	.notice.error {
		border: 1px solid color-mix(in srgb, var(--error) 55%, transparent);
		background: color-mix(in srgb, var(--error) 10%, transparent);
		color: var(--error);
	}
</style>
