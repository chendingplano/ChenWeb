<script lang="ts">
	import { m } from '$lib/paraglide/messages.js';
	import { getLocale } from '$lib/paraglide/runtime';
	import { movableDialog, type DialogRect } from '$lib/components/shared-ui/movable-dialog';
	import type {
		DesktopApp,
		DesktopAppCategory,
		DesktopItemType
	} from '$lib/services/desktopService';
	import {
		BookOpen,
		Bot,
		CloudSun,
		Code2,
		Ellipsis,
		FileCheck2,
		FileSearch,
		LayoutGrid,
		Layers,
		Network,
		NotebookText,
		Pin,
		PinOff,
		PenLine,
		RefreshCw,
		Search,
		Workflow,
		X
	} from '@lucide/svelte';

	interface Props {
		open: boolean;
		pinned?: boolean;
		anchor?: DOMRect;
		initialRect?: DialogRect;
		onRectChange?: (rect: DialogRect) => void;
		onTogglePin?: () => void;
		selectedCategorySlug?: string;
		query?: string;
		categories: DesktopAppCategory[];
		apps: DesktopApp[];
		loading?: boolean;
		onClose: () => void;
		onRefresh: () => void;
		onLaunchWidget: (widgetType: DesktopItemType, anchor: DOMRect) => void;
		onLaunchDesktopApp: (app: DesktopApp, anchor: DOMRect) => void;
	}

	let {
		open,
		pinned = false,
		anchor,
		initialRect,
		onRectChange,
		onTogglePin,
		selectedCategorySlug = $bindable('all'),
		query = $bindable(''),
		categories,
		apps,
		loading = false,
		onClose,
		onRefresh,
		onLaunchWidget,
		onLaunchDesktopApp
	}: Props = $props();

	const titleId = $props.id();
	let dialogEl = $state<HTMLDialogElement>();
	let menuOpen = $state(false);

	const isZh = $derived(getLocale() === 'zh-cn');

	const today = new Date();
	const todayWeekday = $derived(
		today.toLocaleDateString(isZh ? 'zh-CN' : 'en-US', { weekday: 'short' })
	);
	const todayDay = today.getDate();

	$effect(() => {
		if (open) {
			menuOpen = false;
			if (dialogEl && !dialogEl.open) dialogEl.show();
		} else if (dialogEl?.open) {
			dialogEl.close();
		}
	});

	function categoryLabel(cat: DesktopAppCategory): string {
		return isZh && cat.name_zh ? cat.name_zh : cat.name;
	}

	function appName(app: DesktopApp): string {
		return isZh && app.name_zh ? app.name_zh : app.name;
	}

	function appDescription(app: DesktopApp): string {
		return isZh && app.description_zh ? app.description_zh : app.description;
	}

	const featuredApps = $derived(apps.filter((a) => a.is_featured));

	const showFeaturedRow = $derived(
		selectedCategorySlug === 'all' && query.trim() === '' && featuredApps.length > 0
	);

	const filteredApps = $derived.by(() => {
		const q = query.trim().toLowerCase();
		return apps.filter((a) => {
			if (selectedCategorySlug !== 'all' && a.category_slug !== selectedCategorySlug) {
				return false;
			}
			if (!q) return true;
			return (
				a.name.toLowerCase().includes(q) ||
				a.name_zh.toLowerCase().includes(q) ||
				a.description.toLowerCase().includes(q) ||
				a.description_zh.toLowerCase().includes(q) ||
				a.app_key.toLowerCase().includes(q) ||
				a.category_name.toLowerCase().includes(q)
			);
		});
	});

	function handleWidgetClick(app: DesktopApp, e: MouseEvent) {
		const rect = (e.currentTarget as HTMLElement).getBoundingClientRect();
		const targetType: DesktopItemType =
			app.widget_type === 'weather' || app.widget_type === 'calendar'
				? app.widget_type
				: 'shortcut';
		if (!pinned) onClose();
		onLaunchWidget(targetType, rect);
	}

	function handleDesktopAppClick(app: DesktopApp, e: MouseEvent) {
		const rect = (e.currentTarget as HTMLElement).getBoundingClientRect();
		if (!pinned) onClose();
		onLaunchDesktopApp(app, rect);
	}
</script>

