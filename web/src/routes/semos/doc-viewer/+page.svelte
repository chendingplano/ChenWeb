<script lang="ts">
	import { m } from '$lib/paraglide/messages.js';
	import DocViewerView from '$lib/components/home3/doc-viewer-view.svelte';
</script>

<svelte:head><title>{m.doc_viewer_title()}</title></svelte:head>
<DocViewerView />
