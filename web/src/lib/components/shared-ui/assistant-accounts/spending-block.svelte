<script lang="ts">
	// Settings → Accounts → Spending (openspec assistant-spending-limits): what the user has spent in the
	// last 5 hours and 7 days, against the shared key's limits (set by an administrator, read-only here)
	// and against the user's own limits (editable).
	import { m } from '$lib/paraglide/messages.js';
	import { untrack } from 'svelte';
	import { formatUsd, getSpending, limitText, parseLimit, setOwnLimits, type Spending, type WindowView } from './spending-api';

	let { surface, card, border, muted, text, accent, reload = 0 }: { surface: string; card: string; border: string; muted: string; text: string; accent: string; reload?: number } = $props();

	let spending = $state<Spending | null>(null);
	let drafts = $state<Record<string, { five: string; weekly: string }>>({});
	let problem = $state('');
	let notice = $state('');
	let busyAssistant = $state('');

	const assistantLabel = (id: string) => (id === 'claude-code' ? 'Claude Code' : id === 'codex' ? 'Codex' : id === 'gemini' ? 'Gemini' : id);

	function show(next: Spending) {
		spending = next;
		const nextDrafts: Record<string, { five: string; weekly: string }> = {};
		for (const a of next.own_accounts) {
			nextDrafts[a.assistant] = {
				five: limitText(a.five_hour.limit_usd),
				weekly: limitText(a.weekly.limit_usd)
			};
		}
		drafts = nextDrafts;
	}

	async function load() {
		try {
			show(await getSpending());
			problem = '';
		} catch (error) {
			problem = error instanceof Error ? error.message : m.asp_load_failed({ loc: 'MID-20261201-29' });
		}
	}

	// Reloads when the page says a turn ended; the load itself must not become a dependency.
	$effect(() => {
		reload;
		untrack(() => void load());
	});

	async function save(assistant: string) {
		const d = drafts[assistant];
		if (!d) return;
		const fiveLimit = parseLimit(d.five);
		const weeklyLimit = parseLimit(d.weekly);
		if (fiveLimit === undefined || weeklyLimit === undefined) {
			problem = m.asp_limit_invalid({ loc: 'MID-20261201-43' });
			return;
		}
		busyAssistant = assistant;
		notice = '';
		try {
			show(await setOwnLimits(assistant, { five_hour_usd: fiveLimit, weekly_usd: weeklyLimit }));
			problem = '';
			notice = m.asp_saved();
		} catch (error) {
			problem = error instanceof Error ? error.message : m.asp_save_failed({ loc: 'MID-20261201-53' });
		} finally {
			busyAssistant = '';
		}
	}

	const line = (w: WindowView) => (w.limit_usd == null ? m.asp_used_no_limit({ used: formatUsd(w.used_usd) }) : m.asp_used_of({ used: formatUsd(w.used_usd), limit: formatUsd(w.limit_usd) }));
	const over = (w: WindowView) => w.limit_usd != null && w.used_usd >= w.limit_usd;
</script>

{#if spending}
	<div class="mt-4 rounded-lg p-2" style="background:{card}; border:1px solid {border};">
		<div class="mb-1 text-xs font-semibold" style="color:{text};">{m.asp_title()}</div>

		<div class="text-xs font-semibold" style="color:{text};">{m.asp_shared_title()}</div>
		<p class="text-xs" style="color:{muted};">{m.asp_shared_hint()}</p>
		{#each [[m.asp_five_hour(), spending.shared.five_hour], [m.asp_weekly(), spending.shared.weekly]] as [label, w] (label)}
			{@const win = w as WindowView}
			<div class="mt-1 text-xs" style="color:{over(win) ? '#DC2626' : text};">
				{label}: {line(win)}
				{#if over(win) && win.resume_at}<span style="color:{muted};"> · {m.asp_resume({ time: new Date(win.resume_at).toLocaleString() })}</span>{/if}
			</div>
		{/each}

		<div class="mt-3 text-xs font-semibold" style="color:{text};">{m.asp_own_title()}</div>
		<p class="text-xs" style="color:{muted};">{m.asp_own_hint()}</p>
		{#each spending.own_accounts as acct (acct.assistant)}
			<div class="mt-2 rounded-md p-2" style="background:{surface}; border:1px solid {border};">
				<div class="text-xs font-semibold" style="color:{text};">{assistantLabel(acct.assistant)}</div>
				{#each [[m.asp_five_hour(), acct.five_hour], [m.asp_weekly(), acct.weekly]] as [label, w] (label)}
					{@const win = w as WindowView}
					<div class="mt-1 text-xs" style="color:{over(win) ? '#DC2626' : text};">
						{label}: {line(win)}
						{#if over(win) && win.resume_at}<span style="color:{muted};"> · {m.asp_resume({ time: new Date(win.resume_at).toLocaleString() })}</span>{/if}
					</div>
				{/each}
				{#if drafts[acct.assistant]}
					<div class="mt-2 flex flex-wrap items-end gap-2">
						<label class="text-xs" style="color:{muted};" for="asp-five-{acct.assistant}">
							{m.asp_five_limit_label()}
							<input id="asp-five-{acct.assistant}" bind:value={drafts[acct.assistant].five} inputmode="decimal" autocomplete="off" placeholder={m.asp_no_limit_placeholder()}
								class="mt-1 block w-28 rounded-lg px-2 py-1 text-xs" style="background:{card}; color:{text}; border:1px solid {border};" />
						</label>
						<label class="text-xs" style="color:{muted};" for="asp-weekly-{acct.assistant}">
							{m.asp_weekly_limit_label()}
							<input id="asp-weekly-{acct.assistant}" bind:value={drafts[acct.assistant].weekly} inputmode="decimal" autocomplete="off" placeholder={m.asp_no_limit_placeholder()}
								class="mt-1 block w-28 rounded-lg px-2 py-1 text-xs" style="background:{card}; color:{text}; border:1px solid {border};" />
						</label>
						<button type="button" disabled={busyAssistant !== ''} onclick={() => save(acct.assistant)} class="cursor-pointer rounded-lg px-2 py-1 text-xs font-semibold disabled:opacity-40" style="background:{accent}; color:#fff;">{m.asp_save_limits()}</button>
					</div>
				{/if}
			</div>
		{/each}
		{#if notice}<p class="mt-1 text-xs" style="color:#2e9d5b;">{notice}</p>{/if}
		{#if spending.unpriced_turns > 0}<p class="mt-2 text-xs" style="color:{muted};">{m.asp_unpriced({ count: spending.unpriced_turns })}</p>{/if}
	</div>
{/if}
{#if problem}<p class="mt-2 text-xs" style="color:#DC2626;">{problem}</p>{/if}
