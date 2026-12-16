<script lang="ts">
	import { m } from '$lib/paraglide/messages.js';
	import { movableDialog } from '$lib/components/shared-ui/movable-dialog';
	import type {
		DesktopItem,
		DesktopItemConfig,
		DesktopItemType
	} from '$lib/services/desktopService';
	import type { WorkspaceApp } from '$lib/services/siteConfigService';
	import { CloudSun, CalendarDays, Folder, X } from '@lucide/svelte';

	interface Props {
		open: boolean;
		anchor?: DOMRect;
		initialType?: DesktopItemType;
		editingItem?: DesktopItem | null;
		apps: WorkspaceApp[];
		busy?: boolean;
		onClose: () => void;
		onSubmit: (payload: {
			item_type: DesktopItemType;
			title: string;
			config: DesktopItemConfig;
		}) => void;
	}

	let {
		open,
		anchor,
		initialType = 'weather',
		editingItem = null,
		apps,
		busy = false,
		onClose,
		onSubmit
	}: Props = $props();

	const titleId = $props.id();
	let dialogEl = $state<HTMLDialogElement>();

	let itemType = $state<DesktopItemType>('weather');
	let title = $state('');
	let city = $state('Chicago');
	let unit = $state<'F' | 'C'>('F');
	let href = $state('/semos/workspace');
	let icon = $state('folder');

	$effect(() => {
		if (!open) return;
		if (editingItem) {
			itemType = editingItem.item_type;
			title = editingItem.title;
			city =
				typeof editingItem.config?.city === 'string' && editingItem.config.city.trim()
					? editingItem.config.city
					: 'Chicago';
			unit = editingItem.config?.unit === 'C' ? 'C' : 'F';
			href =
				typeof editingItem.config?.href === 'string' ? editingItem.config.href : '/semos/workspace';
			icon = typeof editingItem.config?.icon === 'string' ? editingItem.config.icon : 'folder';
		} else {
			itemType = initialType;
			title = '';
			city = 'Chicago';
			unit = 'F';
			href = apps[0]?.href ?? '/semos/workspace';
			icon = 'book';
		}
	});

	$effect(() => {
		if (open && dialogEl && !dialogEl.open) {
			dialogEl.show();
		} else if (!open && dialogEl?.open) {
			dialogEl.close();
		}
	});

	function selectPresetApp(app: WorkspaceApp) {
		title = app.name;
		href = app.href;
		const k = app.key.toLowerCase();
		if (k.includes('knowledge')) icon = 'book';
		else if (k.includes('dev')) icon = 'code';
		else if (k.includes('search')) icon = 'search';
		else if (k.includes('review')) icon = 'review';
		else icon = 'folder';
	}

	function handleSubmit(e: SubmitEvent) {
		e.preventDefault();
		if (itemType === 'weather') {
			const cleanCity = city.trim() || 'Chicago';
			onSubmit({
				item_type: 'weather',
				title: title.trim() || cleanCity,
				config: { city: cleanCity, unit }
			});
		} else if (itemType === 'calendar') {
			onSubmit({
				item_type: 'calendar',
				title: title.trim() || m.semos_desktop_type_calendar(),
				config: {}
			});
		} else {
			onSubmit({
				item_type: 'shortcut',
				title: title.trim() || m.semos_desktop_type_shortcut(),
				config: { href: href.trim() || '/semos/workspace', icon }
			});
		}
	}
</script>

