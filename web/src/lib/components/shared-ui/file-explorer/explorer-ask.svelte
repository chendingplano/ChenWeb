<script lang="ts">
	// A question for the user: a confirmation, a name to type, or a choice between buttons. It
	// opens beside the control that asked, and can be moved and resized.
	import { onDestroy } from 'svelte';
	import { m } from '$lib/paraglide/messages.js';
	import { movableDialog } from '$lib/components/shared-ui/movable-dialog';

	type Choice = { value: string; label: string; primary?: boolean };
	type Question = {
		anchor?: DOMRect;
		title: string;
		message?: string;
		input?: string;
		choices: Choice[];
	};

	let { darkMode = false }: { darkMode?: boolean } = $props();

	let pending = $state<Question | undefined>();
	let value = $state('');
	let dialog = $state<HTMLDialogElement | undefined>();
	let resolve: ((answer: { choice: string; value: string } | null) => void) | undefined;
	const titleID = `fexp-ask-${Math.random().toString(36).slice(2)}`;

	/** Asks a question; resolves to the chosen button and the typed text, or null when cancelled. */
	export function ask(question: Question): Promise<{ choice: string; value: string } | null> {
		resolve?.(null);
		value = question.input ?? '';
		pending = question;
		return new Promise((r) => (resolve = r));
	}

	/** Asks for confirmation; resolves to true when confirmed. */
	export async function confirm(anchor: DOMRect | undefined, title: string, message: string, okLabel: string): Promise<boolean> {
		const answer = await ask({
			anchor,
			title,
			message,
			choices: [
				{ value: 'cancel', label: m.fexp_cancel() },
				{ value: 'ok', label: okLabel, primary: true }
			]
		});
		return answer?.choice === 'ok';
	}

	/** Asks for a name; resolves to the trimmed text, or null. */
	export async function prompt(anchor: DOMRect | undefined, title: string, initial: string, okLabel: string): Promise<string | null> {
		const answer = await ask({
			anchor,
			title,
			input: initial,
			choices: [
				{ value: 'cancel', label: m.fexp_cancel() },
				{ value: 'ok', label: okLabel, primary: true }
			]
		});
		return answer?.choice === 'ok' && answer.value.trim() ? answer.value.trim() : null;
	}

	function decide(choice: string | null) {
		dialog?.close();
		const r = resolve;
		const v = value;
		pending = undefined;
		resolve = undefined;
		r?.(choice === null || choice === 'cancel' ? null : { choice, value: v });
	}

	$effect(() => {
		if (!dialog || !pending) return;
		dialog.showModal();
		const input = dialog.querySelector<HTMLInputElement>('input');
		if (input) {
			input.focus();
			const dot = input.value.lastIndexOf('.');
			input.setSelectionRange(0, dot > 0 ? dot : input.value.length);
		}
	});

	onDestroy(() => decide(null));
</script>

{#if pending}
	{@const q = pending}
	<dialog
		bind:this={dialog}
		class:dark={darkMode}
		aria-labelledby={titleID}
		oncancel={(event) => {
			event.preventDefault();
			decide(null);
		}}
	>
		<header use:movableDialog={q.anchor}>
			<h2 id={titleID}>{q.title}</h2>
		</header>
		<div class="body">
			{#if q.message}<p>{q.message}</p>{/if}
			{#if q.input !== undefined}
				<input
					type="text"
					bind:value
					aria-label={q.title}
					onkeydown={(event) => {
						if (event.key === 'Enter') decide(q.choices.find((c) => c.primary)?.value ?? 'ok');
					}}
				/>
			{/if}
		</div>
		<footer>
			{#each q.choices as choice (choice.value)}
				<button type="button" class:default={choice.primary} onclick={() => decide(choice.value)}>{choice.label}</button>
			{/each}
		</footer>
	</dialog>
{/if}

<style>
	dialog {
		--surface: #ffffff;
		--ink: #1f2430;
		--muted: #5d6576;
		--line: #d6dae3;
		--accent: #2f6fde;
		position: fixed;
		box-sizing: border-box;
		width: min(420px, calc(100vw - 16px));
		min-width: min(280px, calc(100vw - 16px));
		min-height: min(150px, calc(100dvh - 16px));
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
		--ink: #e8ebf1;
		--muted: #a2aab8;
		--line: #343c4b;
		--accent: #6d9cf0;
	}
	dialog::backdrop {
		background: #0003;
	}
	header {
		cursor: move;
		padding: 10px 14px;
		border-bottom: 1px solid var(--line);
		user-select: none;
	}
	h2 {
		margin: 0;
		font-size: 14px;
		font-weight: 600;
	}
	.body {
		padding: 12px 14px;
		font-size: 13px;
		white-space: pre-wrap;
	}
	.body p {
		margin: 0 0 8px;
	}
	input {
		box-sizing: border-box;
		width: 100%;
		padding: 6px 8px;
		font-size: 13px;
		color: var(--ink);
		background: transparent;
		border: 1px solid var(--line);
		border-radius: 6px;
	}
	footer {
		display: flex;
		flex-wrap: wrap;
		justify-content: flex-end;
		gap: 8px;
		padding: 10px 14px;
		border-top: 1px solid var(--line);
	}
	button {
		padding: 5px 12px;
		font-size: 12px;
		color: var(--ink);
		background: transparent;
		border: 1px solid var(--line);
		border-radius: 6px;
		cursor: pointer;
	}
	button.default {
		color: white;
		background: var(--accent);
		border-color: var(--accent);
	}
</style>
