<script lang="ts">
        import '../app.css';
        import { onMount } from 'svelte';
        import favicon from '$lib/assets/favicon.svg';
        import { theme } from '$lib/stores/theme.svelte';
        import { initializeClientLocale } from '$lib/stores/locale.svelte';
        import { takeReturn } from '$lib/auth/return-after-login';
        import type { Component } from 'svelte';

        initializeClientLocale();

        let { children } = $props();

        // The chat on every page: development builds only, loaded so production bundles leave it out.
        let PageChat = $state<Component | null>(null);

        onMount(() => {
                theme.init();
                if (import.meta.env.DEV) {
                        import('$lib/components/page-chat/PageChat.svelte').then((mod) => (PageChat = mod.default));
                }
                // Back to the page that sent the person to sign in, once they are past the sign-in pages.
                const back = takeReturn(window.location.pathname);
                if (back) window.location.replace(back);
        });
</script>

<svelte:head>
        <link rel="icon" href={favicon} />
</svelte:head>

{@render children?.()}

{#if PageChat}
        <PageChat />
{/if}
