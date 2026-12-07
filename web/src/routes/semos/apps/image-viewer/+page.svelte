<script lang="ts">
	import { m } from '$lib/paraglide/messages.js';
	import ImageAnalysisViewer from '$lib/components/shared-ui/image-analysis-viewer/image-analysis-viewer.svelte';
</script>

<div class="mx-auto max-w-6xl px-4 py-6 select-text sm:px-6 lg:px-8">
	<header class="mb-2 border-b border-stone-200 pb-4 dark:border-stone-800">
		<h1 class="text-2xl font-semibold tracking-tight">{m.imgv_title()}</h1>
		<p class="mt-1 text-sm text-stone-600 dark:text-stone-400">{m.imgv_subtitle()}</p>
	</header>

	<ImageAnalysisViewer />
</div>
