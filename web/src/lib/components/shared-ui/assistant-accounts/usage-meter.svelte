<script lang="ts">
	// How much of the subscription in use is spent, as VS Code shows it: "5h 25% · wk 83%".
	// Hidden when the account in use has no plan limits (an API key) or no reading is available.
	import { m } from '$lib/paraglide/messages.js';
	import { getUsage, meterParts, type Usage } from './accounts-api';

	// reload changes after each turn so the meter follows the turn that just ended.
	let { harness, reload = 0, color, background }: { harness: string; reload?: number; color: string; background: string } = $props();

	let usage = $state<Usage | null>(null);
	let seq = 0;
	let loading = $state(false);
	let asked = $state(false); // the person pressed Refresh, so an empty reading is explained

	function load() {
		const mine = ++seq;
		loading = true;
		getUsage(harness)
			.then((value) => { if (mine === seq) usage = value; })
			.catch(() => { if (mine === seq) usage = null; })
			.finally(() => { if (mine === seq) loading = false; });
	}

	$effect(() => {
		reload;
		harness;
		load();
	});

	const parts = $derived(meterParts(usage));
	const at = (name: string) => {
		const iso = usage?.windows.find((w) => w.name === name)?.resetsAt;
		return iso ? new Date(iso).toLocaleString() : '—';
	};
	const warn = $derived(!!parts && (parts.five >= 80 || parts.week >= 80));
</script>

{#if parts}
	<span
		data-cid="r-20"
		class="rounded-lg px-2 py-1 text-xs font-semibold"
		style="background:{background}; color:{warn ? '#DC2626' : color};"
		title={m.acct_meter_title({ five_reset: at('five_hour'), week_reset: at('weekly') })}
	>
		{m.acct_meter({ five: parts.five, week: parts.week })}
	</span>
{/if}
<button
	type="button"
	data-cid="r-21"
	class="rounded-lg px-2 py-1 text-xs"
	style="background:{background}; color:{color};"
	title={m.acct_meter_refresh()}
	aria-label={m.acct_meter_refresh()}
	disabled={loading}
	onclick={() => { asked = true; load(); }}
>
	{loading ? '…' : '↻'}
</button>
{#if asked && !loading && !parts}
	<span class="text-xs" style="color:{color};">{m.acct_meter_none()}</span>
{/if}
