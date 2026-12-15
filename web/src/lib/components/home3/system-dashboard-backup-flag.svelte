<script lang="ts">
	// The "big flag": a full-width red alert at the top of the System dashboard
	// while the database backup is failing. Renders nothing otherwise.
	import { m } from '$lib/paraglide/messages.js';
	import ShieldAlertIcon from '@lucide/svelte/icons/shield-alert';
	import { type BackupReport, failingSince, formatAgo, formatWhen, problemTitle } from './system-dashboard-backup';

	let { report, darkMode = true }: { report: BackupReport | null; darkMode?: boolean } = $props();

	let failed = $derived(report?.health.level === 'failed');
	let problems = $derived((report?.health.problems ?? []).filter((p) => p.level === 'failed'));
	let since = $derived(report ? failingSince(report) : '');

	let danger = $derived(darkMode ? '#F87171' : '#DC2626');
	let tint = $derived(darkMode ? 'rgba(248,113,113,0.18)' : 'rgba(239,68,68,0.10)');
	let text = $derived(darkMode ? '#FEE2E2' : '#7F1D1D');
</script>

{#if failed}
	<section class="flag" role="alert" style="background:{tint}; border-color:{danger}; color:{text};">
		<div class="flag-icon" style="background:{danger};">
			<ShieldAlertIcon class="h-7 w-7" color="#FFFFFF" />
		</div>
		<div class="flag-body">
			<h2 class="flag-title" style="color:{danger};">{m.sysdash_backup_flag_title()}</h2>
			<p class="flag-sub">
				{#if since}
					{m.sysdash_backup_flag_since({ when: formatWhen(since), ago: formatAgo(since) })}
				{/if}
				{m.sysdash_backup_flag_risk()}
			</p>
			<ul class="flag-list">
				{#each problems as p (p.code)}
					<li>
						<strong>{problemTitle(p.code)}</strong>
						<span class="flag-detail">{p.message}</span>
					</li>
				{/each}
			</ul>
			<p class="flag-help">{m.sysdash_backup_flag_help()}</p>
		</div>
	</section>
{/if}

<style>
	.flag {
		display: flex;
		gap: 18px;
		align-items: flex-start;
		padding: 20px 22px;
		border: 2px solid;
		border-radius: 12px;
	}
	.flag-icon {
		flex-shrink: 0;
		width: 52px;
		height: 52px;
		border-radius: 12px;
		display: inline-flex;
		align-items: center;
		justify-content: center;
		animation: pulse 2s ease-in-out infinite;
	}
	@keyframes pulse {
		0%,
		100% {
			opacity: 1;
		}
		50% {
			opacity: 0.65;
		}
	}
	@media (prefers-reduced-motion: reduce) {
		.flag-icon {
			animation: none;
		}
	}
	.flag-body {
		display: flex;
		flex-direction: column;
		gap: 8px;
		min-width: 0;
	}
	.flag-title {
		margin: 0;
		font-size: 20px;
		font-weight: 800;
		line-height: 1.2;
	}
	.flag-sub {
		margin: 0;
		font-size: 14px;
	}
	.flag-list {
		margin: 4px 0 0;
		padding-left: 18px;
		display: flex;
		flex-direction: column;
		gap: 6px;
		font-size: 13px;
	}
	.flag-detail {
		display: block;
		opacity: 0.9;
		overflow-wrap: anywhere;
	}
	.flag-help {
		margin: 4px 0 0;
		font-size: 12px;
		opacity: 0.85;
	}
</style>
