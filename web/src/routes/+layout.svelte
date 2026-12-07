<script lang="ts">
        import '../app.css';
        import { onMount } from 'svelte';
        import favicon from '$lib/assets/favicon.svg';
        import { theme } from '$lib/stores/theme.svelte';
        import { initializeClientLocale } from '$lib/stores/locale.svelte';
        import { takeReturn } from '$lib/auth/return-after-login';

        initializeClientLocale();

        let { children } = $props();

        onMount(() => {
                theme.init();
                // Back to the page that sent the person to sign in, once they are past the sign-in pages.
                const back = takeReturn(window.location.pathname);
                if (back) window.location.replace(back);
        });
</script>

<svelte:head>
        <link rel="icon" href={favicon} />
</svelte:head>

{@render children?.()}
