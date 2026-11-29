<script lang="ts">
	import { onDestroy } from 'svelte';
	import { m } from '$lib/paraglide/messages.js';
	import { movableDialog } from '$lib/components/shared-ui/movable-dialog';

	export type RunAllRow = { id: number; title: string; steps: string; activeSteps: string };

	let { darkMode }: { darkMode: boolean } = $props();
	const titleID = $props.id();
	let dialog = $state<HTMLDialogElement>();
	function activeLabel(processors: string) {
		return `${m.doc_processor_dashboard_active_processors({ processors })} (MID-20261129-12)`;
	}
	function activeWarning() {
		return `${m.doc_processor_dashboard_active_warning()} (MID-20261129-15)`;
	}
	let maxRecords = $state(1);
	let pending = $state<{
		anchor: DOMRect;
		title: string;
		rows: RunAllRow[];
		resolve: (max: number | null) => void;
	}>();

	let validMax = $derived(
		Number.isInteger(maxRecords) && maxRecords >= 1 && maxRecords <= (pending?.rows.length ?? 0)
	);

	// ask opens the dialog beside the trigger. It resolves to the Max the user
	// chose when they press Proceed, or null when they cancel.
	export function ask(anchor: DOMRect, title: string, rows: RunAllRow[]) {
		maxRecords = rows.length;
		return new Promise<number | null>((resolve) => {
			pending = { anchor, title, rows, resolve };
		});
	}

	function decide(proceed: boolean) {
		const resolve = pending?.resolve;
		const max = maxRecords;
		if (proceed && !validMax) return;
		dialog?.close();
		pending = undefined;
		resolve?.(proceed ? max : null);
	}

	$effect(() => {
		if (!dialog || !pending) return;
		dialog.showModal();
		dialog.querySelector<HTMLInputElement>('input')?.focus();
	});

	onDestroy(() => decide(false));
</script>

{#if pending}
	{@const { anchor, title, rows } = pending}
	<dialog
		bind:this={dialog}
		class:dark={darkMode}
		aria-labelledby={titleID}
		oncancel={(event) => {
			event.preventDefault();
			decide(false);
		}}
	>
		<header use:movableDialog={anchor}>
			<h2 id={titleID}>{title}</h2>
		</header>
		<div class="body">
			<p>{m.run_all_dialog_found({ count: rows.length, plural: rows.length !== 1 ? 's' : '' })}</p>
			<label class="max">
				<span>{m.run_all_dialog_max()}</span>
				<input type="number" min="1" max={rows.length} bind:value={maxRecords} />
			</label>
			<ul>
				{#each rows as row, i (row.id)}
					<li class:skipped={i >= maxRecords || !validMax}>
						<span class="id">#{row.id}</span>
						<span class="name" title={row.title}>{row.title}</span>
						<span class="steps">{row.steps}</span>
						{#if row.activeSteps}<span class="steps">{activeLabel(row.activeSteps)}</span>{/if}
					</li>
				{/each}
			</ul>
			{#if rows.slice(0, maxRecords).some((row) => row.activeSteps)}
				<p class="note">{activeWarning()}</p>
			{/if}
			<p class="note">{m.run_all_dialog_note()}</p>
		</div>
		<footer>
			<button type="button" onclick={() => decide(false)}>{m.run_all_dialog_cancel()}</button>
			<button type="button" class="default" disabled={!validMax} onclick={() => decide(true)}>
				{m.run_all_dialog_proceed({ count: validMax ? maxRecords : 0 })}
			</button>
		</footer>
	</dialog>
{/if}

<style>
	dialog {
		--surface: #fffaf0;
		--ink: #231c11;
		--muted: #6f6450;
		--line: #d3c5a9;
		--accent: #825419;
		position: fixed;
		box-sizing: border-box;
		width: min(560px, calc(100vw - 16px));
		min-width: min(300px, calc(100vw - 16px));
		min-height: min(220px, calc(100dvh - 16px));
		max-width: calc(100vw - 16px);
		max-height: calc(100dvh - 16px);
		padding: 0;
		overflow: auto;
		resize: both;
		user-select: text;
		background: var(--surface);
		color: var(--ink);
		border: 1px solid var(--line);
		border-radius: 10px;
		box-shadow: 0 16px 40px #0d080540;
	}
	dialog.dark {
		--surface: #1a202b;
		--ink: #f3eedf;
		--muted: #a9a79b;
		--line: #626575;
		--accent: #f0bc6c;
	}
	dialog::backdrop { background: #0c101448; }
	header {
		padding: 12px 16px;
		border-bottom: 1px solid var(--line);
		cursor: move;
		touch-action: none;
		user-select: none;
	}
	h2 { font-size: 15px; font-weight: 650; margin: 0; }
	.body { padding: 12px 16px; font-size: 14px; line-height: 1.55; }
	.max { display: flex; align-items: center; gap: 8px; margin: 8px 0; font-size: 13px; }
	.max input {
		width: 80px;
		padding: 3px 6px;
		text-align: center;
		color: inherit;
		background: transparent;
		border: 1px solid var(--line);
		border-radius: 6px;
	}
	ul { list-style: none; margin: 0; padding: 0; max-height: 40dvh; overflow: auto; border: 1px solid var(--line); border-radius: 6px; }
	li { display: flex; gap: 8px; padding: 4px 8px; font-size: 12px; border-bottom: 1px solid var(--line); }
	li:last-child { border-bottom: 0; }
	li.skipped { opacity: 0.4; }
	.id { font-family: monospace; color: var(--accent); flex-shrink: 0; }
	.name { max-width: 40%; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
	.steps { color: var(--muted); }
	.note { margin-top: 8px; font-size: 11px; color: var(--muted); }
	footer { display: flex; flex-wrap: wrap; justify-content: end; gap: 6px; padding: 2px 16px 16px; }
	button { border: 1px solid var(--line); border-radius: 6px; padding: 6px 10px; font-size: 13px; color: inherit; background: transparent; }
	button:hover:not(:disabled), button:focus-visible { border-color: var(--accent); }
	button:disabled { opacity: 0.5; cursor: not-allowed; }
	.default { border-color: var(--accent); color: var(--accent); font-weight: 650; }
</style>
