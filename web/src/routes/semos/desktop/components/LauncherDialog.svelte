<script lang="ts">
	import { m } from '$lib/paraglide/messages.js';
	import { movableDialog, type DialogRect } from '$lib/components/shared-ui/movable-dialog';
	import type { WorkspaceApp } from '$lib/services/siteConfigService';
	import { Search, ArrowUpRight, X } from '@lucide/svelte';

	interface Props {
		open: boolean;
		anchor?: DOMRect;
		initialRect?: DialogRect;
		onRectChange?: (rect: DialogRect) => void;
		query?: string;
		apps: WorkspaceApp[];
		desktopAppKeys?: Set<string>;
		onLaunchApp?: (app: WorkspaceApp, anchor: DOMRect) => void;
		onClose: () => void;
	}

	let {
		open,
		anchor,
		initialRect,
		onRectChange,
		query = $bindable(''),
		apps,
		desktopAppKeys,
		onLaunchApp,
		onClose
	}: Props = $props();

	const titleId = $props.id();
	let dialogEl = $state<HTMLDialogElement>();

	$effect(() => {
		if (open) {
			if (dialogEl && !dialogEl.open) dialogEl.show();
		} else if (dialogEl?.open) {
			dialogEl.close();
		}
	});

	const filtered = $derived.by(() => {
		const q = query.trim().toLowerCase();
		if (!q) return apps;
		return apps.filter(
			(a) =>
				a.name.toLowerCase().includes(q) ||
				a.description.toLowerCase().includes(q) ||
				a.key.toLowerCase().includes(q)
		);
	});
</script>

{#if open}
	<dialog
		bind:this={dialogEl}
		aria-labelledby={titleId}
		onclose={onClose}
		class="fixed z-50 m-0 min-h-55 max-w-[92vw] min-w-85 resize overflow-auto rounded-2xl border border-white/25 bg-[#1b2432]/92 p-0 text-white shadow-2xl backdrop-blur-2xl"
	>
		<header
			use:movableDialog={{ anchor, initialRect, onRectChange }}
			class="flex cursor-move touch-none items-center justify-between border-b border-white/15 px-4 py-2.5 select-none"
		>
			<div class="flex items-center gap-2">
				<Search class="h-4 w-4 text-sky-300" />
				<h2 id={titleId} class="text-xs font-semibold text-white">
					{m.semos_desktop_launcher_title()}
				</h2>
			</div>
			<button
				type="button"
				onclick={onClose}
				aria-label={m.semos_desktop_dialog_close()}
				class="rounded-full p-1 text-white/70 hover:bg-white/15 hover:text-white"
			>
				<X class="h-4 w-4" />
			</button>
		</header>

		<div class="p-3">
			<input
				type="search"
				bind:value={query}
				placeholder={m.semos_desktop_launcher_placeholder()}
				class="w-full rounded-lg border border-white/20 bg-black/30 px-3 py-2 text-sm text-white placeholder:text-white/45 focus:border-sky-400 focus:outline-none"
			/>

			<ul class="mt-2.5 max-h-64 space-y-1 overflow-y-auto">
				{#if filtered.length === 0}
					<li class="px-2 py-4 text-center text-xs text-white/55">
						{m.semos_desktop_launcher_empty()}
					</li>
				{:else}
					{#each filtered as app (app.key)}
						<li>
							{#if desktopAppKeys?.has(app.key)}
								<button
									type="button"
									onclick={(e) => {
										const rect = e.currentTarget.getBoundingClientRect();
										onClose();
										onLaunchApp?.(app, rect);
									}}
									class="flex w-full items-center justify-between gap-3 rounded-lg px-2.5 py-2 text-left transition-colors hover:bg-white/15"
								>
									<div class="min-w-0">
										<div class="truncate text-xs font-semibold text-white">{app.name}</div>
										<div class="truncate text-[11px] text-white/65">{app.description}</div>
									</div>
									<ArrowUpRight class="h-4 w-4 shrink-0 text-sky-300" />
								</button>
							{:else}
								<a
									href={app.href}
									target="_blank"
									rel="noopener noreferrer"
									onclick={onClose}
									class="flex items-center justify-between gap-3 rounded-lg px-2.5 py-2 transition-colors hover:bg-white/15"
								>
									<div class="min-w-0">
										<div class="truncate text-xs font-semibold text-white">{app.name}</div>
										<div class="truncate text-[11px] text-white/65">{app.description}</div>
									</div>
									<ArrowUpRight class="h-4 w-4 shrink-0 text-sky-300" />
								</a>
							{/if}
						</li>
					{/each}
				{/if}
			</ul>
		</div>
	</dialog>
{/if}
