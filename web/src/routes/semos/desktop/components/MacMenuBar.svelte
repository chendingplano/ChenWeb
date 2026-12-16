<script lang="ts">
	import { onMount } from 'svelte';
	import { m } from '$lib/paraglide/messages.js';
	import { getLocale, setLocale } from '$lib/paraglide/runtime';
	import {
		Plus,
		Search,
		Globe,
		Image as ImageIcon,
		LayoutGrid,
		Maximize2,
		Check,
		Sparkles
	} from '@lucide/svelte';

	export interface WallpaperOption {
		id: string;
		label: string;
	}

	interface Props {
		wallpapers: WallpaperOption[];
		activeWallpaperId: string;
		alwaysShowDock: boolean;
		onSelectWallpaper: (id: string) => void;
		onCycleWallpaper: () => void;
		onToggleAlwaysShowDock: () => void;
		onOpenAddDialog: (anchor: DOMRect, presetType?: 'weather' | 'calendar' | 'shortcut') => void;
		onOpenLauncher: (anchor: DOMRect) => void;
		onRestoreDefaults: () => void;
		onArrangeItems: () => void;
		onToggleFullscreen: () => void;
		onBackToWorkspace: () => void;
	}

	let {
		wallpapers,
		activeWallpaperId,
		alwaysShowDock,
		onSelectWallpaper,
		onCycleWallpaper,
		onToggleAlwaysShowDock,
		onOpenAddDialog,
		onOpenLauncher,
		onRestoreDefaults,
		onArrangeItems,
		onToggleFullscreen,
		onBackToWorkspace
	}: Props = $props();

	type MenuKey = 'brand' | 'desktop' | 'file' | 'view' | 'help' | null;
	let openMenu = $state<MenuKey>(null);
	let menuBarEl = $state<HTMLElement>();
	let now = $state(new Date());

	onMount(() => {
		const timer = setInterval(() => {
			now = new Date();
		}, 15000);
		return () => clearInterval(timer);
	});

	const clockLabel = $derived(
		new Intl.DateTimeFormat(getLocale() === 'zh-cn' ? 'zh-CN' : 'en-US', {
			weekday: 'short',
			month: 'short',
			day: 'numeric',
			hour: 'numeric',
			minute: '2-digit'
		}).format(now)
	);

	function toggleMenu(key: MenuKey) {
		openMenu = openMenu === key ? null : key;
	}

	function closeMenus() {
		openMenu = null;
	}

	function handleWindowClick(e: MouseEvent) {
		if (!openMenu) return;
		if (menuBarEl && !menuBarEl.contains(e.target as Node)) {
			openMenu = null;
		}
	}

	function handleKeydown(e: KeyboardEvent) {
		if (e.key === 'Escape' && openMenu) {
			openMenu = null;
		}
	}

	function toggleLanguage() {
		const next = getLocale() === 'zh-cn' ? 'en' : 'zh-cn';
		void setLocale(next);
		closeMenus();
	}

	function triggerAdd(e: MouseEvent, preset?: 'weather' | 'calendar' | 'shortcut') {
		const rect = (e.currentTarget as HTMLElement).getBoundingClientRect();
		closeMenus();
		onOpenAddDialog(rect, preset);
	}
</script>

<svelte:window onclick={handleWindowClick} onkeydown={handleKeydown} />

<header
	bind:this={menuBarEl}
	class="relative z-40 flex h-7 w-full items-center justify-between border-b border-white/15 bg-black/28 px-3 text-[13px] text-white shadow-xs backdrop-blur-2xl"
