<script lang="ts">
	import { m } from '$lib/paraglide/messages.js';
	import { getLocale } from '$lib/paraglide/runtime';
	import { onDestroy } from 'svelte';
	import ChevronDownIcon from '@lucide/svelte/icons/chevron-down';
	import LoaderIcon from '@lucide/svelte/icons/loader';
	import PlusIcon from '@lucide/svelte/icons/plus';
	import XIcon from '@lucide/svelte/icons/x';
	import {
		createCanonicalTopic,
		listCanonicalTopics,
		resolveCanonicalTopic,
		type ResolveTopicResult
	} from '$lib/services/ontologyTopicsService';
	import {
		MAX_TOPIC_CANDIDATES,
		addSelectedTopic,
		hasExactTopicMatch,
		mergeResolveCandidates,
		removeSelectedTopic,
		topicsToOptions,
		type SelectedTopic,
		type TopicOption
	} from './topic-picker';

	let {
		id = 'topic-picker-input',
		value = [],
		onChange,
		darkMode = false,
		disabled = false
	}: {
		id?: string;
		value: SelectedTopic[];
		onChange: (next: SelectedTopic[]) => void;
		darkMode?: boolean;
		disabled?: boolean;
	} = $props();

	let rootEl = $state<HTMLDivElement>();
	let inputEl = $state<HTMLInputElement>();
	let query = $state('');
	let open = $state(false);
	let loading = $state(false);
	let proposing = $state(false);
	let errorMsg = $state('');
	let options = $state<TopicOption[]>([]);
	let lastResolve = $state<ResolveTopicResult | null>(null);
	let highlightedIndex = $state(-1);

	let debounceTimer: ReturnType<typeof setTimeout> | undefined;
	let reqSeq = 0;

	let inputBg = $derived(darkMode ? '#161B28' : '#F9FAFB');
	let menuBg = $derived(darkMode ? '#1F2333' : '#FFFFFF');
	let surface2 = $derived(darkMode ? '#252A3A' : '#ECEEF2');
	let borderColor = $derived(darkMode ? '#2D3348' : '#E4E6EB');
	let textPrimary = $derived(darkMode ? '#E2E8F0' : '#111827');
	let textSecondary = $derived(darkMode ? '#94A3B8' : '#6B7280');
	let textMuted = $derived(darkMode ? '#64748B' : '#9CA3AF');
	let accent = $derived(darkMode ? '#818CF8' : '#6366F1');
	let accentTint = $derived(darkMode ? 'rgba(129,140,248,0.12)' : 'rgba(99,102,241,0.08)');
	let proposedBg = $derived(darkMode ? 'rgba(245,158,11,0.16)' : 'rgba(245,158,11,0.12)');
	let proposedText = $derived(darkMode ? '#FBBF24' : '#B45309');
	let approvedBg = $derived(darkMode ? 'rgba(16,185,129,0.16)' : 'rgba(16,185,129,0.12)');
	let approvedText = $derived(darkMode ? '#34D399' : '#047857');
	let danger = $derived(darkMode ? '#F87171' : '#DC2626');

	let canProposeNew = $derived.by(() => {
		const trimmed = query.trim();
		if (!trimmed) return false;
		return !hasExactTopicMatch(trimmed, lastResolve, value);
	});

	function clearDebounce() {
		if (debounceTimer !== undefined) {
			clearTimeout(debounceTimer);
			debounceTimer = undefined;
		}
	}

	async function fetchInitialTopics() {
		const seq = ++reqSeq;
		loading = true;
		errorMsg = '';
		try {
			const res = await listCanonicalTopics({
				status: 'active',
				sort_by: 'usage',
				lang: getLocale(),
				limit: MAX_TOPIC_CANDIDATES + value.length
			});
			if (seq !== reqSeq) return;
			lastResolve = null;
			options = topicsToOptions(res.results ?? [], value, MAX_TOPIC_CANDIDATES);
			highlightedIndex = options.length > 0 ? 0 : -1;
		} catch (err: any) {
			if (seq !== reqSeq) return;
			errorMsg = err?.message || m.research_diary_topics_search_failed();
			options = [];
		} finally {
			if (seq === reqSeq) loading = false;
		}
	}

	async function searchCanonicalTopics(rawQuery: string) {
		const trimmed = rawQuery.trim();
		if (!trimmed) {
			await fetchInitialTopics();
			return;
		}
		const seq = ++reqSeq;
		loading = true;
		errorMsg = '';
		try {
			const res = await resolveCanonicalTopic({
				query: trimmed,
				lang: getLocale(),
				top_k: MAX_TOPIC_CANDIDATES
			});
			if (seq !== reqSeq) return;
			lastResolve = res;
			options = mergeResolveCandidates(res, value, MAX_TOPIC_CANDIDATES);
			highlightedIndex = options.length > 0 ? 0 : -1;
		} catch (err: any) {
			if (seq !== reqSeq) return;
			errorMsg = err?.message || m.research_diary_topics_search_failed();
			options = [];
		} finally {
			if (seq === reqSeq) loading = false;
		}
	}

	function scheduleSearch(rawQuery: string) {
		clearDebounce();
		debounceTimer = setTimeout(() => {
			void searchCanonicalTopics(rawQuery);
		}, 180);
	}

	function openMenu() {
		if (disabled) return;
		open = true;
		if (query.trim()) {
			void searchCanonicalTopics(query);
		} else {
			void fetchInitialTopics();
		}
	}

	function toggleMenu() {
		if (disabled) return;
		if (open) {
			open = false;
		} else {
			openMenu();
			inputEl?.focus();
		}
	}

	function handleInput() {
		errorMsg = '';
		if (!open) open = true;
		scheduleSearch(query);
	}

	function selectOption(opt: TopicOption) {
		const next = addSelectedTopic(value, {
			term_id: opt.term_id,
			label: opt.pref_label,
			status: opt.status
		});
		onChange(next);
		query = '';
		lastResolve = null;
		highlightedIndex = -1;
		errorMsg = '';
		open = false;
	}

	async function proposeAndAdd(rawLabel: string): Promise<boolean> {
		const trimmed = rawLabel.trim();
		if (!trimmed || proposing) return false;
		proposing = true;
		errorMsg = '';
		try {
			const res = await createCanonicalTopic({
				label: trimmed,
				lang: getLocale(),
				candidate_matches: lastResolve?.candidates
			});
			const topic = res.topic;
			const next = addSelectedTopic(value, {
				term_id: topic.term_id,
				label: topic.display_label || trimmed,
				status: topic.status || 'proposed'
			});
			onChange(next);
			query = '';
			lastResolve = null;
			options = [];
			highlightedIndex = -1;
			open = false;
			return true;
		} catch (err: any) {
			errorMsg = err?.message || m.research_diary_topics_propose_failed();
			return false;
		} finally {
			proposing = false;
		}
	}

	async function handleAddButton() {
		const trimmed = query.trim();
		if (!trimmed) {
			toggleMenu();
			return;
		}
		if (
			lastResolve?.exact_matches?.length &&
			lastResolve.query.trim().toLowerCase() === trimmed.toLowerCase()
		) {
			const firstExact = lastResolve.exact_matches[0];
			selectOption({
				term_id: firstExact.term_id,
				pref_label: firstExact.pref_label || firstExact.matched_label || trimmed,
				matched_label: firstExact.matched_label,
				status: firstExact.status || 'proposed',
				definition: firstExact.definition
			});
			return;
		}
		await proposeAndAdd(trimmed);
	}

	function handleKeydown(e: KeyboardEvent) {
		if (disabled) return;
		if (e.key === 'Escape') {
			if (open) {
				e.preventDefault();
				open = false;
			}
			return;
		}
		if (e.key === 'ArrowDown') {
			e.preventDefault();
			if (!open) {
				openMenu();
				return;
			}
			const totalRows = options.length + (canProposeNew ? 1 : 0);
			if (totalRows > 0) {
				highlightedIndex = (highlightedIndex + 1) % totalRows;
			}
			return;
		}
		if (e.key === 'ArrowUp') {
			e.preventDefault();
			if (!open) {
				openMenu();
				return;
			}
			const totalRows = options.length + (canProposeNew ? 1 : 0);
			if (totalRows > 0) {
				highlightedIndex = highlightedIndex <= 0 ? totalRows - 1 : highlightedIndex - 1;
			}
			return;
		}
		if (e.key === 'Enter') {
			e.preventDefault();
			if (open && highlightedIndex >= 0 && highlightedIndex < options.length) {
				selectOption(options[highlightedIndex]);
				return;
			}
			if (query.trim()) {
				void handleAddButton();
			}
		}
	}

	function handleRemove(topic: SelectedTopic) {
		onChange(removeSelectedTopic(value, topic));
	}

	/**
	 * Resolves/proposes any remaining text in the input box before parent form submission.
	 */
	export async function commitPendingInput(): Promise<boolean> {
		const trimmed = query.trim();
		if (!trimmed) return true;
		return proposeAndAdd(trimmed);
	}

	$effect(() => {
		if (!open || typeof window === 'undefined') return;
		function onPointerDown(ev: PointerEvent) {
			if (rootEl && !rootEl.contains(ev.target as Node)) {
				open = false;
			}
		}
		window.addEventListener('pointerdown', onPointerDown, true);
		return () => window.removeEventListener('pointerdown', onPointerDown, true);
	});

	onDestroy(() => {
		clearDebounce();
	});
