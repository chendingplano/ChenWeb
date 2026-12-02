<script lang="ts">
	import { page } from '$app/state';
	import ImageViewer from '$lib/components/shared-ui/image-viewer/image-viewer.svelte';
	let id = $derived(page.url.searchParams.get('id') ?? '');
</script>

{#if /^\d+$/.test(id)}
	<div class="standalone"><ImageViewer src={`/api/v1/kb/inputs/${id}/file`} orientationSrc={`/api/v1/kb/inputs/${id}/orientation`} /></div>
{/if}

<style>
	.standalone { height: 100vh; }
</style>
