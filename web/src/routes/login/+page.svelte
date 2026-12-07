<script lang="ts">
    import LoginPage from "$lib/components/auth/LoginPanel.svelte";
    import { page } from "$app/state";
    import { onMount } from "svelte";
    import { rememberReturn } from "$lib/auth/return-after-login";

    // A page that sent the person here (such as a sync program's Approve page) asks to be
    // returned to after signing in.
    onMount(() => rememberReturn(page.url.searchParams.get("return_to")));
</script>

<div class="app">
    <LoginPage />
</div>

<style>
  .app {
    width: 100vw;
    height: 100vh;
    display: flex;
    justify-content: center;
    align-items: center;
    overflow: hidden;
  }
</style>