</script>

<div bind:this={rootEl} class="relative flex flex-col gap-1.5">
	<div class="flex gap-2">
		<div class="relative flex-1">
			<input
				{id}
				bind:this={inputEl}
				type="text"
				role="combobox"
				aria-expanded={open}
				aria-autocomplete="list"
				autocomplete="off"
				{disabled}
				bind:value={query}
				onfocus={openMenu}
				oninput={handleInput}
				onkeydown={handleKeydown}
				placeholder={m.research_diary_topics_placeholder()}
				class="w-full rounded-lg border py-1.5 pr-8 pl-3 text-xs outline-none"
				style="background:{inputBg}; border-color:{borderColor}; color:{textPrimary};"
			/>
			<button
				type="button"
				{disabled}
				onclick={toggleMenu}
				aria-label={m.research_diary_topics_toggle()}
				class="absolute top-1/2 right-1.5 -translate-y-1/2 rounded p-1 transition-opacity hover:opacity-80"
				style="color:{textMuted};"
			>
				{#if loading || proposing}
					<LoaderIcon class="h-3.5 w-3.5 animate-spin" />
				{:else}
					<ChevronDownIcon class="h-3.5 w-3.5" />
				{/if}
			</button>

			{#if open}
				<div
					role="listbox"
					class="absolute right-0 left-0 z-30 mt-1 max-h-64 overflow-y-auto rounded-lg border shadow-lg"
					style="background:{menuBg}; border-color:{borderColor};"
				>
					{#if loading && options.length === 0}
						<div class="px-3 py-2 text-xs" style="color:{textMuted};">
							{m.research_diary_topics_searching()}
						</div>
					{:else if options.length === 0 && !canProposeNew}
						<div class="px-3 py-2 text-xs" style="color:{textMuted};">
							{m.research_diary_topics_empty()}
						</div>
					{:else}
						{#each options as opt, idx (opt.term_id)}
							<button
								type="button"
								role="option"
								aria-selected={highlightedIndex === idx}
								onmouseenter={() => (highlightedIndex = idx)}
								onclick={() => selectOption(opt)}
								class="flex w-full flex-col gap-0.5 border-b px-3 py-2 text-left text-xs transition-colors last:border-b-0"
								style="border-color:{borderColor}; background:{highlightedIndex === idx
									? surface2
									: 'transparent'}; color:{textPrimary};"
							>
								<div class="flex items-center justify-between gap-2">
									<span class="truncate font-medium">{opt.pref_label}</span>
									<span
										class="shrink-0 rounded-full px-1.5 py-0.5 text-[10px] font-medium"
										style="background:{opt.status === 'approved'
											? approvedBg
											: proposedBg}; color:{opt.status === 'approved'
											? approvedText
											: proposedText};"
									>
										{opt.status === 'approved'
											? m.research_diary_topic_status_approved()
											: m.research_diary_topic_status_proposed()}
									</span>
								</div>
								{#if opt.matched_label && opt.matched_label.toLowerCase() !== opt.pref_label.toLowerCase()}
									<div class="truncate text-[11px]" style="color:{textSecondary};">
										{m.research_diary_topics_matched_alias({ label: opt.matched_label })}
									</div>
								{/if}
								{#if opt.definition}
									<div class="truncate text-[11px]" style="color:{textMuted};">
										{opt.definition}
									</div>
								{/if}
							</button>
						{/each}

						{#if canProposeNew}
							<button
								type="button"
								role="option"
								aria-selected={highlightedIndex === options.length}
								disabled={proposing}
								onmouseenter={() => (highlightedIndex = options.length)}
								onclick={() => void proposeAndAdd(query)}
								class="flex w-full items-center gap-1.5 border-t px-3 py-2 text-left text-xs font-medium transition-colors"
								style="border-color:{borderColor}; background:{highlightedIndex === options.length
									? surface2
									: 'transparent'}; color:{accent};"
							>
								<PlusIcon class="h-3.5 w-3.5 shrink-0" />
								<span class="truncate">
									{m.research_diary_topics_propose_option({ label: query.trim() })}
								</span>
							</button>
						{/if}
					{/if}
				</div>
			{/if}
		</div>

		<button
			type="button"
			disabled={disabled || proposing}
			onclick={() => void handleAddButton()}
			class="rounded-lg border px-3 py-1.5 text-xs font-medium"
			style="background:{surface2}; border-color:{borderColor}; color:{textPrimary};"
		>
			{m.research_diary_add_topic()}
		</button>
	</div>

	{#if errorMsg}
		<div class="text-[11px]" style="color:{danger};">{errorMsg}</div>
	{/if}

	{#if value.length > 0}
		<div class="mt-1 flex flex-wrap gap-1.5">
			{#each value as topic (topic.term_id || topic.label)}
				<span
					class="inline-flex items-center gap-1 rounded-full px-2.5 py-0.5 text-xs"
					style="background:{topic.status === 'proposed'
						? proposedBg
						: accentTint}; color:{topic.status === 'proposed' ? proposedText : accent};"
					title={topic.term_id || topic.label}
				>
					<span>{topic.label}</span>
					{#if topic.status === 'proposed'}
						<span class="text-[10px] opacity-80"
							>({m.research_diary_topic_status_proposed()})</span
						>
					{/if}
					{#if !disabled}
						<button
							type="button"
							onclick={() => handleRemove(topic)}
							aria-label={m.research_diary_remove_topic({ topic: topic.label })}
							class="rounded-full p-0.5 hover:opacity-75"
						>
							<XIcon class="h-3 w-3" />
						</button>
					{/if}
				</span>
			{/each}
		</div>
	{/if}
</div>
