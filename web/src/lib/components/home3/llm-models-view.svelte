<script lang="ts">
	import { m as msg } from '$lib/paraglide/messages.js';
	import { onMount, tick, type Snippet } from 'svelte';
	import LLMModelServer from './llm-model-server.svelte';
	import {
		getModelsTOML,
		upsertModelTOML,
		deleteModelTOML,
		type LLMModelEntry
	} from './llm-models-client';

	let {
		darkMode = true,
		onServerDetailsChange = (_details: Snippet | null) => {}
	}: {
		darkMode?: boolean;
		onServerDetailsChange?: (details: Snippet | null) => void;
	} = $props();

	let models = $state<LLMModelEntry[]>([]);
	let tomlPath = $state('');
	let loading = $state(false);
	let submitting = $state(false);
	let error = $state<string | null>(null);
	let info = $state<string | null>(null);
	let showCreate = $state(false);
	let editingKey = $state<string | null>(null);
	let deletingKey = $state<string | null>(null);
	let selectedKey = $state<string | null>(null);
	let serverModel = $state<LLMModelEntry | null>(null);
	let serverKey = $state<string | null>(null);
	type Column = 'key' | 'model_name' | 'host' | 'base_url' | 'timeout_sec' | 'max_inflight';
	let filters = $state<Record<Column, string>>({ key: '', model_name: '', host: '', base_url: '', timeout_sec: '', max_inflight: '' });
	let sortColumn = $state<Column>('key');
	let sortDirection = $state<'asc' | 'desc'>('asc');
	const columns = $derived([
		{ key: 'key' as const, label: msg.llm_models_key() },
		{ key: 'model_name' as const, label: msg.llm_models_model() },
		{ key: 'host' as const, label: msg.llm_models_host() },
		{ key: 'base_url' as const, label: msg.llm_models_base_url() },
		{ key: 'timeout_sec' as const, label: msg.llm_models_timeout() },
		{ key: 'max_inflight' as const, label: msg.llm_models_inflight() }
	]);
	let visibleModels = $derived.by(() => models.filter((model) =>
		columns.every(({ key }) => String(model[key] ?? '').toLocaleLowerCase().includes(filters[key].trim().toLocaleLowerCase()))
	).sort((a, b) => {
		const left = a[sortColumn];
		const right = b[sortColumn];
		const comparison = typeof left === 'number' && typeof right === 'number'
			? left - right
			: String(left ?? '').localeCompare(String(right ?? ''), undefined, { sensitivity: 'base', numeric: true });
		return sortDirection === 'asc' ? comparison : -comparison;
	}));
	function sortBy(column: Column) {
		if (sortColumn === column) sortDirection = sortDirection === 'asc' ? 'desc' : 'asc';
		else { sortColumn = column; sortDirection = 'asc'; }
	}

	type ModelDraft = Omit<LLMModelEntry, 'key'> & { key: string };

	const emptyDraft = (): ModelDraft => ({
	key: '',
	host: 'cloud',
	model_type: 'llm',
	model_name: '',
	description: '',
	dimension: 0,
	max_chars: 0,
		base_url: '',
		timeout_sec: 120,
		thinking_type: '',
		max_inflight: 16,
		max_requests_per_minute: 500,
		max_tokens_per_minute: 200000,
		token_reserve_per_call: 256
	});

	let draft = $state<ModelDraft>(emptyDraft());
	let editDraft = $state<ModelDraft>(emptyDraft());
	let editDialog = $state<HTMLDialogElement>();
	let drag: { id: number; x: number; y: number } | null = null;
	let restored = $state(false);
	const stateKey = 'llm-models-editor';

	function positionDialog(left: number, top: number) {
		if (!editDialog) return;
		const rect = editDialog.getBoundingClientRect();
		editDialog.style.left = `${Math.max(8, Math.min(left, innerWidth - rect.width - 8))}px`;
		editDialog.style.top = `${Math.max(8, Math.min(top, innerHeight - rect.height - 8))}px`;
	}
	async function openDialog(anchor?: DOMRect) {
		await tick();
		if (!editDialog) return;
		if (!editDialog.open) editDialog.show();
		const rect = editDialog.getBoundingClientRect();
		const left = anchor ? (anchor.left - rect.width - 8 >= 8 ? anchor.left - rect.width - 8 : anchor.right + 8) : 16;
		positionDialog(left, anchor?.top ?? 80);
	}
	function startDrag(e: PointerEvent) {
		if (!editDialog || e.button !== 0 || (e.target as Element).closest('button')) return;
		const rect = editDialog.getBoundingClientRect();
		drag = { id: e.pointerId, x: e.clientX - rect.left, y: e.clientY - rect.top };
		(e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
	}
	function moveDrag(e: PointerEvent) {
		if (drag?.id === e.pointerId) positionDialog(e.clientX - drag.x, e.clientY - drag.y);
	}
	function closeEdit() { editingKey = null; }
	$effect(() => {
		if (!restored) return;
		sessionStorage.setItem(stateKey, JSON.stringify({ editingKey, editDraft, showCreate, draft, filters, sortColumn, sortDirection, selectedKey, serverKey }));
	});

	onMount(() => {
		try {
			const saved = JSON.parse(sessionStorage.getItem(stateKey) || 'null');
			if (saved) {
				editingKey = saved.editingKey;
				editDraft = saved.editDraft ?? emptyDraft();
				showCreate = saved.showCreate ?? false;
				draft = saved.draft ?? emptyDraft();
				selectedKey = saved.selectedKey ?? null;
				serverKey = saved.serverKey ?? null;
				filters = { ...filters, ...saved.filters };
				if (columns.some((column) => column.key === saved.sortColumn)) sortColumn = saved.sortColumn;
				if (saved.sortDirection === 'asc' || saved.sortDirection === 'desc') sortDirection = saved.sortDirection;
				if (editingKey) openDialog();
			}
		} catch { sessionStorage.removeItem(stateKey); }
		restored = true;
		void loadModels().then(() => {
			serverModel = models.find((model) => model.key === serverKey && model.host === 'llama.cpp') ?? null;
			if (serverModel) onServerDetailsChange(serverDetails);
		});
	});

	async function loadModels() {
		loading = true;
		error = null;
		try {
			const res = await getModelsTOML();
			models = res.models;
			tomlPath = res.path;
		} catch (err) {
			error = String((err as Error).message ?? err);
		} finally {
			loading = false;
		}
	}

	async function submitCreate() {
		error = null;
		info = null;
		if (!draft.key.trim()) {
			error = msg.llm_models_key_is_required();
			return;
		}
		submitting = true;
		try {
			const { key, ...entry } = draft;
			await upsertModelTOML(key.trim(), entry);
			draft = emptyDraft();
			showCreate = false;
			info = msg.llm_models_model_saved_to_models_toml({ key: key.trim() });
			await loadModels();
		} catch (err) {
			error = String((err as Error).message ?? err);
		} finally {
			submitting = false;
		}
	}

	function startEdit(m: LLMModelEntry, anchor: DOMRect) {
		editingKey = m.key;
		editDraft = { ...m };
		openDialog(anchor);
		error = null;
		info = null;
	}

	async function saveEdit() {
		if (!editingKey) return;
		submitting = true;
		error = null;
		info = null;
		try {
			const { key, dimension: _dimension, ...entry } = editDraft;
			await upsertModelTOML(key, entry);
			editingKey = null;
			info = msg.llm_models_model_updated({ key });
			await loadModels();
		} catch (err) {
			error = String((err as Error).message ?? err);
		} finally {
			submitting = false;
		}
	}

	async function confirmDelete(key: string) {
		submitting = true;
		error = null;
		info = null;
		try {
			await deleteModelTOML(key);
			if (selectedKey === key) selectedKey = null;
			deletingKey = null;
			info = `Model "${key}" removed from .models.toml.`;
			await loadModels();
		} catch (err) {
			error = String((err as Error).message ?? err);
		} finally {
			submitting = false;
		}
	}

	const pageBg = $derived(darkMode ? '#0F1320' : '#F7F8FA');
	const card = $derived(darkMode ? '#1F2333' : '#FFFFFF');
	const border = $derived(darkMode ? '#2D3348' : '#E4E6EB');
	const heading = $derived(darkMode ? '#E2E8F0' : '#111827');
	const sub = $derived(darkMode ? '#94A3B8' : '#6B7280');
	const btn = $derived(darkMode ? '#0F766E' : '#0F766E');
	const danger = '#dc2626';
	const inputBg = $derived(darkMode ? '#0F1320' : '#F7F8FA');
	const panelBg = $derived(darkMode ? '#151A29' : '#FDFDFD');
	const rowHover = $derived(darkMode ? '#262C40' : '#F1F5F9');
	const rowSelected = $derived(darkMode ? '#1E3A5F' : '#DBEAFE');
	const rowAccent = $derived(darkMode ? '#60A5FA' : '#2563EB');
</script>

<svelte:window onresize={() => { if (editDialog?.open) { const r = editDialog.getBoundingClientRect(); positionDialog(r.left, r.top); } }} />

<div
	class="wrap select-text"
	style:--page={pageBg}
	style:--card={card}
	style:--border={border}
	style:--heading={heading}
	style:--sub={sub}
	style:--btn={btn}
	style:--danger={danger}
	style:--input-bg={inputBg}
	style:--panel-bg={panelBg}
	style:--row-hover={rowHover}
	style:--row-selected={rowSelected}
	style:--row-accent={rowAccent}
>
	<header class="toolbar">
		<div>
			<h2>{msg.llm_models_llm_models()}</h2>
			<p class="muted">{tomlPath ? msg.llm_models_editing({ tomlPath }) : msg.llm_models_runtime_model_configuration_file_models()}</p>
		</div>
		<div class="toolbar-actions">
			<button class="ghost" onclick={loadModels} disabled={loading}>
				{loading ? msg.llm_models_refreshing() : msg.llm_models_refresh()}
			</button>
			<button class="primary" onclick={() => (showCreate = !showCreate)}>
				{showCreate ? msg.llm_models_cancel() : msg.llm_models_add_model()}
			</button>
		</div>
	</header>

	<div class="summary-grid">
		<div class="summary-card">
			<div class="summary-label">{msg.llm_models_models()}</div>
			<div class="summary-value">{models.length}</div>
		</div>
		<div class="summary-card">
			<div class="summary-label">{msg.llm_models_providers()}</div>
			<div class="summary-value">{new Set(models.map((m) => new URL(m.base_url || 'http://x').hostname).filter(Boolean)).size}</div>
		</div>
	</div>

	{#if showCreate}
		<form
			class="create-form"
			onsubmit={(e) => {
				e.preventDefault();
				submitCreate();
			}}
		>
			<div class="row two">
				<label>
					<span>{msg.llm_models_key_toml_section_name()}</span>
					<input bind:value={draft.key} required placeholder={msg.llm_models_deepseek_v4_pro()} />
				</label>
				<label>
					<span>{msg.llm_models_model_name()}</span>
					<input bind:value={draft.model_name} placeholder={msg.llm_models_deepseek_chat()} />
				</label>
				<label class="description-field">
					<span>{msg.llm_models_description()}</span>
					<textarea bind:value={draft.description} rows="3"></textarea>
				</label>
				<label>
					<span>{msg.llm_models_model_type()}</span>
					<select bind:value={draft.model_type}>
						{#if !['llm', 'embedding', 'decision-model'].includes(draft.model_type)}
							<option value={draft.model_type}>{draft.model_type || '—'}</option>
						{/if}
						<option value="llm">{msg.llm_models_llm()}</option>
						<option value="embedding">{msg.llm_models_embedding_type()}</option>
						<option value="decision-model">{msg.llm_models_decision_type()}</option>
					</select>
				</label>
				<label>
					<span>{msg.llm_models_embedding_dimension()}</span>
					<input type="number" value={draft.dimension} readonly />
				</label>
				<label>
					<span>{msg.llm_models_maximum_characters()}</span>
					<input type="number" bind:value={draft.max_chars} min="0" step="1" />
				</label>
			</div>
			<div class="row two">
				<label>
					<span>{msg.llm_models_base_url()}</span>
					<input bind:value={draft.base_url} placeholder={msg.llm_models_https_api_deepseek_com()} />
				</label>
				<label>
					<span>{msg.llm_models_host()}</span>
					<input bind:value={draft.host} placeholder={msg.llm_models_cloud()} />
				</label>
			</div>
			<label>
				<span>{msg.llm_models_api_key()}</span>
				<input type="password" bind:value={(draft as any).api_key} placeholder={msg.llm_models_sk()} />
			</label>
			<div class="row two">
				<label>
					<span>{msg.llm_models_thinking_type()}</span>
					<select bind:value={draft.thinking_type}>
						{#if !['enabled', 'disabled'].includes(draft.thinking_type)}
							<option value={draft.thinking_type}>{draft.thinking_type || '—'}</option>
						{/if}
						<option value="enabled">{msg.llm_models_enabled()}</option>
						<option value="disabled">{msg.llm_models_disabled()}</option>
					</select>
				</label>
				<label>
					<span>{msg.llm_models_timeout_sec()}</span>
					<input type="number" bind:value={draft.timeout_sec} min="0" />
				</label>
			</div>
			<div class="row three">
				<label>
					<span>{msg.llm_models_max_inflight()}</span>
					<input type="number" bind:value={draft.max_inflight} min="0" />
				</label>
				<label>
					<span>{msg.llm_models_max_req_min()}</span>
					<input type="number" bind:value={draft.max_requests_per_minute} min="0" />
				</label>
				<label>
					<span>{msg.llm_models_max_tokens_min()}</span>
					<input type="number" bind:value={draft.max_tokens_per_minute} min="0" />
				</label>
			</div>
			<label>
				<span>{msg.llm_models_token_reserve_call()}</span>
				<input type="number" bind:value={draft.token_reserve_per_call} min="0" style="max-width:200px;" />
			</label>
			<div class="form-foot">
				<button class="primary" type="submit" disabled={submitting || !draft.key.trim()}>
					{submitting ? msg.llm_models_saving() : msg.llm_models_save_to_models_toml()}
				</button>
			</div>
		</form>
	{/if}

	{#if error}
		<div class="error" role="alert">{error}</div>
	{:else if info}
		<div class="info" role="status">{info}</div>
	{/if}

	<div class="panel">
		<div class="panel-head">
			<div>
				<h3>{msg.llm_models_current_entries()}</h3>
				<p class="muted">{msg.llm_models_all_model_definitions_in_models()}</p>
			</div>
		</div>

		{#if loading}
			<div class="empty">{msg.llm_models_loading()}</div>
		{:else if models.length === 0}
			<div class="empty">{msg.llm_models_no_models_in_models_toml()}</div>
		{:else}
			<div class="table-wrap">
				<table>
					<thead>
						<tr>
							{#each columns as column (column.key)}
								<th aria-sort={sortColumn === column.key ? (sortDirection === 'asc' ? 'ascending' : 'descending') : 'none'}>
									<button class="sort-button" onclick={() => sortBy(column.key)}>{column.label} <span aria-hidden="true">{sortColumn === column.key ? (sortDirection === 'asc' ? '▲' : '▼') : '↕'}</span></button>
									<input class="column-filter" type="text" bind:value={filters[column.key]} aria-label={msg.kb_import_filter_column({ label: column.label })} />
								</th>
							{/each}
							<th>{msg.llm_models_action()}</th>
						</tr>
					</thead>
					<tbody>
						{#each visibleModels as m (m.key)}
							<tr class:selected={selectedKey === m.key} tabindex="0" aria-selected={selectedKey === m.key}
								onclick={(event) => { if (!(event.target as Element).closest('button')) selectedKey = m.key; }}
								onkeydown={(event) => { if (event.target === event.currentTarget && (event.key === 'Enter' || event.key === ' ')) { event.preventDefault(); selectedKey = m.key; } }}>
								<td>
									<div class="cell-primary">{m.key}</div>
									{#if m.model_type}
										<div class="cell-secondary">{msg.llm_models_type({ model_type: m.model_type })}</div>
									{/if}
									{#if m.thinking_type}
										<div class="cell-secondary">{msg.llm_models_thinking({ thinking_type: m.thinking_type })}</div>
									{/if}
								</td>
								<td>{m.model_name || '—'}</td>
								<td>{m.host || '—'}</td>
								<td class="url-cell">{m.base_url || '—'}</td>
								<td>{m.timeout_sec || '—'}</td>
								<td>{m.max_inflight || '—'}</td>
								<td>
									<div class="row-actions">
									{#if m.host === 'llama.cpp'}<button class="ghost compact-btn" onclick={() => { serverKey = m.key; serverModel = m; onServerDetailsChange(serverDetails); }}>{msg.llm_server_button()}</button>{/if}
										{#if editingKey === m.key}
											<button class="ghost compact-btn" onclick={() => (editingKey = null)} disabled={submitting}>{msg.llm_models_cancel()}</button>
										{:else if deletingKey === m.key}
											<button class="danger-btn compact-btn" onclick={() => confirmDelete(m.key)} disabled={submitting}>
												{submitting ? msg.llm_models_deleting() : msg.llm_models_confirm()}
											</button>
											<button class="ghost compact-btn" onclick={() => (deletingKey = null)}>{msg.llm_models_cancel()}</button>
										{:else}
											<button class="ghost compact-btn" onclick={(event) => startEdit(m, event.currentTarget.getBoundingClientRect())}>{msg.llm_models_edit()}</button>
											<button class="ghost compact-btn" onclick={() => (deletingKey = m.key)}>{msg.llm_models_delete()}</button>
										{/if}
									</div>
								</td>
							</tr>

						{:else}
							<tr><td colspan="7" class="empty">{msg.edit_tool_dialog_no_match_found()}</td></tr>
						{/each}
					</tbody>
				</table>
			</div>
		{/if}
	</div>
	{#if editingKey}
		<dialog bind:this={editDialog} aria-labelledby="model-edit-title" oncancel={closeEdit}>
			<!-- svelte-ignore a11y_no_static_element_interactions -->
			<div class="dialog-header" onpointerdown={startDrag} onpointermove={moveDrag} onpointerup={() => drag = null} onpointercancel={() => drag = null}>
				<h3 id="model-edit-title">{msg.llm_models_edit()} · {editingKey}</h3>
				<button type="button" class="ghost compact-btn" onclick={closeEdit} disabled={submitting}>{msg.llm_models_cancel()}</button>
			</div>
			{#if error}<div class="error" role="alert">{error}</div>{/if}
			<form
											class="edit-form"
											onsubmit={(e) => {
												e.preventDefault();
												saveEdit();
											}}
										>
											<div class="row two">
												<label>
													<span>{msg.llm_models_key()}</span>
													<input value={editDraft.key} readonly />
												</label>
												<label>
													<span>{msg.llm_models_model_name()}</span>
													<input bind:value={editDraft.model_name} />
												</label>
												<label class="description-field">
													<span>{msg.llm_models_description()}</span>
													<textarea bind:value={editDraft.description} rows="3"></textarea>
												</label>
												<label>
													<span>{msg.llm_models_model_type()}</span>
													<select bind:value={editDraft.model_type}>
														{#if !['llm', 'embedding', 'decision-model'].includes(editDraft.model_type)}
															<option value={editDraft.model_type}>{editDraft.model_type || '—'}</option>
														{/if}
														<option value="llm">{msg.llm_models_llm()}</option>
														<option value="embedding">{msg.llm_models_embedding_type()}</option>
														<option value="decision-model">{msg.llm_models_decision_type()}</option>
													</select>
												</label>
												<label>
													<span>{msg.llm_models_embedding_dimension()}</span>
													<input type="number" value={editDraft.dimension} readonly />
												</label>
												<label>
													<span>{msg.llm_models_maximum_characters()}</span>
													<input type="number" bind:value={editDraft.max_chars} min="0" step="1" />
												</label>
											</div>
											<div class="row two">
												<label>
													<span>{msg.llm_models_base_url()}</span>
													<input bind:value={editDraft.base_url} />
												</label>
												<label>
													<span>{msg.llm_models_host()}</span>
													<input bind:value={editDraft.host} />
												</label>
											</div>
											<div class="row two">
												<label>
													<span>{msg.llm_models_thinking_type()}</span>
													<select bind:value={editDraft.thinking_type}>
														{#if !['enabled', 'disabled'].includes(editDraft.thinking_type)}
															<option value={editDraft.thinking_type}>{editDraft.thinking_type || '—'}</option>
														{/if}
														<option value="enabled">{msg.llm_models_enabled()}</option>
														<option value="disabled">{msg.llm_models_disabled()}</option>
													</select>
												</label>
												<label>
													<span>{msg.llm_models_timeout_sec()}</span>
													<input type="number" bind:value={editDraft.timeout_sec} min="0" />
												</label>
											</div>
											<div class="row three">
												<label>
													<span>{msg.llm_models_max_inflight()}</span>
													<input type="number" bind:value={editDraft.max_inflight} min="0" />
												</label>
												<label>
													<span>{msg.llm_models_max_req_min()}</span>
													<input type="number" bind:value={editDraft.max_requests_per_minute} min="0" />
												</label>
												<label>
													<span>{msg.llm_models_max_tokens_min()}</span>
													<input type="number" bind:value={editDraft.max_tokens_per_minute} min="0" />
												</label>
											</div>
											<div class="form-foot">
												<button class="primary" type="submit" disabled={submitting}>
													{submitting ? msg.llm_models_saving() : msg.llm_models_save_changes()}
												</button>
											</div>
										</form>
		</dialog>
	{/if}
</div>

{#snippet serverDetails()}
	{#if serverModel}<LLMModelServer model={serverModel} />{/if}
{/snippet}

<style>
	.wrap {
		display: flex;
		flex-direction: column;
		gap: 16px;
		background: var(--page);
		min-height: 100%;
		padding: 16px 20px 32px;
	}
	.toolbar, .panel-head, .form-foot, .toolbar-actions, .row-actions {
		display: flex;
	}
	.toolbar, .panel-head {
		justify-content: space-between;
		align-items: flex-end;
		gap: 12px;
	}
	.toolbar-actions, .row-actions {
		gap: 8px;
		flex-wrap: wrap;
	}
	.summary-grid {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(180px, 1fr));
		gap: 10px;
	}
	h2, h3 { margin: 0; color: var(--heading); }
	h2 { font-size: 20px; }
	h3 { font-size: 16px; }
	.muted { color: var(--sub); font-size: 12px; margin: 4px 0 0; }
	.primary, .ghost, .danger-btn {
		border-radius: 8px;
		padding: 8px 14px;
		font-size: 13px;
		cursor: pointer;
	}
	.primary { background: var(--btn); color: white; border: none; }
	.ghost { background: transparent; color: var(--heading); border: 1px solid var(--border); }
	.danger-btn { background: var(--danger); color: white; border: none; }
	.compact-btn { padding: 6px 10px; font-size: 12px; }
	.primary:disabled, .ghost:disabled { opacity: 0.5; cursor: not-allowed; }
	.summary-card, .panel, .create-form {
		background: var(--card);
		border: 1px solid var(--border);
		border-radius: 10px;
	}
	.summary-card { padding: 14px 16px; }
	.summary-label { font-size: 12px; color: var(--sub); text-transform: uppercase; letter-spacing: 0.04em; }
	.summary-value { margin-top: 6px; font-size: 22px; font-weight: 600; color: var(--heading); }
	.create-form, .panel { padding: 16px; }
	.create-form { display: flex; flex-direction: column; gap: 10px; }
	dialog { position: fixed; inset: auto; margin: 0; width: min(740px, calc(100vw - 16px)); height: min(640px, calc(100vh - 16px)); max-width: calc(100vw - 16px); max-height: calc(100vh - 16px); min-width: min(320px, calc(100vw - 16px)); min-height: min(240px, calc(100vh - 16px)); padding: 0; overflow: auto; resize: both; z-index: 100; border: 1px solid var(--border); border-radius: 10px; background: var(--panel-bg); color: var(--heading); box-shadow: 0 16px 50px #0008; }
	.dialog-header { position: sticky; top: 0; z-index: 1; display: flex; align-items: center; justify-content: space-between; padding: 12px 16px; background: var(--card); cursor: move; touch-action: none; }
	.dialog-header h3 { overflow: hidden; text-overflow: ellipsis; }
	.edit-form {
		padding: 16px;
		background: var(--panel-bg);
		border-top: 1px solid var(--border);
		display: flex;
		flex-direction: column;
		gap: 12px;
	}
	.row { display: grid; gap: 10px; }
	.row.two { grid-template-columns: repeat(auto-fit, minmax(200px, 1fr)); }
	.row.three { grid-template-columns: repeat(auto-fit, minmax(140px, 1fr)); }
	.description-field { grid-column: 1 / -1; }
	label { display: flex; flex-direction: column; gap: 4px; font-size: 12px; color: var(--sub); }
	input, select, textarea {
		background: var(--input-bg);
		color: var(--heading);
		border: 1px solid var(--border);
		border-radius: 8px;
		padding: 8px 10px;
		font-size: 13px;
		font-family: inherit;
	}
	textarea { resize: vertical; }
	input[readonly] { opacity: 0.75; }
	.form-foot { justify-content: flex-end; }
	.error, .info { padding: 10px 12px; border-radius: 8px; font-size: 13px; }
	.error { background: rgba(248, 113, 113, 0.12); color: #f87171; }
	.info { background: rgba(15, 118, 110, 0.16); color: #5eead4; }
	.table-wrap { overflow-x: auto; margin-top: 12px; }
	table { width: 100%; border-collapse: collapse; }
	th, td {
		padding: 12px 10px;
		border-top: 1px solid var(--border);
		font-size: 13px;
		color: var(--heading);
		text-align: left;
		vertical-align: top;
	}
	th {
		color: var(--sub);
		font-size: 12px;
		text-transform: uppercase;
		letter-spacing: 0.04em;
		border-top: none;
		padding-top: 0;
	}
	.sort-button { display: flex; gap: 5px; align-items: center; padding: 0; border: 0; background: transparent; color: inherit; font: inherit; text-transform: inherit; letter-spacing: inherit; cursor: pointer; }
	tbody tr[tabindex] { cursor: pointer; }
	tbody tr[tabindex] td { transition: background-color 120ms ease; }
	tbody tr[tabindex]:hover td { background: var(--row-hover); }
	tbody tr.selected td,
	tbody tr.selected:hover td { background: var(--row-selected); }
	tbody tr.selected td:first-child { box-shadow: inset 3px 0 0 var(--row-accent); }
	tbody tr[tabindex]:focus-visible { outline: 2px solid var(--row-accent); outline-offset: -2px; }
	.column-filter { display: block; width: 100%; min-width: 80px; margin-top: 8px; padding: 5px 6px; border: 1px solid var(--border); border-radius: 5px; background: var(--input-bg); color: var(--heading); font-size: 12px; }
	.cell-primary { font-weight: 600; }
	.cell-secondary { font-size: 12px; color: var(--sub); margin-top: 2px; }
	.url-cell { font-size: 12px; max-width: 240px; word-break: break-all; }
	.empty { color: var(--sub); font-style: italic; padding: 24px 8px 8px; }
</style>
