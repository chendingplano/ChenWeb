<script lang="ts">
	import { m } from '$lib/paraglide/messages.js';
	import { onMount } from 'svelte';
	import type { LLMModelEntry } from './llm-models-client';
	let { model }: { model: LLMModelEntry } = $props();
	let status = $state('');
	let busy = $state(false);
	let draft = $state('');
	let error = $state('');
	let messages = $state<Array<{ role: 'user' | 'assistant'; content: string; reasoning?: string }>>([]);
	let pairs = $state<Array<{ first: number; second: number; distance: number }>>([]);
	let currentKey = '';
	let restored = $state(false);
	onMount(() => {
		const timer = setInterval(() => { if (!busy) void refresh(); }, 5000);
		return () => clearInterval(timer);
	});
	$effect(() => {
		if (model.key !== currentKey) {
			restored = false;
			currentKey = model.key;
			messages = []; pairs = []; draft = ''; error = ''; status = '';
			try {
				const saved = JSON.parse(sessionStorage.getItem(`llm-server:${model.key}`) || 'null');
				if (saved) { draft = saved.draft ?? ''; messages = saved.messages ?? []; pairs = saved.pairs ?? []; }
			} catch { sessionStorage.removeItem(`llm-server:${model.key}`); }
			restored = true;
			void refresh();
		}
	});
	$effect(() => {
		if (restored) sessionStorage.setItem(`llm-server:${model.key}`, JSON.stringify({ draft, messages, pairs }));
	});
	async function refresh() {
		try {
			const response = await fetch(`/api/v1/llm/model-server/${encodeURIComponent(model.key)}/status`);
			if (!response.ok) throw new Error(m.llm_server_status_error());
			status = (await response.json()).status;
		} catch (e) { error = String((e as Error).message); }
	}
	async function restart() {
		busy = true; error = '';
		try {
			const response = await fetch(`/api/v1/llm/model-server/${encodeURIComponent(model.key)}/restart`, { method: 'POST' });
			const data = await response.json();
			if (!response.ok) throw new Error(data.message || m.llm_server_restart_error());
			await refresh();
		} catch (e) { error = String((e as Error).message); }
		finally { busy = false; }
	}
	async function send() {
		const text = draft.trim();
		if (!text || busy) return;
		const embedding = model.model_type === 'embedding';
		const paragraphs = text.split(/\n\s*\n/).map((p) => p.trim()).filter(Boolean);
		if (embedding && paragraphs.length < 2) { error = m.llm_server_need_paragraphs(); return; }
		busy = true; error = ''; draft = ''; pairs = [];
		messages = [...messages, { role: 'user', content: text }];
		const history = messages.filter((message) => message.content.trim());
		if (!embedding) messages = [...messages, { role: 'assistant', content: '', reasoning: '' }];
		try {
			const response = await fetch(embedding ? '/api/v1/llm/embeddings/compare-paragraphs' : '/api/v1/llm/model-server/chat', {
				method: 'POST', headers: { 'Content-Type': 'application/json' },
				body: JSON.stringify(embedding ? { model_key: model.key, paragraphs } : { model_key: model.key, messages: history })
			});
			if (!response.ok || !response.body) { const data = await response.json(); throw new Error(data.message || m.llm_server_request_error()); }
			const reader = response.body.pipeThrough(new TextDecoderStream()).getReader();
			let pending = '';
			while (true) {
				const { value, done } = await reader.read();
				pending += value || '';
				const lines = pending.split('\n'); pending = lines.pop() || '';
				for (const line of lines) {
					if (!line.trim()) continue;
					const item = JSON.parse(line);
					if (item.error) throw new Error(item.error);
					if (embedding) pairs = [...pairs, item];
					else if (item.reasoning) messages[messages.length - 1].reasoning = (messages[messages.length - 1].reasoning || '') + item.reasoning;
					else if (item.delta) messages[messages.length - 1].content += item.delta;
				}
				if (done) break;
			}
		} catch (e) { error = String((e as Error).message); }
		finally { busy = false; }
	}
</script>

<section class="server">
	<h3>{model.key}</h3>
	<div class="status"><span>{m.llm_server_status()}</span><strong>{status === 'active' ? m.llm_server_active() : status === 'not_started' ? m.llm_server_not_started() : m.llm_server_checking()}</strong><button onclick={refresh} disabled={busy}>{m.llm_models_refresh()}</button></div>
	<button class="restart" onclick={restart} disabled={busy}>{m.llm_server_restart()}</button>
	{#if model.model_type === 'embedding'}<p>{m.llm_server_embedding_hint()}</p>{/if}
	{#if error}<p class="error" role="alert">{error}</p>{/if}
	<div class="conversation">
		{#each messages as message}<div class="message"><strong>{message.role === 'user' ? m.llm_server_you() : model.model_name}</strong>{#if message.reasoning}<details open><summary>{m.llm_server_reasoning()}</summary><p>{message.reasoning}</p></details>{/if}<p>{message.content}</p></div>{/each}
		{#if pairs.length > 0}<p>{m.llm_server_distance_explanation()}</p>{/if}
		{#each pairs as pair}<div class="pair">{m.llm_server_pair({ first: String(pair.first), second: String(pair.second), distance: pair.distance.toFixed(6) })}</div>{/each}
	</div>
	<form onsubmit={(event) => { event.preventDefault(); void send(); }}>
		<textarea bind:value={draft} aria-label={m.llm_server_composer()} onkeydown={(event) => { if (event.key === 'Enter' && !event.shiftKey && !event.isComposing) { event.preventDefault(); void send(); } }}></textarea>
		<button type="submit" disabled={busy || !draft.trim()}>{m.llm_server_send()}</button>
	</form>
</section>
<style>
	.server { min-height: 65vh; display: flex; flex-direction: column; gap: 12px; color: inherit; }
	h3 { margin: 0; overflow-wrap: anywhere; } .status { display:flex; gap:8px; align-items:center; flex-wrap:wrap; } .status strong { margin-right:auto; }
	button { padding:6px 10px; border:1px solid #94a3b8; border-radius:6px; color:inherit; background:transparent; cursor:pointer; }
	button:disabled { opacity:.5; } .restart { align-self:flex-start; } .conversation { flex:1; overflow:auto; max-height:55vh; }
	.message, .pair { padding:8px; border-bottom:1px solid #94a3b855; overflow-wrap:anywhere; } .message p { white-space:pre-wrap; margin:4px 0; }
	form { display:flex; gap:8px; align-items:end; } textarea { flex:1; min-width:0; min-height:70px; color:inherit; background:transparent; border:1px solid #94a3b8; border-radius:6px; padding:8px; resize:vertical; }
	.error { color:#dc2626; }
</style>
