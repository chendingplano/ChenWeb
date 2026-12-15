<script lang="ts">
	// Database backup statistics and status on the System dashboard.
	import { m } from '$lib/paraglide/messages.js';
	import HardDriveIcon from '@lucide/svelte/icons/hard-drive';
	import {
		type BackupLevel,
		type BackupReport,
		formatAgo,
		formatBytes,
		formatWhen,
		problemTitle
	} from './system-dashboard-backup';

	let { report, darkMode = true }: { report: BackupReport | null; darkMode?: boolean } = $props();

	let cardBg = $derived(darkMode ? '#1F2333' : '#FFFFFF');
	let surface2 = $derived(darkMode ? '#252A3A' : '#ECEEF2');
	let borderColor = $derived(darkMode ? '#2D3348' : '#E4E6EB');
	let textSecondary = $derived(darkMode ? '#94A3B8' : '#6B7280');
	let textMuted = $derived(darkMode ? '#64748B' : '#9CA3AF');
	let colorSuccess = $derived(darkMode ? '#34D399' : '#10B981');
	let colorSuccessTint = $derived(darkMode ? 'rgba(52,211,153,0.13)' : 'rgba(16,185,129,0.10)');
	let colorWarning = $derived(darkMode ? '#FBBF24' : '#F59E0B');
	let colorWarningTint = $derived(darkMode ? 'rgba(251,191,36,0.13)' : 'rgba(245,158,11,0.10)');
	let colorDanger = $derived(darkMode ? '#F87171' : '#EF4444');
	let colorDangerTint = $derived(darkMode ? 'rgba(248,113,113,0.16)' : 'rgba(239,68,68,0.12)');
	let colorDangerBorder = $derived(darkMode ? 'rgba(248,113,113,0.55)' : 'rgba(239,68,68,0.55)');

	let level = $derived<BackupLevel>(report?.health.level ?? 'not_configured');
	let stats = $derived(report?.stats);
	let problems = $derived(report?.health.problems ?? []);
	let ops = $derived(stats?.operations ?? {});

	function levelColor(l: BackupLevel): string {
		if (l === 'ok') return colorSuccess;
		if (l === 'failed') return colorDanger;
		if (l === 'warning') return colorWarning;
		return textSecondary;
	}
	function levelTint(l: BackupLevel): string {
		if (l === 'ok') return colorSuccessTint;
		if (l === 'failed') return colorDangerTint;
		if (l === 'warning') return colorWarningTint;
		return surface2;
	}
	function levelLabel(l: BackupLevel): string {
		if (l === 'ok') return m.sysdash_backup_level_ok();
		if (l === 'failed') return m.sysdash_backup_level_failed();
		if (l === 'warning') return m.sysdash_backup_level_warning();
		return m.sysdash_backup_level_not_configured();
	}

	// The latest moment the backups reach: the newer of the last change file
	// archived and the last full backup.
	let recoverableTo = $derived.by(() => {
		const a = stats?.newest_wal_time ? Date.parse(stats.newest_wal_time) : 0;
		const b = stats?.latest_backup_time ? Date.parse(stats.latest_backup_time) : 0;
		const t = Math.max(a || 0, b || 0);
		return t > 0 ? new Date(t).toISOString() : '';
	});
	let lastRemoteCopy = $derived(ops.remote_sync?.last_success?.finished_at ?? '');
	let lastWalCopy = $derived(stats?.wal_remote?.last_ok?.at ?? '');
	let remoteFailing = $derived(
		problems.some((p) =>
			['remote_sync_failed', 'remote_unreachable', 'wal_remote_failing', 'remote_never_synced'].includes(p.code)
		)
	);

	function diskLine(d?: { free_bytes: number; total_bytes: number }): string {
		if (!d || !d.total_bytes) return '—';
		return m.sysdash_backup_disk_free({ free: formatBytes(d.free_bytes), total: formatBytes(d.total_bytes) });
	}
</script>

<section
	class="panel-card"
	style="background:{cardBg}; border:1px solid {level === 'failed' ? colorDangerBorder : borderColor};"
