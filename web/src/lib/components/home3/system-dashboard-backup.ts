// Types and helpers for the database backup part of the System dashboard.
// The payload is pgbackup.HealthReport from the shared Go library.
import { m } from '$lib/paraglide/messages.js';
import { getLocale } from '$lib/paraglide/runtime';

export type BackupLevel = 'ok' | 'warning' | 'failed' | 'not_configured';

export type BackupProblem = {
	code: string;
	level: BackupLevel;
	message: string;
	since?: string;
};

export type BackupRun = {
	started_at: string;
	finished_at: string;
	ok: boolean;
	error?: string;
	error_kind?: string;
	backup_id?: string;
	size_bytes?: number;
};

export type BackupOperation = { last?: BackupRun; last_success?: BackupRun; failing_since?: string };

export type BackupDisk = { free_bytes: number; total_bytes: number; measured_at: string };

export type BackupStats = {
	backup_dir: string;
	backup_count: number;
	backups_bytes: number;
	latest_backup_id?: string;
	latest_backup_time?: string;
	latest_backup_bytes?: number;
	oldest_backup_time?: string;
	wal_file_count: number;
	wal_bytes: number;
	newest_wal_time?: string;
	local_disk?: BackupDisk;
	remote_enabled: boolean;
	remote_target?: string;
	remote_disk?: BackupDisk;
	retain_count: number;
	retain_days: number;
	remote_retain_count?: number;
	remote_retain_days?: number;
	operations?: Record<string, BackupOperation>;
	wal_remote?: { last_ok?: { at: string }; last_fail?: { at: string }; first_fail?: { at: string } };
};

export type BackupReport = {
	health: { level: BackupLevel; problems: BackupProblem[]; checked_at: string };
	stats?: BackupStats;
};

// A translated headline for each problem code; the server's message, which
// carries the details, is shown under it.
const problemTitles: Record<string, () => string> = {
	not_configured: m.sysdash_backup_problem_not_configured,
	config_invalid: m.sysdash_backup_problem_config_invalid,
	no_backup: m.sysdash_backup_problem_no_backup,
	backup_failed: m.sysdash_backup_problem_backup_failed,
	backup_overdue: m.sysdash_backup_problem_backup_overdue,
	archiving_off: m.sysdash_backup_problem_archiving_off,
	archiving_failing: m.sysdash_backup_problem_archiving_failing,
	remote_never_synced: m.sysdash_backup_problem_remote_never_synced,
	remote_sync_failed: m.sysdash_backup_problem_remote_sync_failed,
	remote_sync_overdue: m.sysdash_backup_problem_remote_sync_overdue,
	wal_remote_failing: m.sysdash_backup_problem_wal_remote_failing,
	remote_unreachable: m.sysdash_backup_problem_remote_unreachable,
	remote_cleanup_failed: m.sysdash_backup_problem_remote_cleanup_failed,
	remote_disk_low: m.sysdash_backup_problem_remote_disk_low,
	cleanup_failed: m.sysdash_backup_problem_cleanup_failed,
	local_disk_low: m.sysdash_backup_problem_local_disk_low,
	run_log_unreadable: m.sysdash_backup_problem_run_log_unreadable,
	archiver_unreadable: m.sysdash_backup_problem_archiver_unreadable
};

export function problemTitle(code: string): string {
	return (problemTitles[code] ?? m.sysdash_backup_problem_other)();
}

function intlLocale(): string {
	return getLocale() === 'zh-cn' ? 'zh-CN' : 'en-US';
}

export function formatWhen(iso?: string): string {
	if (!iso) return '—';
	const d = new Date(iso);
	if (Number.isNaN(d.getTime()) || d.getFullYear() < 2000) return '—';
	return new Intl.DateTimeFormat(intlLocale(), { dateStyle: 'medium', timeStyle: 'short' }).format(d);
}

export function formatAgo(iso?: string, now = Date.now()): string {
	if (!iso) return '';
	const t = Date.parse(iso);
	if (Number.isNaN(t) || new Date(t).getFullYear() < 2000) return '';
	const minutes = Math.round((t - now) / 60000);
	const rtf = new Intl.RelativeTimeFormat(intlLocale(), { numeric: 'auto' });
	if (Math.abs(minutes) < 60) return rtf.format(minutes, 'minute');
	const hours = Math.round(minutes / 60);
	if (Math.abs(hours) < 48) return rtf.format(hours, 'hour');
	return rtf.format(Math.round(hours / 24), 'day');
}

export function formatBytes(bytes?: number): string {
	if (!bytes || bytes <= 0) return '0 B';
	const units = ['B', 'KB', 'MB', 'GB', 'TB'];
	let value = bytes;
	let i = 0;
	while (value >= 1024 && i < units.length - 1) {
		value /= 1024;
		i++;
	}
	const digits = value >= 100 || i === 0 ? 0 : 1;
	return `${new Intl.NumberFormat(intlLocale(), { maximumFractionDigits: digits }).format(value)} ${units[i]}`;
}

// The earliest start among the failed problems: when the failure began.
export function failingSince(report: BackupReport): string {
	let first = '';
	for (const p of report.health.problems) {
		if (p.level !== 'failed' || !p.since) continue;
		if (!first || Date.parse(p.since) < Date.parse(first)) first = p.since;
	}
	return first;
}
