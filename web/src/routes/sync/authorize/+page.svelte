<script lang="ts">
	// The page a Cloud File sync program opens to sign in (openspec cloud-file-sync-service): the
	// signed-in user approves, and the browser goes to the program on this computer with a one-time
	// code. The query carries the program's port, state and PKCE challenge.
	import { page } from '$app/state';
	import { m } from '$lib/paraglide/messages.js';
	import { filesApi, FileApiError } from '$lib/components/shared-ui/file-explorer/explorer-api';
	import { fileErrorText } from '$lib/components/shared-ui/file-explorer/explorer-messages';

	const port = $derived(Number(page.url.searchParams.get('port') ?? ''));
	const state = $derived(page.url.searchParams.get('state') ?? '');
	const challenge = $derived(page.url.searchParams.get('challenge') ?? '');
	const complete = $derived(Number.isInteger(port) && port > 0 && state !== '' && challenge !== '');

	let phase = $state<'ask' | 'working' | 'done' | 'cancelled'>('ask');
	let error = $state('');

	async function approve() {
		phase = 'working';
		error = '';
		try {
			const { redirect } = await filesApi.approveDevice(port, state, challenge);
			phase = 'done';
			window.location.href = redirect;
		} catch (e) {
			phase = 'ask';
			error = e instanceof FileApiError && e.status === 401 ? m.sync_authorize_sign_in() : fileErrorText(e);
		}
	}
</script>

<svelte:head><title>{m.sync_authorize_title()}</title></svelte:head>

<main class="flex min-h-screen items-center justify-center bg-muted/30 p-6">
	<section class="w-full max-w-md space-y-4 rounded-lg border bg-background p-6 shadow-sm">
		<h1 class="text-lg font-semibold">{m.sync_authorize_title()}</h1>
		{#if !complete}
			<p class="text-sm text-destructive">{m.sync_authorize_bad_link()}</p>
		{:else if phase === 'done'}
			<p class="text-sm">{m.sync_authorize_done()}</p>
		{:else if phase === 'cancelled'}
			<p class="text-sm">{m.sync_authorize_cancelled()}</p>
		{:else}
			<p class="text-sm">{m.sync_authorize_ask()}</p>
			<p class="text-sm text-muted-foreground">{m.sync_authorize_port({ port: String(port) })}</p>
			{#if error}
				<p class="text-sm text-destructive" role="alert">{error}</p>
			{/if}
			<div class="flex justify-end gap-2">
				<button
					type="button"
					class="rounded-md border px-4 py-2 text-sm"
					disabled={phase === 'working'}
					onclick={() => (phase = 'cancelled')}>{m.sync_authorize_cancel()}</button
				>
				<button
					type="button"
					class="rounded-md bg-primary px-4 py-2 text-sm text-primary-foreground disabled:opacity-60"
					disabled={phase === 'working'}
					onclick={approve}
					>{phase === 'working' ? m.sync_authorize_working() : m.sync_authorize_approve()}</button
				>
			</div>
		{/if}
	</section>
</main>
