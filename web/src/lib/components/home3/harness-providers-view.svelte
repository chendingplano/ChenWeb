<script lang="ts">
	import { onMount, onDestroy } from 'svelte';
	import { m } from '$lib/paraglide/messages.js';
	import PropertyEditor from '$lib/components/shared-ui/property-editor/PropertyEditor.svelte';
	import type { EditorDef, PropertyDef, PropertySource } from '$lib/wpi/properties/types';
	import type { Json } from '$lib/wpi/types';
	import {
		harnesses,
		providerRequest,
		definitionDraft,
		type Harness,
		type HarnessProvider,
		type ProviderState
	} from '$lib/services/harnessProvidersService';
	let { darkMode = true }: { darkMode?: boolean } = $props();
	type Tab = {
		providers: HarnessProvider[];
		selected: number;
		dirty: boolean;
		scroll: number;
		groups?: boolean[];
	};
	let harness = $state<Harness>('claude-code');
	let tabs = $state<Partial<Record<Harness, Tab>>>({});
	let status = $state<ProviderState | null>(null);
	let busy = $state(false);
	let ready = $state(false);
	let restoring = true;
	let error = $state('');
	let notice = $state('');
	let viewport: HTMLDivElement;
	let keyInputs: HTMLInputElement[] = [];
	let current = $derived(tabs[harness]);
	let provider = $derived(current?.providers[current.selected]);
	let locked = $derived(busy || !status?.available || !!status?.readOnly || !!provider?.readOnly);
	const storageKey = 'harness-provider-admin-v1';
	const context = { triggerActions: [], pageLayouters: [] };
	const names = $derived([m.hp_claude(), m.hp_codex(), m.hp_deepseek(), m.hp_pi()]);
	function clearKeys() {
		for (const input of keyInputs) if (input) input.value = '';
	}
	function remember() {
		if (!ready) return;
		try {
			sessionStorage.setItem(
				storageKey,
				JSON.stringify({
					harness,
					tabs: Object.fromEntries(
						Object.entries(tabs).map(([id, t]) => [
							id,
							{ ...t, providers: definitionDraft(t.providers) }
						])
					)
				})
			);
		} catch {
			/* Storage may be disabled. */
		}
	}
	$effect(() => {
		JSON.stringify(tabs);
		harness;
		if (ready) remember();
	});
	onMount(() => {
		try {
			const saved = JSON.parse(sessionStorage.getItem(storageKey) || 'null');
			if (saved && harnesses.includes(saved.harness)) {
				harness = saved.harness;
				tabs = saved.tabs || {};
			}
		} catch {
			/* Ignore unavailable storage. */
		}
		ready = true;
		const folded = () => {
			if (current && !restoring)
				current.groups = Array.from(viewport.querySelectorAll('details')).map((d) => d.open);
		};
		viewport.addEventListener('toggle', folded, true);
		void load();
		return () => {
			viewport.removeEventListener('toggle', folded, true);
			clearKeys();
		};
	});
	onDestroy(() => {
		remember();
		clearKeys();
	});
	async function load() {
		const requested = harness;
		restoring = true;
		busy = true;
		error = '';
		notice = '';
		try {
			const result = await providerRequest<ProviderState>(requested);
			if (harness !== requested) return;
			status = result;
			const tab = tabs[requested];
			if (!tab?.dirty)
				tabs[requested] = {
					providers: result.providers,
					selected: Math.max(0, result.providers.findIndex(p => p.id === tab?.providers[tab.selected]?.id)),
					dirty: false,
					scroll: tab?.scroll || 0,
					groups: tab?.groups
				};
			else
				for (const draft of tab.providers) {
					const live = result.providers.find((p) => p.id === draft.id);
					draft.lastCheck = live?.lastCheck;
					draft.readOnly = live?.readOnly;
					for (const plan of draft.plans) {
						const existing = live?.plans.find((p) => p.id === plan.id);
						plan.keySet = existing?.keySet;
						plan.keySetAt = existing?.keySetAt;
						plan.active = existing?.active;
					}
				}
			requestAnimationFrame(() => {
				if (viewport) {
					viewport.scrollTop = tabs[requested]?.scroll || 0;
					const groups = tabs[requested]?.groups;
					if (groups)
						viewport.querySelectorAll('details').forEach((d, i) => {
							d.open = groups[i] ?? true;
						});
				}
				setTimeout(() => {
					restoring = false;
				}, 0);
			});
		} catch {
			status = null;
			error = m.hp_failed_request();
		} finally {
			busy = false;
		}
	}
	function switchHarness(next: Harness) {
		clearKeys();
		harness = next;
		status = null;
		void load();
	}
	function changed() {
		if (current) current.dirty = true;
		notice = '';
	}
	function source(entity: object, immutable: string[] = []): PropertySource {
		const values = entity as Record<string, Json>;
		return {
			get: (n) => values[n],
			isSet: (n) => values[n] !== undefined,
			fixed: (n) => locked || immutable.includes(n),
			required: () => false,
			helpTip: () => '',
			defaultValue: () => undefined,
			set: (n, v) => {
				if (locked) return;
				if (v === undefined) delete values[n];
				else values[n] = v;
				changed();
			},
			names: [],
			resettable: () => false
		};
	}
	const prop = (
		name: string,
		label: () => string,
		editor: PropertyDef['editor'] = 'text',
		extra: Partial<PropertyDef> = {}
	): PropertyDef => ({ name, label, editor, ...extra });
	const def = (label: () => string, properties: PropertyDef[]): EditorDef => ({
		groups: [{ id: 'properties', label, properties }]
	});
	const providerDef = $derived(
		def(m.hp_provider, [prop('id', m.hp_id), prop('name', m.hp_name), prop('api', m.hp_api)])
	);
	const planDef = $derived(
		def(m.hp_plan, [
			prop('id', m.hp_id),
			prop('label', m.hp_name),
			prop('billing', m.hp_billing, 'value-picker', {
				options: {
					choices: ['subscription', 'pay-as-you-go'],
					choiceLabel: (value) => (value === 'subscription' ? m.hp_subscription() : m.hp_payg())
				}
			}),
			prop('baseUrl', m.hp_url),
			prop('priority', m.hp_priority, 'number'),
			prop('models', m.hp_plan_models, 'string-list'),
			prop('env', m.hp_env, 'json', {
				validate: (value) =>
					value &&
					typeof value === 'object' &&
					!Array.isArray(value) &&
					Object.entries(value).every(
						([k, v]) =>
							typeof v === 'string' &&
							!/SECRET|PASSWORD|KEY|TOKEN|CREDENTIAL|AUTHORIZATION/i.test(k)
					)
						? null
						: m.hp_env_error()
			})
		])
	);
	const modelDef = $derived(
		def(m.hp_model, [
			prop('alias', m.hp_alias),
			prop('displayName', m.hp_name),
			prop('modelId', m.hp_upstream),
			prop('description', m.hp_description, 'multiline-text'),
			prop('contextWindow', m.hp_context, 'number', { options: { min: 1, integer: true } }),
			prop('reasoningLevels', m.hp_reasoning, 'string-list'),
			prop('tiers', m.hp_tiers, 'json')
		])
	);
	function addProvider() {
		if (!current) tabs[harness] = { providers: [], selected: 0, dirty: false, scroll: 0 };
		const tab = tabs[harness]!;
		tab.providers.push({
			id: '',
			name: '',
			api: status?.api || '',
			enabled: false,
			plans: [{ id: '', label: '', billing: 'pay-as-you-go', baseUrl: '', env: {} }],
			models: [{ alias: '', displayName: '', modelId: '' }]
		});
		tab.selected = tab.providers.length - 1;
		changed();
	}
	async function save() {
		if (!current || busy || !status?.available || status.readOnly) return;
		clearKeys();
		busy = true;
		error = '';
		try {
			const selectedID = provider?.id;
            const result = await providerRequest<ProviderState>(harness, '', 'PUT', {
				providers: definitionDraft(current.providers)
			});
			status = result;
			current.providers = result.providers;
            current.selected = Math.max(0, result.providers.findIndex(p => p.id === selectedID));
			current.dirty = false;
			notice = m.hp_saved();
		} catch (e) {
			error = e instanceof Error ? e.message : m.hp_failed_request();
		} finally {
			busy = false;
		}
	}
	async function action(path: string, method: string, input?: HTMLInputElement) {
		if (locked || current?.dirty) return;
		busy = true;
		error = '';
		notice = '';
		// The password exists only in its DOM control and this one request; never bind it to page state.
		const request = providerRequest(
			harness,
			path,
			method,
			input ? { key: input.value } : method === 'POST' ? {} : undefined
		);
		clearKeys();
		try {
			await request;
			await load();
			notice = m.hp_saved();
		} catch (e) {
			error = input
				? m.hp_failed_request()
				: e instanceof Error
					? e.message
					: m.hp_failed_request();
		} finally {
			busy = false;
		}
	}