>
	<div class="panel-head">
		<h2 class="panel-title">
			<HardDriveIcon class="h-4 w-4" />
			{m.sysdash_backup_title()}
		</h2>
		<span class="status-pill" style="background:{levelTint(level)}; color:{levelColor(level)};">
			<span class="dot" style="background:{levelColor(level)};"></span>
			{levelLabel(level)}
		</span>
	</div>

	{#if !report}
		<p class="muted" style="color:{textMuted};">{m.sysdash_backup_loading()}</p>
	{:else if stats}
		<div class="tile-grid">
			<div class="tile" style="background:{surface2};">
				<span class="tile-label" style="color:{textSecondary};">{m.sysdash_backup_last_full()}</span>
				<span class="tile-value">{formatAgo(stats.latest_backup_time) || '—'}</span>
				<span class="tile-sub" style="color:{textMuted};">
					{formatWhen(stats.latest_backup_time)} · {formatBytes(stats.latest_backup_bytes)}
				</span>
			</div>
			<div class="tile" style="background:{surface2};">
				<span class="tile-label" style="color:{textSecondary};">{m.sysdash_backup_recoverable()}</span>
				<span class="tile-value">{formatAgo(recoverableTo) || '—'}</span>
				<span class="tile-sub" style="color:{textMuted};">
					{m.sysdash_backup_window({ from: formatWhen(stats.oldest_backup_time), to: formatWhen(recoverableTo) })}
				</span>
			</div>
			<div class="tile" style="background:{surface2};">
				<span class="tile-label" style="color:{textSecondary};">{m.sysdash_backup_kept()}</span>
				<span class="tile-value">{stats.backup_count}</span>
				<span class="tile-sub" style="color:{textMuted};">
					{m.sysdash_backup_kept_sub({
						size: formatBytes(stats.backups_bytes),
						count: stats.retain_count,
						days: stats.retain_days
					})}
				</span>
			</div>
			<div class="tile" style="background:{surface2};">
				<span class="tile-label" style="color:{textSecondary};">{m.sysdash_backup_changes()}</span>
				<span class="tile-value">{stats.wal_file_count}</span>
				<span class="tile-sub" style="color:{textMuted};">
					{m.sysdash_backup_changes_sub({ size: formatBytes(stats.wal_bytes), ago: formatAgo(stats.newest_wal_time) || '—' })}
				</span>
			</div>
			<div class="tile" style="background:{surface2};">
				<span class="tile-label" style="color:{textSecondary};">{m.sysdash_backup_local_disk()}</span>
				<span class="tile-value tile-value-sm">{diskLine(stats.local_disk)}</span>
				<span class="tile-sub" style="color:{textMuted};">{stats.backup_dir}</span>
			</div>
			<div
				class="tile"
				style="background:{remoteFailing ? colorDangerTint : surface2}; {remoteFailing ? `border:1px solid ${colorDangerBorder};` : ''}"
			>
				<span class="tile-label" style="color:{textSecondary};">{m.sysdash_backup_remote()}</span>
				{#if stats.remote_enabled}
					<span class="tile-value tile-value-sm" style="color:{remoteFailing ? colorDanger : 'inherit'};">
						{stats.remote_target}
					</span>
					<span class="tile-sub" style="color:{textMuted};">
						{m.sysdash_backup_remote_sub({
							full: formatAgo(lastRemoteCopy) || '—',
							changes: formatAgo(lastWalCopy) || '—'
						})}
					</span>
					<span class="tile-sub" style="color:{textMuted};">
						{diskLine(stats.remote_disk)} · {m.sysdash_backup_retention({
							count: stats.remote_retain_count ?? 0,
							days: stats.remote_retain_days ?? 0
						})}
					</span>
				{:else}
					<span class="tile-value tile-value-sm" style="color:{colorWarning};">{m.sysdash_backup_remote_none()}</span>
				{/if}
			</div>
		</div>
	{/if}

	{#if problems.length > 0}
		<ul class="problem-list">
			{#each problems as p (p.code)}
				<li style="border-left:3px solid {levelColor(p.level)};">
					<span class="problem-title" style="color:{levelColor(p.level)};">{problemTitle(p.code)}</span>
					<span class="problem-detail" style="color:{textSecondary};">{p.message}</span>
				</li>
			{/each}
		</ul>
	{/if}

	{#if report}
		<p class="muted" style="color:{textMuted};">
			{m.sysdash_backup_checked({ when: formatWhen(report.health.checked_at) })}
		</p>
	{/if}
</section>

<style>
	.panel-card {
		border-radius: 12px;
		padding: 18px 20px;
		display: flex;
		flex-direction: column;
		gap: 14px;
	}
	.panel-head {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
	}
	.panel-title {
		display: inline-flex;
		align-items: center;
		gap: 8px;
		font-size: 15px;
		font-weight: 700;
		margin: 0;
	}
	.status-pill {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		font-size: 12px;
		font-weight: 700;
		padding: 4px 10px;
		border-radius: 999px;
	}
	.dot {
		width: 8px;
		height: 8px;
		border-radius: 999px;
	}
	.tile-grid {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(200px, 1fr));
		gap: 12px;
	}
	.tile {
		border-radius: 10px;
		padding: 12px 14px;
		display: flex;
		flex-direction: column;
		gap: 4px;
		min-width: 0;
	}
	.tile-label {
		font-size: 11px;
		font-weight: 600;
		text-transform: uppercase;
		letter-spacing: 0.04em;
	}
	.tile-value {
		font-size: 20px;
		font-weight: 700;
		font-variant-numeric: tabular-nums;
	}
	.tile-value-sm {
		font-size: 14px;
		overflow-wrap: anywhere;
	}
	.tile-sub {
		font-size: 12px;
		overflow-wrap: anywhere;
	}
	.problem-list {
		list-style: none;
		margin: 0;
		padding: 0;
		display: flex;
		flex-direction: column;
		gap: 8px;
	}
	.problem-list li {
		padding: 4px 0 4px 10px;
		display: flex;
		flex-direction: column;
		gap: 2px;
		font-size: 13px;
	}
	.problem-title {
		font-weight: 700;
	}
	.problem-detail {
		overflow-wrap: anywhere;
	}
	.muted {
		margin: 0;
		font-size: 12px;
	}
</style>
