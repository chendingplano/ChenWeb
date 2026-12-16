<script lang="ts">
	import { m } from '$lib/paraglide/messages.js';
	import { getLocale } from '$lib/paraglide/runtime';
	import { ChevronLeft, ChevronRight, X } from '@lucide/svelte';

	interface Props {
		onDelete?: () => void;
	}

	let { onDelete }: Props = $props();

	const today = new Date();
	let viewYear = $state(today.getFullYear());
	let viewMonth = $state(today.getMonth());
	let selectedDay = $state<number | null>(today.getDate());

	const localeTag = $derived(getLocale() === 'zh-cn' ? 'zh-CN' : 'en-US');

	const monthLabel = $derived(
		new Intl.DateTimeFormat(localeTag, { month: 'long' })
			.format(new Date(viewYear, viewMonth, 1))
			.toUpperCase()
	);

	const yearLabel = $derived(viewYear !== today.getFullYear() ? ` ${viewYear}` : '');

	const weekdayLabels = $derived.by(() => {
		const fmt = new Intl.DateTimeFormat(localeTag, { weekday: 'narrow' });
		// 2024-01-07 is a Sunday
		return Array.from({ length: 7 }, (_, i) => fmt.format(new Date(2024, 0, 7 + i)));
	});

	const calendarCells = $derived.by(() => {
		const firstWeekday = new Date(viewYear, viewMonth, 1).getDay();
		const daysInMonth = new Date(viewYear, viewMonth + 1, 0).getDate();
		const cells: (number | null)[] = [];
		for (let i = 0; i < firstWeekday; i++) cells.push(null);
		for (let d = 1; d <= daysInMonth; d++) cells.push(d);
		return cells;
	});

	function isToday(day: number): boolean {
		return (
			day === today.getDate() &&
			viewMonth === today.getMonth() &&
			viewYear === today.getFullYear()
		);
	}

	function prevMonth(e: MouseEvent) {
		e.stopPropagation();
		if (viewMonth === 0) {
			viewMonth = 11;
			viewYear -= 1;
		} else {
			viewMonth -= 1;
		}
		selectedDay = null;
	}

	function nextMonth(e: MouseEvent) {
		e.stopPropagation();
		if (viewMonth === 11) {
			viewMonth = 0;
			viewYear += 1;
		} else {
			viewMonth += 1;
		}
		selectedDay = null;
	}

	function jumpToday(e: MouseEvent) {
		e.stopPropagation();
		viewYear = today.getFullYear();
		viewMonth = today.getMonth();
		selectedDay = today.getDate();
	}
</script>

<div
	class="group relative flex h-full w-full flex-col justify-between rounded-[22px] border border-white/28 bg-white/16 p-3.5 text-white shadow-[0_12px_32px_rgba(0,0,0,0.22)] backdrop-blur-xl transition-colors duration-200 hover:bg-white/20"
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
			class="select-none absolute -top-2 -right-2 flex h-5 w-5 items-center justify-center rounded-full border border-white/40 bg-black/55 text-white opacity-0 shadow-sm transition-opacity duration-150 group-hover:opacity-100 hover:bg-red-500/85"
		>
			<X class="h-3 w-3" />
		</button>
	{/if}

	<!-- Month header -->
	<div class="flex items-center justify-between gap-1">
		<button
			type="button"
			onclick={jumpToday}
			onpointerdown={(e) => e.stopPropagation()}
			title={m.semos_desktop_calendar_today()}
			class="truncate text-[11px] font-bold tracking-[0.12em] text-white/95 hover:text-white"
		>
			{monthLabel}{yearLabel}
		</button>
		<div class="flex items-center gap-0.5 opacity-0 transition-opacity duration-150 group-hover:opacity-100">
			<button
				type="button"
				onclick={prevMonth}
				onpointerdown={(e) => e.stopPropagation()}
				aria-label={m.semos_desktop_calendar_prev()}
				class="select-none rounded p-0.5 text-white/80 hover:bg-white/20 hover:text-white"
			>
				<ChevronLeft class="h-3.5 w-3.5" />
			</button>
			<button
				type="button"
				onclick={nextMonth}
				onpointerdown={(e) => e.stopPropagation()}
				aria-label={m.semos_desktop_calendar_next()}
				class="select-none rounded p-0.5 text-white/80 hover:bg-white/20 hover:text-white"
			>
				<ChevronRight class="h-3.5 w-3.5" />
			</button>
		</div>
	</div>

	<!-- Weekday header + days grid -->
	<div class="mt-1.5 grid flex-1 grid-cols-7 content-center gap-y-0.5 text-center">
		{#each weekdayLabels as wd, idx (idx)}
			<span class="text-[9px] font-semibold text-white/65">{wd}</span>
		{/each}

		{#each calendarCells as day, idx (idx)}
			{#if day === null}
				<span></span>
			{:else}
				<button
					type="button"
					onclick={(e) => {
						e.stopPropagation();
						selectedDay = day;
					}}
					onpointerdown={(e) => e.stopPropagation()}
					class="mx-auto flex h-5 w-5 items-center justify-center rounded-full text-[10px] font-medium tabular-nums transition-colors {isToday(
						day
					)
						? 'bg-white font-bold text-[#1d5fa7] shadow-xs'
						: selectedDay === day
							? 'bg-white/28 font-semibold text-white'
							: 'text-white/90 hover:bg-white/20'}"
				>
					{day}
				</button>
			{/if}
		{/each}
	</div>
</div>