{#snippet appIconTile(app: DesktopApp)}
	{#if app.icon === 'calendar-days'}
		<div
			class="flex h-14 w-14 flex-col overflow-hidden rounded-[15px] border border-black/10 bg-white shadow-[0_6px_16px_rgba(15,23,42,0.18)] transition-transform duration-150 group-hover:scale-105"
		>
			<div
				class="flex h-4.5 items-center justify-center bg-linear-to-b from-rose-500 to-red-600 text-[9px] font-bold tracking-wide text-white uppercase"
			>
				{todayWeekday}
			</div>
			<div class="flex flex-1 items-center justify-center text-[24px] leading-none font-semibold text-slate-900">
				{todayDay}
			</div>
		</div>
	{:else}
		<div
			class="flex h-14 w-14 items-center justify-center rounded-[15px] border border-white/45 bg-linear-to-br {app.color_gradient ||
				'from-sky-400 to-blue-600'} text-white shadow-[0_6px_16px_rgba(15,23,42,0.22)] transition-transform duration-150 group-hover:scale-105"
		>
			{#if app.icon === 'cloud-sun'}
				<CloudSun class="h-7 w-7" />
			{:else if app.icon === 'notebook-text'}
				<NotebookText class="h-7 w-7" />
			{:else if app.icon === 'book-open'}
				<BookOpen class="h-7 w-7" />
			{:else if app.icon === 'code-2'}
				<Code2 class="h-7 w-7" />
			{:else if app.icon === 'search'}
				<Search class="h-7 w-7" />
			{:else if app.icon === 'file-check-2'}
				<FileCheck2 class="h-7 w-7" />
			{:else if app.icon === 'network'}
				<Network class="h-7 w-7" />
			{:else if app.icon === 'workflow'}
				<Workflow class="h-7 w-7" />
			{:else if app.icon === 'bot'}
				<Bot class="h-7 w-7" />
			{:else if app.icon === 'pen-line'}
				<PenLine class="h-7 w-7" />
			{:else if app.icon === 'file-search'}
				<FileSearch class="h-7 w-7" />
			{:else}
				<Layers class="h-7 w-7" />
			{/if}
		</div>
	{/if}
{/snippet}

{#snippet appGridItem(app: DesktopApp)}
	{@const label = appName(app)}
	{@const desc = appDescription(app)}
	{#if app.app_type === 'widget'}
		<button
			type="button"
			onclick={(e) => handleWidgetClick(app, e)}
			title={desc || label}
			aria-label={label}
			class="group flex w-full flex-col items-center gap-1.5 rounded-xl p-1.5 text-center transition-colors hover:bg-black/6 focus:outline-none focus-visible:ring-2 focus-visible:ring-sky-500"
		>
			{@render appIconTile(app)}
			<span class="w-full truncate text-[11px] font-medium text-slate-800">{label}</span>
		</button>
	{:else if app.app_type === 'desktop_app' || app.app_key === 'doc_viewer'}
		<button
			type="button"
			onclick={(e) => handleDesktopAppClick(app, e)}
			title={desc || label}
			aria-label={label}
			class="group flex w-full flex-col items-center gap-1.5 rounded-xl p-1.5 text-center transition-colors hover:bg-black/6 focus:outline-none focus-visible:ring-2 focus-visible:ring-sky-500"
		>
			{@render appIconTile(app)}
			<span class="w-full truncate text-[11px] font-medium text-slate-800">{label}</span>
		</button>
	{:else}
		<a
			href={app.href}
			target="_blank"
			rel="noopener noreferrer"
			onclick={() => {
				if (!pinned) onClose();
			}}
			title={desc || label}
			aria-label={label}
			class="group flex w-full flex-col items-center gap-1.5 rounded-xl p-1.5 text-center transition-colors hover:bg-black/6 focus:outline-none focus-visible:ring-2 focus-visible:ring-sky-500"
		>
			{@render appIconTile(app)}
			<span class="w-full truncate text-[11px] font-medium text-slate-800">{label}</span>
		</a>
	{/if}
{/snippet}

{#if open}
	<dialog
		bind:this={dialogEl}
		aria-labelledby={titleId}
		onclose={onClose}
		class="select-text fixed z-50 m-0 flex max-h-[82vh] min-h-85 w-[min(680px,92vw)] max-w-[94vw] min-w-90 resize flex-col overflow-hidden rounded-[22px] border border-white/65 bg-white/86 p-0 text-slate-900 shadow-[0_24px_70px_rgba(0,0,0,0.42)] backdrop-blur-2xl"
	>
		<!-- Top Header (macOS Applications style, draggable) -->
		<header
			use:movableDialog={{ anchor, initialRect, onRectChange }}
			class="flex cursor-move touch-none items-center justify-between gap-3 px-4 pt-3.5 pb-2.5 select-none"
		>
			<div class="flex items-center gap-2">
				<LayoutGrid class="h-5 w-5 text-slate-700" />
				<h2 id={titleId} class="text-base font-semibold tracking-tight text-slate-900">
					{m.semos_desktop_apps_dialog_title()}
				</h2>
			</div>

			<div class="flex items-center gap-1.5">
				<button
					type="button"
					onclick={() => onTogglePin?.()}
					aria-pressed={pinned}
					title={pinned ? m.semos_desktop_apps_unpin() : m.semos_desktop_apps_pin()}
					aria-label={pinned ? m.semos_desktop_apps_unpin() : m.semos_desktop_apps_pin()}
					class="flex h-7 w-7 items-center justify-center rounded-full border transition-colors {pinned
						? 'border-sky-500/60 bg-sky-500 text-white hover:bg-sky-600'
						: 'border-black/12 bg-black/4 text-slate-700 hover:bg-black/10'}"
				>
					{#if pinned}
						<PinOff class="h-3.5 w-3.5" />
					{:else}
						<Pin class="h-3.5 w-3.5" />
					{/if}
				</button>

				<div class="relative">
					<Search
						class="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2 text-slate-400"
					/>
					<input
						type="search"
						bind:value={query}
						placeholder={m.semos_desktop_apps_search_placeholder()}
						class="w-38 rounded-full border border-black/10 bg-black/5 py-1 pr-2.5 pl-8 text-xs text-slate-800 placeholder:text-slate-400 focus:w-48 focus:border-sky-500/60 focus:bg-white/90 focus:outline-none sm:w-44"
					/>
				</div>

				<div class="relative">
					<button
						type="button"
						onclick={() => (menuOpen = !menuOpen)}
						title={m.semos_desktop_apps_more()}
						aria-label={m.semos_desktop_apps_more()}
						class="flex h-7 w-7 items-center justify-center rounded-full border border-black/12 bg-black/4 text-slate-700 transition-colors hover:bg-black/10"
					>
						<Ellipsis class="h-4 w-4" />
					</button>
					{#if menuOpen}
						<div
							class="absolute top-8 right-0 z-20 min-w-36 rounded-xl border border-black/10 bg-white/95 p-1 text-xs text-slate-800 shadow-xl backdrop-blur-xl"
						>
							<button
								type="button"
								onclick={() => {
									menuOpen = false;
									onRefresh();
								}}
								class="flex w-full items-center gap-2 rounded-lg px-2.5 py-1.5 text-left hover:bg-sky-500 hover:text-white"
							>
								<RefreshCw class="h-3.5 w-3.5" />
								<span>{m.semos_desktop_apps_refresh()}</span>
							</button>
						</div>
					{/if}
				</div>

				<button
					type="button"
					onclick={onClose}
					title={m.semos_desktop_dialog_close()}
					aria-label={m.semos_desktop_dialog_close()}
					class="flex h-7 w-7 items-center justify-center rounded-full border border-black/12 bg-black/4 text-slate-700 transition-colors hover:bg-black/10"
				>
					<X class="h-3.5 w-3.5" />
				</button>
			</div>
		</header>

		<!-- Category Filter Pills -->
		<div class="flex items-center gap-1.5 overflow-x-auto px-4 pb-3 select-none">
			<button
				type="button"
				onclick={() => (selectedCategorySlug = 'all')}
				class="shrink-0 rounded-full px-3 py-1 text-xs font-medium transition-colors {selectedCategorySlug ===
				'all'
					? 'bg-slate-900 text-white shadow-xs'
					: 'bg-black/6 text-slate-700 hover:bg-black/12'}"
			>
				{m.semos_desktop_apps_category_all()}
			</button>
			{#each categories as cat (cat.id)}
				<button
					type="button"
					onclick={() => (selectedCategorySlug = cat.slug)}
					class="shrink-0 rounded-full px-3 py-1 text-xs font-medium transition-colors {selectedCategorySlug ===
					cat.slug
						? 'bg-slate-900 text-white shadow-xs'
						: 'bg-black/6 text-slate-700 hover:bg-black/12'}"
				>
					{categoryLabel(cat)}
				</button>
			{/each}
		</div>

		<!-- Scrollable App Grid Area -->
		<div class="min-h-0 flex-1 overflow-y-auto px-4 pb-4">
			{#if loading && apps.length === 0}
				<div class="py-12 text-center text-xs text-slate-500">
					{m.semos_desktop_apps_loading()}
				</div>
			{:else}
				<!-- Featured / Suggested Top Row (matches macOS Applications top row) -->
				{#if showFeaturedRow}
					<div class="grid grid-cols-4 gap-x-2 gap-y-3 pb-3 sm:grid-cols-6">
						{#each featuredApps as app (app.id)}
							{@render appGridItem(app)}
						{/each}
					</div>
					<div class="mb-3 border-t border-black/10"></div>
				{/if}

				<!-- Main Applications Grid -->
				{#if filteredApps.length === 0}
					<div class="py-10 text-center text-xs text-slate-500">
						{m.semos_desktop_apps_empty()}
					</div>
				{:else}
					<div class="grid grid-cols-4 gap-x-2 gap-y-3 sm:grid-cols-6">
						{#each filteredApps as app (app.id)}
							{@render appGridItem(app)}
						{/each}
					</div>
				{/if}
			{/if}
		</div>
	</dialog>
{/if}
