<!--
	The chat on every page (openspec send-page-and-page-actions): a floating
	button that shows or hides the same chat the SemOS desktop has, so
	/send-page and the agent's page actions work wherever the person is.
	Administrators in development builds only; not on the sign-in pages, and
	not on the desktop, which has the chat built in.
-->
<script lang="ts">
	import { onMount } from 'svelte';
	import { page } from '$app/state';
	import { appAuthStore } from '@chendingplano/shared';
	import { m } from '$lib/paraglide/messages.js';
	import MessageSquareIcon from '@lucide/svelte/icons/message-square';
	import XIcon from '@lucide/svelte/icons/x';
	import DesktopChat from './DesktopChat.svelte';

	const OPEN_KEY = 'chenweb.page-chat.open.v1';
	const NOT_HERE = [
		'/login',
		'/oauth',
		'/reset-password',
		'/verification',
		'/verify-2fa',
		'/semos/desktop'
	];

	let admin = $state(false);
	let open = $state(false);
	let embedded = $state(false);

	const here = $derived(
		!embedded &&
			!NOT_HERE.some(
				(path) => page.url.pathname === path || page.url.pathname.startsWith(`${path}/`)
			)
	);

	onMount(() => {
		try {
			embedded = window.self !== window.top;
		} catch {
			embedded = true;
		}
		try {
			open = sessionStorage.getItem(OPEN_KEY) === '1';
		} catch {
			// Ignore unavailable storage.
		}
		return appAuthStore.subscribe((state) => {
			admin = state.isLoggedIn && state.isAdmin;
		});
	});

	function toggle() {
		open = !open;
		try {
			sessionStorage.setItem(OPEN_KEY, open ? '1' : '0');
		} catch {
			// Ignore unavailable storage.
		}
	}
</script>

{#if admin && here}
	<!-- One layer above page headers (z-50) and below menus opened from the composer (z-60). -->
	<div class="relative z-55">
		<DesktopChat alwaysShowDock={false} hidden={!open} />
	</div>
	<button
		type="button"
		data-page-chat
		onclick={toggle}
		aria-label={open ? m.page_chat_close() : m.page_chat_open()}
		title={open ? m.page_chat_close() : m.page_chat_open()}
		class="fixed right-5 bottom-5 z-56 flex h-11 w-11 items-center justify-center rounded-full border border-white/60 bg-slate-900/90 text-white shadow-[0_10px_30px_rgba(15,23,42,0.35)] backdrop-blur transition hover:bg-slate-800"
	>
		{#if open}
			<XIcon class="h-5 w-5" />
		{:else}
			<MessageSquareIcon class="h-5 w-5" />
		{/if}
	</button>
{/if}
