<script lang="ts">
	import { onMount } from 'svelte';
	import { m } from '$lib/paraglide/messages.js';
	import { fetchSiteConfig, type WorkspaceApp } from '$lib/services/siteConfigService';
	import type { DesktopStyle } from '$lib/services/desktopService';
	import MacDesktop from './MacDesktop.svelte';

	let desktopStyle = $state<DesktopStyle>('mac');
	let apps = $state<WorkspaceApp[]>([]);

	onMount(() => {
		fetchSiteConfig()
			.then((cfg) => {
				apps = cfg.workspace?.apps ?? [];
			})
			.catch(() => {
				// Keep empty app list if site-config is temporarily unavailable.
			});
	});
</script>

<svelte:head>
	<title>{m.semos_desktop_page_title()}</title>
</svelte:head>

{#if desktopStyle === 'mac'}
	<MacDesktop {apps} />
{/if}