{#if open}
	<dialog
		bind:this={dialogEl}
		aria-labelledby={titleId}
		onclose={onClose}
		class="fixed z-50 m-0 min-h-65 max-w-[92vw] min-w-[320px] resize overflow-auto rounded-2xl border border-white/25 bg-[#1b2432]/92 p-0 text-white shadow-2xl backdrop-blur-2xl"
	>
		<header
			use:movableDialog={anchor}
			class="flex cursor-move touch-none items-center justify-between border-b border-white/15 px-4 py-3 select-none"
		>
			<h2 id={titleId} class="text-sm font-semibold text-white">
				{editingItem ? m.semos_desktop_dialog_edit_title() : m.semos_desktop_dialog_add_title()}
			</h2>
			<button
				type="button"
				onclick={onClose}
				aria-label={m.semos_desktop_dialog_close()}
				class="rounded-full p-1 text-white/70 hover:bg-white/15 hover:text-white"
			>
				<X class="h-4 w-4" />
			</button>
		</header>

		<form onsubmit={handleSubmit} class="space-y-4 p-4 text-xs">
			{#if !editingItem}
				<div>
					<div class="mb-2 text-[11px] font-semibold tracking-wide text-white/65 uppercase">
						{m.semos_desktop_dialog_item_type()}
					</div>
					<div class="grid grid-cols-3 gap-2">
						<button
							type="button"
							onclick={() => (itemType = 'weather')}
							class="flex flex-col items-center gap-1.5 rounded-xl border px-3 py-2.5 transition-colors {itemType ===
							'weather'
								? 'border-sky-400 bg-sky-500/25 text-white'
								: 'border-white/15 bg-white/5 text-white/80 hover:bg-white/10'}"
						>
							<CloudSun class="h-5 w-5" />
							<span>{m.semos_desktop_type_weather()}</span>
						</button>
						<button
							type="button"
							onclick={() => (itemType = 'calendar')}
							class="flex flex-col items-center gap-1.5 rounded-xl border px-3 py-2.5 transition-colors {itemType ===
							'calendar'
								? 'border-sky-400 bg-sky-500/25 text-white'
								: 'border-white/15 bg-white/5 text-white/80 hover:bg-white/10'}"
						>
							<CalendarDays class="h-5 w-5" />
							<span>{m.semos_desktop_type_calendar()}</span>
						</button>
						<button
							type="button"
							onclick={() => (itemType = 'shortcut')}
							class="flex flex-col items-center gap-1.5 rounded-xl border px-3 py-2.5 transition-colors {itemType ===
							'shortcut'
								? 'border-sky-400 bg-sky-500/25 text-white'
								: 'border-white/15 bg-white/5 text-white/80 hover:bg-white/10'}"
						>
							<Folder class="h-5 w-5" />
							<span>{m.semos_desktop_type_shortcut()}</span>
						</button>
					</div>
				</div>
			{/if}

			{#if itemType === 'weather'}
				<div class="space-y-3">
					<label class="block">
						<span class="mb-1 block text-white/75">{m.semos_desktop_field_city()}</span>
						<input
							type="text"
							bind:value={city}
							placeholder={m.semos_desktop_field_city_placeholder()}
							class="w-full rounded-lg border border-white/20 bg-black/30 px-3 py-2 text-sm text-white placeholder:text-white/40 focus:border-sky-400 focus:outline-none"
						/>
					</label>
					<div>
						<span class="mb-1 block text-white/75">{m.semos_desktop_field_unit()}</span>
						<div class="flex gap-2">
							<button
								type="button"
								onclick={() => (unit = 'F')}
								class="flex-1 rounded-lg border py-1.5 font-medium transition-colors {unit === 'F'
									? 'border-sky-400 bg-sky-500/25 text-white'
									: 'border-white/15 bg-white/5 text-white/75 hover:bg-white/10'}"
							>
								{m.semos_desktop_unit_f()}
							</button>
							<button
								type="button"
								onclick={() => (unit = 'C')}
								class="flex-1 rounded-lg border py-1.5 font-medium transition-colors {unit === 'C'
									? 'border-sky-400 bg-sky-500/25 text-white'
									: 'border-white/15 bg-white/5 text-white/75 hover:bg-white/10'}"
							>
								{m.semos_desktop_unit_c()}
							</button>
						</div>
					</div>
				</div>
			{:else if itemType === 'calendar'}
				<label class="block">
					<span class="mb-1 block text-white/75">{m.semos_desktop_field_title()}</span>
					<input
						type="text"
						bind:value={title}
						placeholder={m.semos_desktop_type_calendar()}
						class="w-full rounded-lg border border-white/20 bg-black/30 px-3 py-2 text-sm text-white placeholder:text-white/40 focus:border-sky-400 focus:outline-none"
					/>
				</label>
			{:else}
				<div class="space-y-3">
					{#if apps.length > 0 && !editingItem}
						<div>
							<span class="mb-1.5 block text-white/75">{m.semos_desktop_field_quick_apps()}</span>
							<div class="flex flex-wrap gap-1.5">
								{#each apps as app (app.key)}
									<button
										type="button"
										onclick={() => selectPresetApp(app)}
										class="rounded-full border border-white/20 bg-white/10 px-2.5 py-1 text-[11px] text-white/90 hover:bg-sky-500/35"
									>
										{app.name}
									</button>
								{/each}
							</div>
						</div>
					{/if}
					<label class="block">
						<span class="mb-1 block text-white/75">{m.semos_desktop_field_title()}</span>
						<input
							type="text"
							bind:value={title}
							placeholder={m.semos_desktop_field_shortcut_placeholder()}
							class="w-full rounded-lg border border-white/20 bg-black/30 px-3 py-2 text-sm text-white placeholder:text-white/40 focus:border-sky-400 focus:outline-none"
						/>
					</label>
					<label class="block">
						<span class="mb-1 block text-white/75">{m.semos_desktop_field_url()}</span>
						<input
							type="text"
							bind:value={href}
							placeholder={m.semos_desktop_field_url_placeholder()}
							class="w-full rounded-lg border border-white/20 bg-black/30 px-3 py-2 text-sm text-white placeholder:text-white/40 focus:border-sky-400 focus:outline-none"
						/>
					</label>
				</div>
			{/if}

			<div class="flex items-center justify-end gap-2 pt-2">
				<button
					type="button"
					onclick={onClose}
					class="rounded-lg border border-white/20 px-3 py-1.5 font-medium text-white/80 hover:bg-white/10"
				>
					{m.semos_desktop_dialog_cancel()}
				</button>
				<button
					type="submit"
					disabled={busy}
					class="rounded-lg bg-sky-500 px-3.5 py-1.5 font-semibold text-white hover:bg-sky-400 disabled:opacity-50"
				>
					{editingItem ? m.semos_desktop_dialog_save() : m.semos_desktop_dialog_add()}
				</button>
			</div>
		</form>
	</dialog>
{/if}
