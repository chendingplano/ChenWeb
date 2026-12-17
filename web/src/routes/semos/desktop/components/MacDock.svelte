<script lang="ts">
	import { m } from '$lib/paraglide/messages.js';
	import type { WorkspaceApp } from '$lib/services/siteConfigService';
	import {
		BookOpen,
		Code2,
		Search,
		FileCheck2,
		Layers,
		CloudSun,
		CalendarDays,
		Plus,
		LayoutGrid,
		Sparkles
	} from '@lucide/svelte';

	interface Props {
		apps: WorkspaceApp[];
		alwaysVisible: boolean;
		appsDialogOpen: boolean;
		desktopAppKeys?: Set<string>;
		openAppKeys?: Set<string>;
		onToggleAppsDialog: (anchor: DOMRect) => void;
		onLaunchApp?: (app: WorkspaceApp, anchor: DOMRect) => void;
		onOpenAddDialog: (anchor: DOMRect, presetType?: 'weather' | 'calendar' | 'shortcut') => void;
		onBackToWorkspace: () => void;
	}

	let {
		apps,
		alwaysVisible,
		appsDialogOpen,
		desktopAppKeys,
		openAppKeys,
		onToggleAppsDialog,
		onLaunchApp,
		onOpenAddDialog,
		onBackToWorkspace
	}: Props = $props();

	let hovered = $state(false);
	let hideTimer: ReturnType<typeof setTimeout> | null = null;

	const visible = $derived(alwaysVisible || hovered);

	function showDock() {
		if (hideTimer) {
			clearTimeout(hideTimer);
			hideTimer = null;
		}
		hovered = true;
	}

	function scheduleHideDock() {
		if (hideTimer) clearTimeout(hideTimer);
		hideTimer = setTimeout(() => {
			hovered = false;
			hideTimer = null;
		}, 380);
	}

	const appGradients = [
		'from-sky-400 to-blue-600',
		'from-indigo-400 to-violet-600',
		'from-emerald-400 to-teal-600',
		'from-amber-400 to-orange-600',
		'from-rose-400 to-pink-600',
		'from-cyan-400 to-sky-600'
	];

	function gradientFor(idx: number): string {
		return appGradients[idx % appGradients.length];
	}

	function iconKind(key: string): 'book' | 'code' | 'search' | 'review' | 'layers' {
		const k = key.toLowerCase();
		if (k.includes('knowledge') || k.includes('doc')) return 'book';
		if (k.includes('dev')) return 'code';
		if (k.includes('search')) return 'search';
		if (k.includes('review')) return 'review';
		return 'layers';
	}
</script>

<!-- Bottom-edge trigger zone: moving mouse to bottom of desktop reveals the task bar -->
<div
	role="presentation"
	onmouseenter={showDock}
	class="fixed right-0 bottom-0 left-0 z-40 h-5"
></div>

<!-- Floating macOS-style task bar / dock -->
<div
	role="toolbar"
	aria-label={m.semos_desktop_taskbar_aria()}
	tabindex="-1"
	onmouseenter={showDock}
	onmouseleave={scheduleHideDock}
	class="fixed bottom-3 left-1/2 z-50 -translate-x-1/2 transition-all duration-300 ease-out {visible
		? 'pointer-events-auto translate-y-0 opacity-100'
		: 'pointer-events-none translate-y-[130%] opacity-0'}"
