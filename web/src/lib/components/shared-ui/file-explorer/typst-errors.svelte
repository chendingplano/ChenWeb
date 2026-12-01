<script lang="ts">
	// Typst compile errors, each with its file and line.
	import { m } from '$lib/paraglide/messages.js';
	import type { TypstError } from './explorer-api';

	let { errors }: { errors: TypstError[] } = $props();
</script>

<ul class="typst-errors select-text">
	{#each errors as error, i (i)}
		<li>
			<span class="where">{m.fexp_typst_where({ file: error.file, line: String(error.line) })}</span>
			<span>{error.message}</span>
		</li>
	{/each}
</ul>

<style>
	.typst-errors {
		margin: 8px 0;
		padding: 0;
		list-style: none;
		font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
		font-size: 12px;
	}
	li {
		padding: 3px 0;
	}
	.where {
		margin-right: 8px;
		font-weight: 600;
	}
</style>