>
	<!-- Top-left menus -->
	<nav aria-label={m.semos_desktop_menubar_aria()} class="flex items-center gap-0.5">
		<!-- Brand menu -->
		<div class="relative">
			<button
				type="button"
				onclick={() => toggleMenu('brand')}
				onmouseenter={() => {
					if (openMenu) openMenu = 'brand';
				}}
				aria-label={m.semos_desktop_menu_brand()}
				class="select-none flex h-6 items-center gap-1.5 rounded px-2 font-semibold transition-colors {openMenu ===
				'brand'
					? 'bg-white/25'
					: 'hover:bg-white/15'}"
			>
				<Sparkles class="h-3.5 w-3.5 text-amber-200" />
			</button>

			{#if openMenu === 'brand'}
				<div
					class="absolute top-7 left-0 z-50 min-w-52 rounded-xl border border-white/25 bg-[#1b2432]/88 p-1.5 text-xs text-white shadow-2xl backdrop-blur-2xl"
				>
					<div class="px-2.5 py-1.5 text-[11px] font-semibold text-white/65">
						{m.semos_desktop_brand_title()}
					</div>
					<div class="my-1 border-t border-white/15"></div>
					<div class="px-2.5 py-1 text-[10px] font-semibold tracking-wider uppercase text-white/50">
						{m.semos_desktop_style_heading()}
					</div>
					<button
						type="button"
						onclick={closeMenus}
						class="flex w-full items-center justify-between rounded-md px-2.5 py-1.5 text-left hover:bg-sky-500/75"
					>
						<span>{m.semos_desktop_style_mac()}</span>
						<Check class="h-3.5 w-3.5" />
					</button>
					<div class="my-1 border-t border-white/15"></div>
					<button
						type="button"
						onclick={toggleLanguage}
						class="flex w-full items-center justify-between rounded-md px-2.5 py-1.5 text-left hover:bg-sky-500/75"
					>
						<span>{m.semos_desktop_switch_language()}</span>
					</button>
					<button
						type="button"
						onclick={() => {
							closeMenus();
							onBackToWorkspace();
						}}
						class="flex w-full items-center justify-between rounded-md px-2.5 py-1.5 text-left hover:bg-sky-500/75"
					>
						<span>{m.semos_desktop_back_workspace()}</span>
					</button>
				</div>
			{/if}
		</div>

		<!-- Desktop menu (bold active app title) -->
		<div class="relative">
			<button
				type="button"
				onclick={() => toggleMenu('desktop')}
				onmouseenter={() => {
					if (openMenu) openMenu = 'desktop';
				}}
				class="select-none h-6 rounded px-2 font-bold tracking-tight transition-colors {openMenu ===
				'desktop'
					? 'bg-white/25'
					: 'hover:bg-white/15'}"
			>
				{m.semos_desktop_menu_desktop()}
			</button>

			{#if openMenu === 'desktop'}
				<div
					class="absolute top-7 left-0 z-50 min-w-52 rounded-xl border border-white/25 bg-[#1b2432]/88 p-1.5 text-xs text-white shadow-2xl backdrop-blur-2xl"
				>
					<button
						type="button"
						onclick={(e) => triggerAdd(e)}
						class="flex w-full items-center justify-between rounded-md px-2.5 py-1.5 text-left hover:bg-sky-500/75"
					>
						<span>{m.semos_desktop_add_item()}</span>
					</button>
					<button
						type="button"
						onclick={() => {
							closeMenus();
							onArrangeItems();
						}}
						class="flex w-full items-center justify-between rounded-md px-2.5 py-1.5 text-left hover:bg-sky-500/75"
					>
						<span>{m.semos_desktop_arrange_items()}</span>
					</button>
					<div class="my-1 border-t border-white/15"></div>
					<button
						type="button"
						onclick={() => {
							closeMenus();
							onRestoreDefaults();
						}}
						class="flex w-full items-center justify-between rounded-md px-2.5 py-1.5 text-left hover:bg-sky-500/75"
					>
						<span>{m.semos_desktop_restore_defaults()}</span>
					</button>
				</div>
			{/if}
		</div>

		<!-- File menu -->
		<div class="relative">
			<button
				type="button"
				onclick={() => toggleMenu('file')}
				onmouseenter={() => {
					if (openMenu) openMenu = 'file';
				}}
				class="select-none h-6 rounded px-2 font-medium transition-colors {openMenu === 'file'
					? 'bg-white/25'
					: 'hover:bg-white/15'}"
			>
				{m.semos_desktop_menu_file()}
			</button>

			{#if openMenu === 'file'}
				<div
					class="absolute top-7 left-0 z-50 min-w-52 rounded-xl border border-white/25 bg-[#1b2432]/88 p-1.5 text-xs text-white shadow-2xl backdrop-blur-2xl"
				>
					<button
						type="button"
						onclick={(e) => triggerAdd(e, 'weather')}
						class="flex w-full items-center justify-between rounded-md px-2.5 py-1.5 text-left hover:bg-sky-500/75"
					>
						<span>{m.semos_desktop_add_weather()}</span>
					</button>
					<button
						type="button"
						onclick={(e) => triggerAdd(e, 'calendar')}
						class="flex w-full items-center justify-between rounded-md px-2.5 py-1.5 text-left hover:bg-sky-500/75"
					>
						<span>{m.semos_desktop_add_calendar()}</span>
					</button>
					<button
						type="button"
						onclick={(e) => triggerAdd(e, 'shortcut')}
						class="flex w-full items-center justify-between rounded-md px-2.5 py-1.5 text-left hover:bg-sky-500/75"
					>
						<span>{m.semos_desktop_add_shortcut()}</span>
					</button>
				</div>
			{/if}
		</div>

		<!-- View menu -->
		<div class="relative">
			<button
				type="button"
				onclick={() => toggleMenu('view')}
				onmouseenter={() => {
					if (openMenu) openMenu = 'view';
				}}
				class="select-none h-6 rounded px-2 font-medium transition-colors {openMenu === 'view'
					? 'bg-white/25'
					: 'hover:bg-white/15'}"
			>
				{m.semos_desktop_menu_view()}
			</button>

			{#if openMenu === 'view'}
				<div
					class="absolute top-7 left-0 z-50 min-w-52 rounded-xl border border-white/25 bg-[#1b2432]/88 p-1.5 text-xs text-white shadow-2xl backdrop-blur-2xl"
				>
					<div class="px-2.5 py-1 text-[10px] font-semibold tracking-wider uppercase text-white/50">
						{m.semos_desktop_wallpaper_heading()}
					</div>
					{#each wallpapers as wp (wp.id)}
						<button
							type="button"
							onclick={() => {
								onSelectWallpaper(wp.id);
								closeMenus();
							}}
							class="flex w-full items-center justify-between rounded-md px-2.5 py-1.5 text-left hover:bg-sky-500/75"
						>
							<span>{wp.label}</span>
							{#if activeWallpaperId === wp.id}
								<Check class="h-3.5 w-3.5" />
							{/if}
						</button>
					{/each}
					<div class="my-1 border-t border-white/15"></div>
					<button
						type="button"
						onclick={() => {
							onToggleAlwaysShowDock();
							closeMenus();
						}}
						class="flex w-full items-center justify-between rounded-md px-2.5 py-1.5 text-left hover:bg-sky-500/75"
					>
						<span>{m.semos_desktop_pin_taskbar()}</span>
						{#if alwaysShowDock}
							<Check class="h-3.5 w-3.5" />
						{/if}
					</button>
					<button
						type="button"
						onclick={() => {
							closeMenus();
							onToggleFullscreen();
						}}
						class="flex w-full items-center justify-between rounded-md px-2.5 py-1.5 text-left hover:bg-sky-500/75"
					>
						<span>{m.semos_desktop_toggle_fullscreen()}</span>
					</button>
				</div>
			{/if}
		</div>

		<!-- Help menu -->
		<div class="relative">
			<button
				type="button"
				onclick={() => toggleMenu('help')}
				onmouseenter={() => {
					if (openMenu) openMenu = 'help';
				}}
				class="select-none h-6 rounded px-2 font-medium transition-colors {openMenu === 'help'
					? 'bg-white/25'
					: 'hover:bg-white/15'}"
			>
				{m.semos_desktop_menu_help()}
			</button>

			{#if openMenu === 'help'}
				<div
					class="absolute top-7 left-0 z-50 w-64 rounded-xl border border-white/25 bg-[#1b2432]/88 p-3 text-xs text-white/90 shadow-2xl backdrop-blur-2xl"
				>
					<div class="font-semibold text-white">{m.semos_desktop_help_title()}</div>
					<p class="mt-1.5 leading-relaxed text-white/75">{m.semos_desktop_help_body()}</p>
				</div>
			{/if}
		</div>
	</nav>

	<!-- Top-right small tool icons + clock -->
	<div class="flex items-center gap-1">
		<button
			type="button"
			onclick={(e) => onOpenAddDialog(e.currentTarget.getBoundingClientRect())}
			title={m.semos_desktop_add_item()}
			aria-label={m.semos_desktop_add_item()}
			class="select-none flex h-6 w-6 items-center justify-center rounded transition-colors hover:bg-white/20"
		>
			<Plus class="h-3.5 w-3.5" />
		</button>
		<button
			type="button"
			onclick={(e) => onOpenLauncher(e.currentTarget.getBoundingClientRect())}
			title={m.semos_desktop_tool_search()}
			aria-label={m.semos_desktop_tool_search()}
			class="select-none flex h-6 w-6 items-center justify-center rounded transition-colors hover:bg-white/20"
		>
			<Search class="h-3.5 w-3.5" />
		</button>
		<button
			type="button"
			onclick={toggleLanguage}
			title={m.semos_desktop_switch_language()}
			aria-label={m.semos_desktop_switch_language()}
			class="select-none flex h-6 w-6 items-center justify-center rounded transition-colors hover:bg-white/20"
		>
			<Globe class="h-3.5 w-3.5" />
		</button>
		<button
			type="button"
			onclick={onCycleWallpaper}
			title={m.semos_desktop_tool_wallpaper()}
			aria-label={m.semos_desktop_tool_wallpaper()}
			class="select-none flex h-6 w-6 items-center justify-center rounded transition-colors hover:bg-white/20"
		>
			<ImageIcon class="h-3.5 w-3.5" />
		</button>
		<button
			type="button"
			onclick={onToggleFullscreen}
			title={m.semos_desktop_toggle_fullscreen()}
			aria-label={m.semos_desktop_toggle_fullscreen()}
			class="select-none flex h-6 w-6 items-center justify-center rounded transition-colors hover:bg-white/20"
		>
			<Maximize2 class="h-3.5 w-3.5" />
		</button>
		<button
			type="button"
			onclick={onBackToWorkspace}
			title={m.semos_desktop_back_workspace()}
			aria-label={m.semos_desktop_back_workspace()}
			class="select-none flex h-6 w-6 items-center justify-center rounded transition-colors hover:bg-white/20"
		>
			<LayoutGrid class="h-3.5 w-3.5" />
		</button>
		<span class="ml-1.5 text-xs font-medium tabular-nums text-white/95">
			{clockLabel}
		</span>
	</div>
</header>
