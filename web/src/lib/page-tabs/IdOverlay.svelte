<script lang="ts">
	// Show IDs: a badge on every visible element with a data-cid, drawn in a
	// layer over the page tab's frame. The embedded page itself is never changed.
	import { m } from '$lib/paraglide/messages.js';
	import { labelOccurrences, type Labelled } from './component-ids';
	import { collectOccurrences, type DomOccurrence } from './page-dom';

	let {
		frame,
		active,
		accent,
		onInsert
	}: {
		frame: HTMLIFrameElement | undefined;
		active: boolean;
		accent: string;
		onInsert: (label: string) => void;
	} = $props();

	const CONFLICT = '#DC2626';
	// Badges sit just above their element's top-left corner, so they do not
	// cover small controls such as a dialog's close button.
	const BADGE_HEIGHT = 14;

	let badges = $state.raw<Labelled<DomOccurrence>[]>([]);
	let pending = 0;

	function frameParts(): { doc: Document; win: Window } | null {
		try {
			const doc = frame?.contentDocument;
			const win = frame?.contentWindow;
			return doc && win && doc.documentElement ? { doc, win } : null;
		} catch {
			return null;
		}
	}

	// Positions are recomputed at most once per animation frame.
	function schedule() {
		if (pending) return;
		pending = requestAnimationFrame(() => {
			pending = 0;
			const parts = frameParts();
			badges = parts ? labelOccurrences(collectOccurrences(parts.doc)) : [];
		});
	}

	// Follows scrolling anywhere in the page, resizes and DOM changes of the
	// frame's current document; a full reload brings a new document.
	function watchDocument(): () => void {
		const parts = frameParts();
		if (!parts) return () => {};
		const { doc, win } = parts;
		doc.addEventListener('scroll', schedule, true);
		win.addEventListener('resize', schedule);
		const observer = new win.MutationObserver(schedule);
		observer.observe(doc.documentElement, { subtree: true, childList: true, attributes: true, characterData: true });
		return () => {
			doc.removeEventListener('scroll', schedule, true);
			win.removeEventListener('resize', schedule);
			observer.disconnect();
		};
	}

	$effect(() => {
		const target = frame;
		if (!active || !target) return;
		let unwatch = watchDocument();
		const onLoad = () => {
			unwatch();
			unwatch = watchDocument();
			schedule();
		};
		target.addEventListener('load', onLoad);
		const resize = new ResizeObserver(schedule);
		resize.observe(target);
		// Catches movement no event reports, such as CSS transitions.
		const timer = setInterval(schedule, 500);
		schedule();
		return () => {
			unwatch();
			target.removeEventListener('load', onLoad);
			resize.disconnect();
			clearInterval(timer);
			cancelAnimationFrame(pending);
			pending = 0;
			badges = [];
		};
	});

	function badgeTitle(badge: Labelled<DomOccurrence>): string {
		if (badge.conflict) {
			return m.page_tab_id_conflict({
				id: badge.label,
				places: badge.conflict.map((s) => `${s.file}:${s.line}`).join(', ')
			});
		}
		return badge.source ? `${badge.source.file}:${badge.source.line}` : badge.label;
	}
</script>

{#if active}
	<div class="pointer-events-none absolute inset-0 overflow-hidden" data-id-overlay>
		{#each badges as badge (badge.label)}
			<button
				type="button"
				class="id-badge pointer-events-auto absolute cursor-pointer rounded px-1 font-mono text-[10px] leading-3.5 text-white"
				style="left:{badge.rect.left}px; top:{Math.max(0, badge.rect.top - BADGE_HEIGHT)}px; background:{badge.conflict
					? CONFLICT
					: accent};"
				title={badgeTitle(badge)}
				aria-label={m.page_tab_insert_id({ id: badge.label })}
				data-badge={badge.label}
				data-conflict={badge.conflict ? 'true' : undefined}
				onclick={(event) => {
					event.stopPropagation();
					onInsert(badge.label);
				}}
			>
				{badge.label}
			</button>
		{/each}
	</div>
{/if}

<style>
	.id-badge {
		box-shadow: 0 1px 3px rgba(0, 0, 0, 0.35);
		opacity: 0.92;
		white-space: nowrap;
	}
	.id-badge:hover {
		opacity: 1;
		z-index: 1;
	}
</style>
