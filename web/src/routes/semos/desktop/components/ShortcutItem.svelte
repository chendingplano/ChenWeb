<script lang="ts">
	import { m } from '$lib/paraglide/messages.js';
	import type { DesktopItem } from '$lib/services/desktopService';
	import { BookOpen, Code2, Search, FileCheck2, Folder, Globe, Sparkles, X } from '@lucide/svelte';

	interface Props {
		item: DesktopItem;
		onDelete?: () => void;
	}

	let { item, onDelete }: Props = $props();

	const href = $derived(
		typeof item.config?.href === 'string' ? item.config.href : '/semos/workspace'
	);
	const iconName = $derived(typeof item.config?.icon === 'string' ? item.config.icon : 'folder');

	function openShortcut(e: MouseEvent) {
		e.stopPropagation();
		if (href.startsWith('http://') || href.startsWith('https://')) {
			window.open(href, '_blank', 'noopener,noreferrer');
		} else {
			window.open(href, '_blank', 'noopener,noreferrer');
		}
	}
</script>

<div
	role="button"
	tabindex="0"
	ondblclick={openShortcut}
	onkeydown={(e) => {
		if (e.key === 'Enter' || e.key === ' ') {
			e.preventDefault();
			window.open(href, '_blank', 'noopener,noreferrer');
		}
	}}
	title={m.semos_desktop_shortcut_open_hint({ title: item.title })}
	class="group relative flex h-full w-full flex-col items-center justify-start gap-1.5 rounded-xl p-2 text-center transition-colors duration-150 hover:bg-white/15 focus-visible:ring-2 focus-visible:ring-white/60 focus-visible:outline-none"
>
	{#if onDelete}
		<button
			type="button"
			onclick={(e) => {
				e.stopPropagation();
				onDelete?.();
			}}
			onpointerdown={(e) => e.stopPropagation()}
			title={m.semos_desktop_remove_item()}
			aria-label={m.semos_desktop_remove_item()}
			class="absolute -top-1 -right-1 flex h-5 w-5 items-center justify-center rounded-full border border-white/40 bg-black/55 text-white opacity-0 shadow-sm transition-opacity duration-150 select-none group-hover:opacity-100 hover:bg-red-500/85"
		>
			<X class="h-3 w-3" />
		</button>
	{/if}

	<div
		class="flex h-13 w-13 items-center justify-center rounded-2xl border border-white/30 bg-linear-to-br from-sky-400/90 to-blue-600/90 text-white shadow-[0_8px_18px_rgba(0,0,0,0.28)]"
	>
		{#if iconName === 'book'}
			<BookOpen class="h-7 w-7" />
		{:else if iconName === 'code'}
			<Code2 class="h-7 w-7" />
		{:else if iconName === 'search'}
			<Search class="h-7 w-7" />
		{:else if iconName === 'review'}
			<FileCheck2 class="h-7 w-7" />
		{:else if iconName === 'globe'}
			<Globe class="h-7 w-7" />
		{:else if iconName === 'sparkles'}
			<Sparkles class="h-7 w-7" />
		{:else}
			<Folder class="h-7 w-7" />
		{/if}
	</div>

	<span
		class="max-w-23 truncate rounded px-1.5 py-0.5 text-[11px] font-medium text-white [text-shadow:0_1px_3px_rgba(0,0,0,0.75)]"
	>
		{item.title}
	</span>
</div>
