<script lang="ts">
	// Chooses an ordered list of values: chosen values show as chips with a remove button, and a
	// pull-down offers the values not chosen yet. The first chip can carry a badge (for example
	// "home" for a document's home store). Used for knowledge-store lists and access roles.
	import { m } from '$lib/paraglide/messages.js';
	import { addChip, availableOptions, canRemove, chipLabel, removeChip, type ChipOption, type ChipValue } from './chip-picker';

	let {
		options,
		value,
		onChange,
		minItems = 0,
		firstBadge = '',
		addLabel = '',
		emptyLabel = '',
		disabled = false,
		darkMode = false
	}: {
		options: ChipOption[];
		value: ChipValue[];
		onChange: (next: ChipValue[]) => void;
		/** The fewest values that must stay chosen. */
		minItems?: number;
		/** Badge on the first chip; empty for none. */
		firstBadge?: string;
		addLabel?: string;
		emptyLabel?: string;
		disabled?: boolean;
		darkMode?: boolean;
	} = $props();

	let open = $state(false);
	let root: HTMLDivElement | undefined = $state();
	let remaining = $derived(availableOptions(options, value));
	let removable = $derived(canRemove(value, minItems));

	function add(next: ChipValue) {
		onChange(addChip(value, next));
		open = false;
	}

	function remove(item: ChipValue) {
		onChange(removeChip(value, item, minItems));
	}

	function onWindowPointerDown(event: PointerEvent) {
		if (open && root && !root.contains(event.target as Node)) open = false;
	}
</script>

<svelte:window onpointerdown={onWindowPointerDown} onkeydown={(event) => event.key === 'Escape' && (open = false)} />

<div class="chip-picker" class:dark={darkMode} bind:this={root}>
	<div class="chips">
		{#each value as item, index (item)}
			<span class="chip">
				<span>{chipLabel(options, item)}</span>
				{#if index === 0 && firstBadge}<span class="badge">{firstBadge}</span>{/if}
				{#if !disabled}
					<button
						type="button"
						class="remove"
						disabled={!removable}
						aria-label={m.chip_picker_remove({ label: chipLabel(options, item) })}
						title={m.chip_picker_remove({ label: chipLabel(options, item) })}
						onclick={() => remove(item)}>×</button
					>
				{/if}
			</span>
		{:else}
			<span class="empty">{emptyLabel || m.chip_picker_none()}</span>
		{/each}
		{#if !disabled}
			<button type="button" class="add" aria-expanded={open} onclick={() => (open = !open)}>
				{addLabel || m.chip_picker_add()} ▾
			</button>
		{/if}
	</div>
	{#if open}
		<div class="menu" role="listbox">
			{#each remaining as option (option.value)}
				<button type="button" class="item" role="option" aria-selected="false" onclick={() => add(option.value)}>
					<strong>{option.label}</strong>
					{#if option.hint}<span>{option.hint}</span>{/if}
				</button>
			{:else}
				<div class="none">{m.chip_picker_no_more()}</div>
			{/each}
		</div>
	{/if}
</div>

<style>
	.chip-picker {
		position: relative;
		--chip-bg: rgba(15, 23, 42, 0.06);
		--chip-border: rgba(15, 23, 42, 0.18);
		--chip-text: #0f172a;
		--chip-muted: #64748b;
		--menu-bg: #ffffff;
		--menu-hover: rgba(15, 23, 42, 0.06);
		--badge-bg: rgba(37, 99, 235, 0.12);
		--badge-text: #1d4ed8;
	}
	.chip-picker.dark {
		--chip-bg: rgba(226, 232, 240, 0.08);
		--chip-border: rgba(226, 232, 240, 0.22);
		--chip-text: #e2e8f0;
		--chip-muted: #94a3b8;
		--menu-bg: #1e293b;
		--menu-hover: rgba(226, 232, 240, 0.08);
		--badge-bg: rgba(96, 165, 250, 0.18);
		--badge-text: #93c5fd;
	}
	.chips {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 6px;
	}
	.chip {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		padding: 3px 4px 3px 10px;
		border: 1px solid var(--chip-border);
		border-radius: 999px;
		background: var(--chip-bg);
		color: var(--chip-text);
		font-size: 12px;
	}
	.badge {
		padding: 1px 6px;
		border-radius: 999px;
		background: var(--badge-bg);
		color: var(--badge-text);
		font-size: 11px;
	}
	.remove {
		width: 18px;
		height: 18px;
		border: none;
		border-radius: 999px;
		background: transparent;
		color: var(--chip-muted);
		cursor: pointer;
		line-height: 1;
	}
	.remove:disabled {
		cursor: not-allowed;
		opacity: 0.4;
	}
	.add {
		padding: 3px 10px;
		border: 1px dashed var(--chip-border);
		border-radius: 999px;
		background: transparent;
		color: var(--chip-text);
		font-size: 12px;
		cursor: pointer;
	}
	.empty,
	.none {
		color: var(--chip-muted);
		font-size: 12px;
	}
	.menu {
		position: absolute;
		z-index: 30;
		top: calc(100% + 4px);
		left: 0;
		min-width: 220px;
		max-height: 260px;
		overflow-y: auto;
		padding: 4px;
		border: 1px solid var(--chip-border);
		border-radius: 8px;
		background: var(--menu-bg);
		box-shadow: 0 8px 24px rgba(0, 0, 0, 0.18);
	}
	.item {
		display: flex;
		width: 100%;
		justify-content: space-between;
		gap: 12px;
		padding: 6px 8px;
		border: none;
		border-radius: 6px;
		background: transparent;
		color: var(--chip-text);
		font-size: 12px;
		text-align: left;
		cursor: pointer;
	}
	.item:hover {
		background: var(--menu-hover);
	}
	.item span {
		color: var(--chip-muted);
	}
	.none {
		padding: 6px 8px;
	}
</style>