>
	<div
		class="flex items-end gap-2 rounded-[22px] border border-white/30 bg-white/18 px-3 py-2 shadow-[0_18px_45px_rgba(0,0,0,0.42)] backdrop-blur-2xl"
	>
		<!-- Workspace Home -->
		<button
			type="button"
			onclick={onBackToWorkspace}
			title={m.semos_desktop_back_workspace()}
			aria-label={m.semos_desktop_back_workspace()}
			class="group select-none relative flex flex-col items-center transition-transform duration-200 ease-out hover:-translate-y-2 hover:scale-120"
		>
			<span
				class="pointer-events-none absolute -top-9 rounded-md border border-white/25 bg-black/75 px-2 py-0.5 text-[11px] font-medium whitespace-nowrap text-white opacity-0 shadow-md backdrop-blur-md transition-opacity duration-150 group-hover:opacity-100"
			>
				{m.semos_desktop_back_workspace()}
			</span>
			<div
				class="flex h-11 w-11 items-center justify-center rounded-[13px] border border-white/35 bg-linear-to-br from-slate-700 to-slate-900 text-amber-200 shadow-md"
			>
				<LayoutGrid class="h-6 w-6" />
			</div>
			<span class="mt-1 h-1 w-1 rounded-full bg-white/80"></span>
		</button>

		<!-- Apps Launcher (macOS Dock Apps icon) -->
		<button
			type="button"
			onclick={(e) => onToggleAppsDialog(e.currentTarget.getBoundingClientRect())}
			title={m.semos_desktop_apps_title()}
			aria-label={m.semos_desktop_apps_title()}
			aria-expanded={appsDialogOpen}
			class="group select-none relative flex flex-col items-center transition-transform duration-200 ease-out hover:-translate-y-2 hover:scale-120"
		>
			<span
				class="pointer-events-none absolute -top-9 rounded-md border border-white/25 bg-black/75 px-2 py-0.5 text-[11px] font-medium whitespace-nowrap text-white opacity-0 shadow-md backdrop-blur-md transition-opacity duration-150 group-hover:opacity-100"
			>
				{m.semos_desktop_apps_title()}
			</span>
			<div
				class="flex h-11 w-11 flex-col items-center justify-center gap-1 rounded-[13px] border border-white/75 bg-linear-to-b from-white to-slate-100 p-1.5 shadow-md"
			>
				<!-- Mini search pill -->
				<div class="h-1.5 w-7 rounded-full bg-slate-300/90"></div>
				<!-- Mini 3x2 colorful app grid -->
				<div class="grid grid-cols-3 gap-0.75">
					<span class="h-2 w-2 rounded-[3px] bg-amber-400"></span>
					<span class="h-2 w-2 rounded-[3px] bg-rose-400"></span>
					<span class="h-2 w-2 rounded-[3px] bg-cyan-400"></span>
					<span class="h-2 w-2 rounded-[3px] bg-violet-400"></span>
					<span class="h-2 w-2 rounded-[3px] bg-sky-500"></span>
					<span class="h-2 w-2 rounded-[3px] bg-slate-400"></span>
				</div>
			</div>
			<span
				class="mt-1 h-1 w-1 rounded-full {appsDialogOpen ? 'bg-white' : 'bg-transparent'}"
			></span>
		</button>

		<!-- SemOS Workspace Apps -->
		{#each apps as app, idx (app.key)}
			{@const kind = iconKind(app.key)}
			{#if desktopAppKeys?.has(app.key)}
				<button
					type="button"
					onclick={(e) => onLaunchApp?.(app, e.currentTarget.getBoundingClientRect())}
					title={app.name}
					aria-label={app.name}
					aria-expanded={openAppKeys?.has(app.key) ?? false}
					class="group select-none relative flex flex-col items-center transition-transform duration-200 ease-out hover:-translate-y-2 hover:scale-120"
				>
					<span
						class="pointer-events-none absolute -top-9 rounded-md border border-white/25 bg-black/75 px-2 py-0.5 text-[11px] font-medium whitespace-nowrap text-white opacity-0 shadow-md backdrop-blur-md transition-opacity duration-150 group-hover:opacity-100"
					>
						{app.name}
					</span>
					<div
						class="flex h-11 w-11 items-center justify-center rounded-[13px] border border-white/30 bg-linear-to-br {gradientFor(
							idx
						)} text-white shadow-md"
					>
						{#if kind === 'book'}
							<BookOpen class="h-6 w-6" />
						{:else if kind === 'code'}
							<Code2 class="h-6 w-6" />
						{:else if kind === 'search'}
							<Search class="h-6 w-6" />
						{:else if kind === 'review'}
							<FileCheck2 class="h-6 w-6" />
						{:else}
							<Layers class="h-6 w-6" />
						{/if}
					</div>
					<span
						class="mt-1 h-1 w-1 rounded-full {openAppKeys?.has(app.key)
							? 'bg-white'
							: 'bg-white/75'}"
					></span>
				</button>
			{:else}
				<a
					href={app.href}
					target="_blank"
					rel="noopener noreferrer"
					title={app.name}
					aria-label={app.name}
					class="group select-none relative flex flex-col items-center transition-transform duration-200 ease-out hover:-translate-y-2 hover:scale-120"
				>
					<span
						class="pointer-events-none absolute -top-9 rounded-md border border-white/25 bg-black/75 px-2 py-0.5 text-[11px] font-medium whitespace-nowrap text-white opacity-0 shadow-md backdrop-blur-md transition-opacity duration-150 group-hover:opacity-100"
					>
						{app.name}
					</span>
					<div
						class="flex h-11 w-11 items-center justify-center rounded-[13px] border border-white/30 bg-linear-to-br {gradientFor(
							idx
						)} text-white shadow-md"
					>
						{#if kind === 'book'}
							<BookOpen class="h-6 w-6" />
						{:else if kind === 'code'}
							<Code2 class="h-6 w-6" />
						{:else if kind === 'search'}
							<Search class="h-6 w-6" />
						{:else if kind === 'review'}
							<FileCheck2 class="h-6 w-6" />
						{:else}
							<Layers class="h-6 w-6" />
						{/if}
					</div>
					<span class="mt-1 h-1 w-1 rounded-full bg-white/75"></span>
				</a>
			{/if}
		{/each}

		<!-- Divider -->
		<div class="mx-1 mb-2 h-9 w-px bg-white/30" aria-hidden="true"></div>

		<!-- Quick add Weather -->
		<button
			type="button"
			onclick={(e) => onOpenAddDialog(e.currentTarget.getBoundingClientRect(), 'weather')}
			title={m.semos_desktop_add_weather()}
			aria-label={m.semos_desktop_add_weather()}
			class="group select-none relative flex flex-col items-center transition-transform duration-200 ease-out hover:-translate-y-2 hover:scale-120"
		>
			<span
				class="pointer-events-none absolute -top-9 rounded-md border border-white/25 bg-black/75 px-2 py-0.5 text-[11px] font-medium whitespace-nowrap text-white opacity-0 shadow-md backdrop-blur-md transition-opacity duration-150 group-hover:opacity-100"
			>
				{m.semos_desktop_add_weather()}
			</span>
			<div
				class="flex h-11 w-11 items-center justify-center rounded-[13px] border border-white/30 bg-linear-to-br from-sky-300 to-blue-500 text-white shadow-md"
			>
				<CloudSun class="h-6 w-6" />
			</div>
			<span class="mt-1 h-1 w-1 rounded-full bg-transparent"></span>
		</button>

		<!-- Quick add Calendar -->
		<button
			type="button"
			onclick={(e) => onOpenAddDialog(e.currentTarget.getBoundingClientRect(), 'calendar')}
			title={m.semos_desktop_add_calendar()}
			aria-label={m.semos_desktop_add_calendar()}
			class="group select-none relative flex flex-col items-center transition-transform duration-200 ease-out hover:-translate-y-2 hover:scale-120"
		>
			<span
				class="pointer-events-none absolute -top-9 rounded-md border border-white/25 bg-black/75 px-2 py-0.5 text-[11px] font-medium whitespace-nowrap text-white opacity-0 shadow-md backdrop-blur-md transition-opacity duration-150 group-hover:opacity-100"
			>
				{m.semos_desktop_add_calendar()}
			</span>
			<div
				class="flex h-11 w-11 items-center justify-center rounded-[13px] border border-white/30 bg-linear-to-br from-rose-400 to-red-600 text-white shadow-md"
			>
				<CalendarDays class="h-6 w-6" />
			</div>
			<span class="mt-1 h-1 w-1 rounded-full bg-transparent"></span>
		</button>

		<!-- Add any desktop item -->
		<button
			type="button"
			onclick={(e) => onOpenAddDialog(e.currentTarget.getBoundingClientRect())}
			title={m.semos_desktop_add_item()}
			aria-label={m.semos_desktop_add_item()}
			class="group select-none relative flex flex-col items-center transition-transform duration-200 ease-out hover:-translate-y-2 hover:scale-120"
		>
			<span
				class="pointer-events-none absolute -top-9 rounded-md border border-white/25 bg-black/75 px-2 py-0.5 text-[11px] font-medium whitespace-nowrap text-white opacity-0 shadow-md backdrop-blur-md transition-opacity duration-150 group-hover:opacity-100"
			>
				{m.semos_desktop_add_item()}
			</span>
			<div
				class="flex h-11 w-11 items-center justify-center rounded-[13px] border border-white/35 bg-white/20 text-white shadow-md"
			>
				<Plus class="h-6 w-6" />
			</div>
			<span class="mt-1 h-1 w-1 rounded-full bg-transparent"></span>
		</button>

		<!-- Brand badge -->
		<div
			class="hidden h-11 w-11 items-center justify-center rounded-[13px] border border-white/20 bg-black/25 text-amber-200/80 sm:flex"
			title={m.semos_desktop_brand_title()}
		>
			<Sparkles class="h-5 w-5" />
		</div>
	</div>
</div>