</script>

<div
	data-cid="p-1"
	class="flex h-full min-h-0 flex-col gap-4 p-5 select-text"
	style:color={darkMode ? '#E2E8F0' : '#111827'}
	style:--cv-text={darkMode ? '#E2E8F0' : '#111827'}
	style:--cv-muted={darkMode ? '#94A3B8' : '#6B7280'}
	style:--cv-border={darkMode ? '#2D3348' : '#E4E6EB'}
	style:--cv-panel={darkMode ? '#1F2333' : '#FFFFFF'}
>
	<header class="flex flex-wrap items-center justify-between gap-3">
		<h2 class="text-lg font-semibold">{m.nav_sysadmin_llm_harness_providers()}</h2>
		<button
			disabled={busy}
			onclick={() => {
				clearKeys();
				void load();
			}}>{m.hp_refresh()}</button
		>
	</header>
	<div
		class="flex flex-wrap gap-2"
		role="tablist"
		aria-label={m.nav_sysadmin_llm_harness_providers()}
	>
		{#each harnesses as id, i}<button
				role="tab"
				aria-selected={harness === id}
				disabled={busy}
				class:chosen={harness === id}
				onclick={() => switchHarness(id)}>{names[i]}</button
			>{/each}
	</div>
	{#if error}<p role="alert" class="text-red-500">{error}</p>{/if}
	{#if notice}<p role="status">{notice}</p>{/if}
	{#if busy}<p role="status">{m.hp_loading()}</p>{/if}
	{#if status && (!status.available || status.readOnly)}<p role="status">
			{m.hp_readonly()}
			{status.error || ''}
		</p>{/if}
	{#if status?.available && !status.readOnly && status.checkAvailable === false}<p role="status">{m.hp_check_restart()}</p>{/if}
	{#if status?.sync}<p role="status">{status.sync.status === 'ok' ? m.hp_sync_ok() : status.sync.status === 'failed' ? m.hp_sync_failed() : m.hp_sync_pending()} {status.sync.error || ''}</p>{/if}
	<div class="grid min-h-0 flex-1 gap-4 md:grid-cols-[240px_1fr]">
		<aside data-cid="p-2" class="overflow-auto rounded-lg border p-3">
			<button disabled={busy || !status?.available || status?.readOnly} onclick={addProvider}
				>{m.hp_add_provider()}</button
			>
			{#each current?.providers || [] as item, i}<button
					class="mt-2 block w-full text-left"
					class:chosen={current?.selected === i}
					onclick={() => {
						clearKeys();
						if (current) current.selected = i;
					}}
					><strong>{item.name || item.id || m.hp_provider()}</strong><small class="block"
						>{item.enabled ? m.hp_enabled() : m.hp_disabled()}</small
					>{#each item.plans as plan}{#if plan.active}<small class="block"
								>{m.hp_active()}: {plan.label}</small
							>{/if}{/each}<small
						>{item.plans.some((p) => p.keySet) ? m.hp_key_set() : m.hp_key_unset()}</small
					></button
				>{/each}
		</aside>
		<div
			data-cid="p-3"
			class="min-h-0 overflow-auto rounded-lg border p-4"
			bind:this={viewport}
			onscroll={() => {
				if (current) current.scroll = viewport.scrollTop;
			}}
		>
			{#if provider}
				<p class="mb-4 rounded border p-3">{m.hp_disclosure()}</p>
				{#if provider.unsupportedReason}<p role="alert">{provider.unsupportedReason}</p>{/if}
				<div class="mb-4 flex flex-wrap gap-2">
					<button disabled={busy || !status?.available || status.readOnly || !current?.dirty} onclick={save}>{m.hp_save()}</button><button
						disabled={locked}
						onclick={() => {
							clearKeys();
							current!.providers.splice(current!.selected, 1);
							current!.selected = 0;
							changed();
						}}>{m.hp_remove_provider()}</button
					><button
						disabled={locked ||
							(!provider.enabled && !provider.lastCheck?.passed) ||
							!!current?.dirty}
						onclick={() => {
							provider!.enabled = !provider!.enabled;
							changed();
							void save();
						}}>{provider.enabled ? m.hp_disable() : m.hp_enable()}</button
					><button
						disabled={locked || current?.dirty || status?.checkAvailable === false}
						onclick={() => action(`/${encodeURIComponent(provider!.id)}/check`, 'POST')}
						>{m.hp_check()}</button
					>
				</div>
				{#if current?.dirty}<p role="status">{m.hp_unsaved()} — {m.hp_save_first()}</p>{/if}
				{#if !provider.lastCheck?.passed}<p>{m.hp_unchecked()}</p>{/if}
				{#if provider.lastCheck}<section class="my-4 border p-3">
						<h3>
							{m.hp_last_check()}: {provider.lastCheck.passed ? m.hp_passed() : m.hp_failed()}
						</h3>
						<p>{provider.lastCheck.date}</p>
						<p>{provider.lastCheck.endpoint}</p>
						<p>{provider.lastCheck.modelIds?.join(', ')}</p>
						{#if provider.lastCheck.limits}<pre class="whitespace-pre-wrap">{JSON.stringify(
									provider.lastCheck.limits,
									null,
									2
								)}</pre>{/if}{#if provider.lastCheck.error}<p role="alert">
								{provider.lastCheck.error}
							</p>{/if}
					</section>{/if}
				<PropertyEditor
					title={m.hp_provider()}
					def={providerDef}
					source={source(provider, current?.dirty ? [] : ['id'])}
					{context}
					idPrefix="hp-provider"
				/>
				<div class="my-4 flex gap-2">
					<button
						disabled={locked}
						onclick={() => {
							provider!.plans.push({
								id: '',
								label: '',
								billing: 'pay-as-you-go',
								baseUrl: '',
								env: {}
							});
							changed();
						}}>{m.hp_add_plan()}</button
					><button
						disabled={locked}
						onclick={() => {
							provider!.models.push({ alias: '', displayName: '', modelId: '' });
							changed();
						}}>{m.hp_add_model()}</button
					>
				</div>
				{#each provider.plans as plan, i}<section class="my-3 rounded border p-3">
						<PropertyEditor
							title={plan.label || m.hp_plan()}
							def={planDef}
							source={source(plan)}
							{context}
							idPrefix={`hp-plan-${i}`}
						/>
						<p>
							{plan.active ? m.hp_active() : ''}
							{plan.keySet ? m.hp_key_set() : m.hp_key_unset()}
							{plan.keySetAt || ''}
						</p>
						<form
							class="mt-3 flex flex-wrap items-center gap-2"
							onsubmit={(e) => {
								e.preventDefault();
								const input = keyInputs[i];
								if (input?.value)
									void action(
										`/${encodeURIComponent(provider!.id)}/plans/${encodeURIComponent(plan.id)}/key`,
										'PUT',
										input
									);
							}}
						>
							<input
								type="password"
								autocomplete="new-password"
								aria-label={m.hp_key()}
								placeholder={m.hp_key()}
								bind:this={keyInputs[i]}
								disabled={locked || current?.dirty}
							/>
							<button type="submit" disabled={locked || current?.dirty}>{m.hp_set_key()}</button>
							<button
								type="button"
								disabled={locked || current?.dirty || !plan.keySet}
								onclick={() =>
									action(
										`/${encodeURIComponent(provider!.id)}/plans/${encodeURIComponent(plan.id)}/key`,
										'DELETE'
									)}>{m.hp_remove_key()}</button
							>
							<button
								type="button"
								disabled={locked}
								onclick={() => {
									clearKeys();
									provider!.plans.splice(i, 1);
									changed();
								}}>{m.hp_remove_plan()}</button
							>
						</form>
					</section>{/each}
				{#each provider.models as model, i}<section class="my-3 rounded border p-3">
						<PropertyEditor
							title={model.displayName || m.hp_model()}
							def={modelDef}
							source={source(model)}
							{context}
							idPrefix={`hp-model-${i}`}
						/><button
							disabled={locked}
							onclick={() => {
								provider!.models.splice(i, 1);
								changed();
							}}>{m.hp_remove_model()}</button
						>
					</section>{/each}
			{:else}<p>{m.hp_empty()}</p>
				{#if current?.dirty}<button
						disabled={busy || !status?.available || status?.readOnly}
						onclick={save}>{m.hp_save()}</button
					>{/if}{/if}
		</div>
	</div>
</div>

<style>
	button {
		border: 1px solid var(--cv-border);
		border-radius: 6px;
		padding: 6px 10px;
	}
	button:hover:not(:disabled),
	button.chosen {
		background: color-mix(in srgb, #818cf8 18%, transparent);
		border-color: #818cf8;
	}
	button:disabled {
		opacity: 0.45;
		cursor: not-allowed;
	}
	input {
		border: 1px solid var(--cv-border);
		border-radius: 5px;
		padding: 6px;
		background: transparent;
	}
	small {
		opacity: 0.75;
	}
</style>
