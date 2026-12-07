<script lang="ts">
	import { page } from '$app/state';
	import { theme } from '$lib/stores/theme.svelte';
	import InputsMgmtView from '$lib/components/home3/inputs-mgmt-view.svelte';

	let darkMode = $derived(theme.isDark);
	let initialInputId = $derived.by(() => {
		const id = Number(page.url.searchParams.get('record_id'));
		return Number.isSafeInteger(id) && id > 0 ? id : null;
	});
</script>

<div class="inputs-standalone">
	{#key initialInputId}
		<InputsMgmtView {darkMode} {initialInputId} />
	{/key}
</div>

<style>
	.inputs-standalone {
		height: 100vh;
		overflow: hidden;
	}
</style>
