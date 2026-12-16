<!-- Every open agent doc window (openspec send-page-and-page-actions). The chat mounts this once per page. -->
<script lang="ts">
	import AgentDocWindow from './AgentDocWindow.svelte';
	import { agentDocWindows } from './agent-doc-windows.svelte';
</script>

{#each agentDocWindows.list as window (window.doc.id)}
	<AgentDocWindow doc={window.doc} z={window.z} offset={window.offset} />
{/each}
