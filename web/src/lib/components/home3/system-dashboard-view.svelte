<script lang="ts">
	import { onMount, untrack } from 'svelte';
	import { m } from '$lib/paraglide/messages.js';
	import { getLocale } from '$lib/paraglide/runtime';
	import { Chart } from 'svelte-echarts';
	import type { EChartsOption } from 'echarts';
	import { BarChart, LineChart, PieChart } from 'echarts/charts';
	import {
		GridComponent,
		LegendComponent,
		MarkLineComponent,
		TooltipComponent
	} from 'echarts/components';
	import { init, use } from 'echarts/core';
	import { CanvasRenderer } from 'echarts/renderers';
	import RefreshCwIcon from '@lucide/svelte/icons/refresh-cw';
	import TagIcon from '@lucide/svelte/icons/tag';
	import ClockIcon from '@lucide/svelte/icons/clock';
	import CircleAlertIcon from '@lucide/svelte/icons/circle-alert';
	import AlertTriangleIcon from '@lucide/svelte/icons/triangle-alert';
	import ActivityIcon from '@lucide/svelte/icons/activity';
	import DatabaseIcon from '@lucide/svelte/icons/database';
	import SystemDashboardBackupFlag from './system-dashboard-backup-flag.svelte';
	import SystemDashboardBackupPanel from './system-dashboard-backup-panel.svelte';
	import type { BackupReport } from './system-dashboard-backup';

	use([
		BarChart,
		LineChart,
		PieChart,
		GridComponent,
		LegendComponent,
		MarkLineComponent,
		TooltipComponent,
		CanvasRenderer
	]);

	let { darkMode = true }: { darkMode?: boolean } = $props();

	type AlertCounts = { open: number; total: number };
	type TrendPoint = { bucket: string; errors: number; warnings: number };
	type ProcessHealth = {
		url?: string;
		ok?: boolean;
		model_loaded?: boolean;
		error?: string;
		checked_at?: string;
	};
	type MonitorProcess = {
		id: string;
		state: 'ok' | 'missing' | 'error' | string;
		healthy: boolean;
		processing_paused?: boolean;
		health?: ProcessHealth;
		detail?: string;
	};
	type DashboardPayload = {
		status: boolean;
		release_version: string;
		build_number: string;
		started_at: string;
		errors: AlertCounts;
		warnings: AlertCounts;
		alert_trend: TrendPoint[];
		processes: MonitorProcess[];
		backup?: BackupReport;
		error_msg?: string;
	};

	type DBServer = { max: number; reserved: number; used: number };
	type DBByDatabase = {
		database: string;
		total: number;
		active: number;
		idle: number;
		idle_in_transaction: number;
		other: number;
	};
	type DBPool = { name: string; max_open: number; open: number; in_use: number; idle: number };
	type DBPayload = {
		status: boolean;
		sampled_at: string;
		server: DBServer;
		by_database: DBByDatabase[];
		pools: DBPool[];
		error_msg?: string;
	};
	type DBSample = { time: string; used: number };

	const DB_INTERVAL_DEFAULT_SEC = 30;
	const DB_INTERVAL_MIN_SEC = 5;
	const DB_INTERVAL_MAX_SEC = 3600;
	const DB_HISTORY_LIMIT = 120;

	const processNames: Record<string, () => string> = {
		chenweb: () => 'ChenWeb',
		'doc-processor': () => m.nav_doc_processor_dashboard(),
		kratos: () => 'Kratos',
		nats: () => 'NATS',
		'doc-service': () => 'Doc Service',
		'pdf-parser': () => 'pdf-parser',
		caddy: () => 'Caddy',
		'parser-result-converter': () => 'parser-result-converter',
		'deepseek-watcher': () => 'deepseek-watcher',
		mirage: () => 'Mirage'
	};

	let rootEl: HTMLElement | undefined = $state();
	let loading = $state(true);
	let refreshing = $state(false);
	let error = $state('');
	let autoRefresh = $state(true);
	let lastUpdated = $state('');

	let releaseVersion = $state('');
	let buildNumber = $state('');
	let startedAt = $state('');
	let errors = $state<AlertCounts>({ open: 0, total: 0 });
	let warnings = $state<AlertCounts>({ open: 0, total: 0 });
	let alertTrend = $state<TrendPoint[]>([]);
	let processes = $state<MonitorProcess[]>([]);

	let dbIntervalSec = $state(DB_INTERVAL_DEFAULT_SEC);
	let backup = $state<BackupReport | null>(null);
	let dbMonitoring = $state(true);
	let dbRefreshing = $state(false);
	let dbError = $state('');
	let dbServer = $state<DBServer>({ max: 0, reserved: 0, used: 0 });
	let dbByDatabase = $state<DBByDatabase[]>([]);
	let dbPools = $state<DBPool[]>([]);
	let dbHistory = $state<DBSample[]>([]);
	let dbLastSampled = $state('');

	// Design tokens matching home3
	let pageBg = $derived(darkMode ? '#171B26' : '#F2F4F7');
	let cardBg = $derived(darkMode ? '#1F2333' : '#FFFFFF');
	let surface2 = $derived(darkMode ? '#252A3A' : '#ECEEF2');
	let borderColor = $derived(darkMode ? '#2D3348' : '#E4E6EB');
	let accent = $derived(darkMode ? '#818CF8' : '#6366F1');
	let accentTint = $derived(darkMode ? 'rgba(129,140,248,0.14)' : 'rgba(99,102,241,0.10)');
	let textPrimary = $derived(darkMode ? '#E2E8F0' : '#111827');
	let textSecondary = $derived(darkMode ? '#94A3B8' : '#6B7280');
	let textMuted = $derived(darkMode ? '#64748B' : '#9CA3AF');
	let colorSuccess = $derived(darkMode ? '#34D399' : '#10B981');
	let colorSuccessTint = $derived(darkMode ? 'rgba(52,211,153,0.13)' : 'rgba(16,185,129,0.10)');
	let colorWarning = $derived(darkMode ? '#FBBF24' : '#F59E0B');
	let colorWarningTint = $derived(darkMode ? 'rgba(251,191,36,0.13)' : 'rgba(245,158,11,0.10)');
	let colorDanger = $derived(darkMode ? '#F87171' : '#EF4444');
	let colorDangerTint = $derived(darkMode ? 'rgba(248,113,113,0.16)' : 'rgba(239,68,68,0.12)');
	let colorDangerBorder = $derived(darkMode ? 'rgba(248,113,113,0.55)' : 'rgba(239,68,68,0.55)');

	async function load(isBackground = false) {
		if (isBackground && (!rootEl || rootEl.closest('[hidden]'))) return;
		if (isBackground && refreshing) return;
		refreshing = true;
		if (!isBackground && processes.length === 0) loading = true;
		try {
			const res = await fetch('/api/v1/system-admin/system-dashboard', {
				credentials: 'same-origin'
			});
			const body = (await res.json().catch(() => ({}))) as DashboardPayload;
			if (!res.ok || !body.status) {
				throw new Error(body.error_msg || m.sysdash_load_error());
			}
			releaseVersion = body.release_version ?? '';
			buildNumber = body.build_number ?? '';
			startedAt = body.started_at ?? '';
			errors = body.errors ?? { open: 0, total: 0 };
			warnings = body.warnings ?? { open: 0, total: 0 };
			alertTrend = body.alert_trend ?? [];
			processes = body.processes ?? [];
			backup = body.backup ?? null;
			error = '';
			lastUpdated = new Intl.DateTimeFormat(getLocale() === 'zh-cn' ? 'zh-CN' : 'en-US', {
				timeStyle: 'medium'
			}).format(new Date());
		} catch (err) {
			error = err instanceof Error ? err.message : m.sysdash_load_error();
		} finally {
			loading = false;
			refreshing = false;
		}
	}

	onMount(() => {
		void load(false);
		const timer = setInterval(() => {
			if (autoRefresh) void load(true);
		}, 10000);
		return () => clearInterval(timer);
	});

	function formatStartTime(iso: string): string {
		if (!iso) return m.sysdash_unspecified();
		const d = new Date(iso);
		if (Number.isNaN(d.getTime())) return iso;
		return new Intl.DateTimeFormat(getLocale() === 'zh-cn' ? 'zh-CN' : 'en-US', {
			dateStyle: 'medium',
			timeStyle: 'short'
		}).format(d);
	}

	function formatUptime(iso: string): string {
		if (!iso) return '';
		const start = Date.parse(iso);
		if (Number.isNaN(start)) return '';
		const diffSec = Math.max(0, Math.floor((Date.now() - start) / 1000));
		const days = Math.floor(diffSec / 86400);
		const hours = Math.floor((diffSec % 86400) / 3600);
		const mins = Math.floor((diffSec % 3600) / 60);
		if (days > 0) return `${days}d ${hours}h`;
		if (hours > 0) return `${hours}h ${mins}m`;
		return `${mins}m`;
	}

	function processLabel(id: string): string {
		return processNames[id]?.() ?? id;
	}

	function processStatusLabel(p: MonitorProcess): string {
		if (!p.healthy) {
			if (p.state === 'missing') return m.sysdash_status_missing();
			if (p.state === 'error') return m.sysdash_status_error();
			return m.sysdash_status_failed();
		}
		if (p.processing_paused) return m.sysdash_status_paused();
		return m.sysdash_status_healthy();
	}

	function cubeColors(p: MonitorProcess): { top: string; left: string; right: string } {
		if (!p.healthy) {
			return darkMode
				? { top: '#FCA5A5', left: '#EF4444', right: '#B91C1C' }
				: { top: '#F87171', left: '#DC2626', right: '#991B1B' };
		}
		if (p.processing_paused) {
			return darkMode
				? { top: '#FDE68A', left: '#F59E0B', right: '#B45309' }
				: { top: '#FCD34D', left: '#D97706', right: '#92400E' };
		}
		return darkMode
			? { top: '#6EE7B7', left: '#10B981', right: '#047857' }
			: { top: '#34D399', left: '#059669', right: '#065F46' };
	}

	let healthyCount = $derived(processes.filter((p) => p.healthy).length);
	let failedCount = $derived(processes.filter((p) => !p.healthy).length);
	let pausedCount = $derived(processes.filter((p) => p.healthy && p.processing_paused).length);
	let activeHealthyCount = $derived(healthyCount - pausedCount);

	function clampDbInterval(n: number): number {
		if (!Number.isFinite(n)) return DB_INTERVAL_DEFAULT_SEC;
		return Math.min(DB_INTERVAL_MAX_SEC, Math.max(DB_INTERVAL_MIN_SEC, Math.round(n)));
	}

	async function loadDbConnections(isBackground = false) {
		if (isBackground && (!rootEl || rootEl.closest('[hidden]'))) return;
		if (dbRefreshing) return;
		dbRefreshing = true;
		try {
			const res = await fetch('/api/v1/system-admin/db-connections', {
				credentials: 'same-origin'
			});
			const body = (await res.json().catch(() => ({}))) as DBPayload;
			if (!res.ok || !body.status) {
				throw new Error(body.error_msg || m.sysdash_db_load_error());
			}
			dbServer = body.server;
			dbByDatabase = body.by_database ?? [];
			dbPools = body.pools ?? [];
			const time = new Intl.DateTimeFormat(getLocale() === 'zh-cn' ? 'zh-CN' : 'en-US', {
				timeStyle: 'medium'
			}).format(new Date(body.sampled_at));
			dbLastSampled = time;
			dbHistory = [...dbHistory, { time, used: body.server.used }].slice(-DB_HISTORY_LIMIT);
			dbError = '';
		} catch (err) {
			dbError = err instanceof Error ? err.message : m.sysdash_db_load_error();
		} finally {
			dbRefreshing = false;
		}
	}

	// Sample now, then every dbIntervalSec seconds while monitoring is on.
	// The loader runs untracked: it reads and writes state (dbRefreshing,
	// dbHistory), which would otherwise re-run this effect after every sample.
	$effect(() => {
		if (!dbMonitoring) return;
		const sec = clampDbInterval(dbIntervalSec);
		untrack(() => void loadDbConnections(false));
		const timer = setInterval(() => void loadDbConnections(true), sec * 1000);
		return () => clearInterval(timer);
	});

	let dbUsedPct = $derived(dbServer.max > 0 ? Math.round((dbServer.used / dbServer.max) * 100) : 0);
	let dbColor = $derived(dbUsedPct >= 90 ? colorDanger : dbUsedPct >= 70 ? colorWarning : colorSuccess);

	// animation is off: each sample rebuilds the options, and a replayed
	// fade-in made the max-line label flash.
	let dbChartOption = $derived<EChartsOption>({
		animation: false,
		tooltip: {
			trigger: 'axis',
			backgroundColor: darkMode ? '#141824' : '#FFFFFF',
			borderColor,
			textStyle: { color: textPrimary }
		},
		grid: { top: 16, left: 42, right: 16, bottom: 28 },
		xAxis: {
			type: 'category',
			data: dbHistory.map((pt) => pt.time),
			axisLabel: { color: textMuted, fontSize: 11 },
			axisLine: { lineStyle: { color: borderColor } }
		},
		yAxis: {
			type: 'value',
			min: 0,
			max: Math.max(dbServer.max, 1),
			axisLabel: { color: textMuted, fontSize: 11 },
			splitLine: { lineStyle: { color: borderColor, type: 'dashed' } }
		},
		series: [
			{
				name: m.sysdash_db_used(),
				type: 'line',
				smooth: true,
				showSymbol: dbHistory.length < 40,
				lineStyle: { color: accent, width: 2 },
				itemStyle: { color: accent },
				areaStyle: { color: accentTint },
				data: dbHistory.map((pt) => pt.used),
				markLine: {
					silent: true,
					animation: false,
					symbol: 'none',
					lineStyle: { color: colorDanger, type: 'dashed' },
					label: {
						position: 'insideEndTop',
						color: colorDanger,
						formatter: m.sysdash_db_max_line({ max: dbServer.max })
					},
					data: [{ yAxis: dbServer.max }]
				}
			}
		]
	});

	let healthChartOption = $derived<EChartsOption>({
		tooltip: {
			trigger: 'item',
			backgroundColor: darkMode ? '#141824' : '#FFFFFF',
			borderColor,
			textStyle: { color: textPrimary }
		},
		legend: {
			bottom: 0,
			textStyle: { color: textSecondary, fontSize: 12 }
		},
		series: [
			{
				type: 'pie',
				radius: ['52%', '76%'],
				center: ['50%', '44%'],
				avoidLabelOverlap: true,
				itemStyle: {
					borderColor: cardBg,
					borderWidth: 2,
					borderRadius: 4
				},
				label: {
					show: true,
					position: 'center',
					formatter: `${healthyCount}/${processes.length}`,
					fontSize: 20,
					fontWeight: 700,
					color: failedCount > 0 ? colorDanger : textPrimary
				},
				data: [
					{
						value: activeHealthyCount,
						name: m.sysdash_series_healthy(),
						itemStyle: { color: colorSuccess }
					},
					{
						value: pausedCount,
						name: m.sysdash_series_paused(),
						itemStyle: { color: colorWarning }
					},
					{
						value: failedCount,
						name: m.sysdash_series_failed(),
						itemStyle: { color: colorDanger }
					}
				].filter((d) => d.value > 0)
			}
		]
	});

	let alertsChartOption = $derived<EChartsOption>({
		tooltip: {
			trigger: 'axis',
			backgroundColor: darkMode ? '#141824' : '#FFFFFF',
			borderColor,
			textStyle: { color: textPrimary }
		},
		legend: {
			bottom: 0,
			textStyle: { color: textSecondary, fontSize: 12 }
		},
		grid: {
			top: 16,
			left: 42,
			right: 16,
			bottom: 48
		},
		xAxis: {
			type: 'category',
			data: alertTrend.map((pt) => {
				const d = new Date(pt.bucket);
				return Number.isNaN(d.getTime())
					? pt.bucket
					: d.toLocaleTimeString(getLocale() === 'zh-cn' ? 'zh-CN' : 'en-US', {
							hour: '2-digit',
							minute: '2-digit'
						});
			}),
			axisLabel: { color: textMuted, fontSize: 11 },
			axisLine: { lineStyle: { color: borderColor } }
		},
		yAxis: {
			type: 'value',
			minInterval: 1,
			axisLabel: { color: textMuted, fontSize: 11 },
			splitLine: { lineStyle: { color: borderColor, type: 'dashed' } }
		},
		series: [
			{
				name: m.sysdash_series_errors(),
				type: 'bar',
				stack: 'alerts',
				barMaxWidth: 22,
				itemStyle: { color: colorDanger, borderRadius: [3, 3, 0, 0] },
				data: alertTrend.map((pt) => pt.errors)
			},
			{
				name: m.sysdash_series_warnings(),
				type: 'bar',
				stack: 'alerts',
				barMaxWidth: 22,
				itemStyle: { color: colorWarning, borderRadius: [3, 3, 0, 0] },
				data: alertTrend.map((pt) => pt.warnings)
			}
		]
	});
</script>

<div
	bind:this={rootEl}
	class="sysdash select-text"
	style="background:{pageBg}; color:{textPrimary};"
>
	<!-- Hero Header Card -->
	<section
		class="hero-card"
		style="background:{cardBg}; border:1px solid {borderColor};"
	>
		<div class="hero-left">
			<div class="hero-illustration" style="background:{accentTint}; border:1px solid {accent}33;">
				<!-- System telemetry & cluster SVG illustration -->
				<svg viewBox="0 0 64 64" width="44" height="44" fill="none" aria-hidden="true">
					<rect x="8" y="10" width="48" height="34" rx="6" stroke={accent} stroke-width="2.2" fill={darkMode ? '#141824' : '#F8FAFC'} />
					<path d="M14 28 L22 28 L26 19 L32 35 L38 23 L42 28 L50 28" stroke={failedCount > 0 ? colorDanger : colorSuccess} stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round" />
					<circle cx="18" cy="17" r="2" fill={colorSuccess} />
					<circle cx="25" cy="17" r="2" fill={colorWarning} />
					<circle cx="32" cy="17" r="2" fill={failedCount > 0 ? colorDanger : accent} />
					<path d="M22 50 H42 M32 44 V50" stroke={textSecondary} stroke-width="2.2" stroke-linecap="round" />
				</svg>
			</div>
			<div>
				<p class="eyebrow" style="color:{accent};">{m.sysdash_eyebrow()}</p>
				<h1 class="title">{m.sysdash_title()}</h1>
				<p class="subtitle" style="color:{textSecondary};">{m.sysdash_subtitle()}</p>
			</div>
		</div>
		<div class="hero-actions">
			{#if lastUpdated}
				<span class="updated-pill" style="background:{surface2}; color:{textSecondary};">
					{m.sysdash_last_updated({ time: lastUpdated })}
				</span>
			{/if}
			<label class="auto-toggle" style="color:{textSecondary};">
				<input type="checkbox" bind:checked={autoRefresh} />
				<span>{m.sysdash_auto_refresh()}</span>
			</label>
			<button
				type="button"
				class="refresh-btn"
				onclick={() => load(false)}
				disabled={refreshing}
				style="background:{accentTint}; color:{accent}; border:1px solid {accent}44;"
			>
				<RefreshCwIcon class="h-4 w-4 {refreshing ? 'animate-spin' : ''}" />
				<span>{refreshing ? m.sysdash_refreshing() : m.sysdash_refresh()}</span>
			</button>
		</div>
	</section>

	{#if error}
		<div
			class="error-banner"
			role="alert"
			style="background:{colorDangerTint}; border:1px solid {colorDangerBorder}; color:{colorDanger};"
		>
			<CircleAlertIcon class="h-4 w-4 shrink-0" />
			<span>{error}</span>
		</div>
	{/if}

	<SystemDashboardBackupFlag report={backup} {darkMode} />

	<!-- KPI Summary Row -->
	<section class="kpi-grid">
		<div class="kpi-card" style="background:{cardBg}; border:1px solid {borderColor};">
			<div class="kpi-head">
				<span class="kpi-label" style="color:{textSecondary};">{m.sysdash_release_label()}</span>
				<span class="kpi-icon" style="background:{accentTint}; color:{accent};">
					<TagIcon class="h-4 w-4" />
				</span>
			</div>
			<div class="kpi-value">{releaseVersion || m.sysdash_unspecified()}</div>
			<div class="kpi-sub" style="color:{textMuted};">
				{buildNumber ? m.sysdash_build_label({ build: buildNumber }) : m.sysdash_eyebrow()}
			</div>
		</div>

		<div class="kpi-card" style="background:{cardBg}; border:1px solid {borderColor};">
			<div class="kpi-head">
				<span class="kpi-label" style="color:{textSecondary};">{m.sysdash_start_time_label()}</span>
				<span class="kpi-icon" style="background:{colorSuccessTint}; color:{colorSuccess};">
					<ClockIcon class="h-4 w-4" />
				</span>
			</div>
			<div class="kpi-value kpi-value-sm">{formatStartTime(startedAt)}</div>
			<div class="kpi-sub" style="color:{textMuted};">
				{startedAt ? m.sysdash_uptime({ uptime: formatUptime(startedAt) }) : ''}
			</div>
		</div>

		<div
			class="kpi-card"
			style="background:{cardBg}; border:1px solid {errors.open > 0 ? colorDangerBorder : borderColor};"
		>
			<div class="kpi-head">
				<span class="kpi-label" style="color:{textSecondary};">{m.sysdash_errors_label()}</span>
				<span class="kpi-icon" style="background:{colorDangerTint}; color:{colorDanger};">
					<CircleAlertIcon class="h-4 w-4" />
				</span>
			</div>
			<div class="kpi-value" style="color:{errors.open > 0 ? colorDanger : textPrimary};">
				{errors.open}
			</div>
			<div class="kpi-sub" style="color:{textMuted};">
				{m.sysdash_open_total({ open: errors.open, total: errors.total })}
			</div>
		</div>

		<div
			class="kpi-card"
			style="background:{cardBg}; border:1px solid {warnings.open > 0 ? colorWarning + '66' : borderColor};"
		>
			<div class="kpi-head">
				<span class="kpi-label" style="color:{textSecondary};">{m.sysdash_warnings_label()}</span>
				<span class="kpi-icon" style="background:{colorWarningTint}; color:{colorWarning};">
					<AlertTriangleIcon class="h-4 w-4" />
				</span>
			</div>
			<div class="kpi-value" style="color:{warnings.open > 0 ? colorWarning : textPrimary};">
				{warnings.open}
			</div>
			<div class="kpi-sub" style="color:{textMuted};">
				{m.sysdash_open_total({ open: warnings.open, total: warnings.total })}
			</div>
		</div>
	</section>

	<SystemDashboardBackupPanel report={backup} {darkMode} />

	<!-- Charts Row -->
	<section class="charts-grid">
		<div class="panel-card" style="background:{cardBg}; border:1px solid {borderColor};">
			<div class="panel-head">
				<h2 class="panel-title">{m.sysdash_chart_health_title()}</h2>
				<div class="panel-actions">
					{#if lastUpdated}
						<span class="updated-pill" style="background:{surface2}; color:{textSecondary};">
							{m.sysdash_panel_last_updated({ time: lastUpdated })}
						</span>
					{/if}
					<span
						class="count-badge"
						style="background:{failedCount > 0 ? colorDangerTint : colorSuccessTint}; color:{failedCount > 0 ? colorDanger : colorSuccess};"
					>
						{m.sysdash_processes_healthy_count({ healthy: healthyCount, total: processes.length })}
					</span>
				</div>
			</div>
			<div class="chart-box">
				{#if processes.length > 0}
					<Chart {init} options={healthChartOption} style="width:100%;height:100%;" />
				{/if}
			</div>
		</div>

		<div class="panel-card" style="background:{cardBg}; border:1px solid {borderColor};">
			<div class="panel-head">
				<h2 class="panel-title">{m.sysdash_chart_alerts_title()}</h2>
				<ActivityIcon class="h-4 w-4" style="color:{textMuted};" />
			</div>
			<div class="chart-box">
				{#if alertTrend.length === 0 && !loading}
					<div class="chart-empty" style="color:{textMuted};">
						{m.sysdash_chart_no_alerts()}
					</div>
				{:else}
					<Chart {init} options={alertsChartOption} style="width:100%;height:100%;" />
				{/if}
			</div>
		</div>
	</section>

	<!-- Database connections monitor -->
	<section class="panel-card" style="background:{cardBg}; border:1px solid {borderColor};">
		<div class="panel-head">
			<div>
				<h2 class="panel-title">{m.sysdash_db_title()}</h2>
				<p class="panel-sub" style="color:{textSecondary};">{m.sysdash_db_subtitle()}</p>
			</div>
			<div class="panel-actions">
				{#if dbLastSampled}
					<span class="updated-pill" style="background:{surface2}; color:{textSecondary};">
						{m.sysdash_panel_last_updated({ time: dbLastSampled })}
					</span>
				{/if}
				<label class="auto-toggle" style="color:{textSecondary};">
					<input type="checkbox" bind:checked={dbMonitoring} />
					<span>{m.sysdash_db_monitor_toggle()}</span>
				</label>
				<label class="auto-toggle" style="color:{textSecondary};">
					<span>{m.sysdash_db_interval_label()}</span>
					<input
						type="number"
						class="interval-input"
						min={DB_INTERVAL_MIN_SEC}
						max={DB_INTERVAL_MAX_SEC}
						bind:value={dbIntervalSec}
						onchange={() => (dbIntervalSec = clampDbInterval(dbIntervalSec))}
						style="background:{surface2}; color:{textPrimary}; border:1px solid {borderColor};"
					/>
					<span>{m.sysdash_db_interval_unit()}</span>
				</label>
				<button
					type="button"
					class="refresh-btn refresh-btn-sm"
					onclick={() => loadDbConnections(false)}
					disabled={dbRefreshing}
					style="background:{accentTint}; color:{accent}; border:1px solid {accent}44;"
				>
					<RefreshCwIcon class="h-3.5 w-3.5 {dbRefreshing ? 'animate-spin' : ''}" />
					<span>{dbRefreshing ? m.sysdash_refreshing() : m.sysdash_refresh()}</span>
				</button>
			</div>
		</div>

		{#if dbError}
			<div
				class="error-banner"
				role="alert"
				style="background:{colorDangerTint}; border:1px solid {colorDangerBorder}; color:{colorDanger};"
			>
				<CircleAlertIcon class="h-4 w-4 shrink-0" />
				<span>{dbError}</span>
			</div>
		{/if}

		<div class="db-summary">
			<div class="db-meter">
				<div class="kpi-head">
					<span class="kpi-label" style="color:{textSecondary};">{m.sysdash_db_server_label()}</span>
					<span class="kpi-icon" style="background:{accentTint}; color:{accent};">
						<DatabaseIcon class="h-4 w-4" />
					</span>
				</div>
				<div class="kpi-value" style="color:{dbColor};">
					{dbServer.used} / {dbServer.max}
				</div>
				<div class="meter-track" style="background:{surface2};">
					<div class="meter-fill" style="width:{Math.min(dbUsedPct, 100)}%; background:{dbColor};"></div>
				</div>
				<div class="kpi-sub" style="color:{textMuted};">
					{m.sysdash_db_server_sub({ pct: dbUsedPct, reserved: dbServer.reserved })}
				</div>
			</div>

			{#each dbPools as pool (pool.name)}
				<div class="db-meter">
					<div class="kpi-head">
						<span class="kpi-label" style="color:{textSecondary};">
							{m.sysdash_db_pool_label({ name: pool.name })}
						</span>
					</div>
					<div class="kpi-value">
						{pool.open} / {pool.max_open > 0 ? pool.max_open : m.sysdash_db_unlimited()}
					</div>
					<div class="meter-track" style="background:{surface2};">
						<div
							class="meter-fill"
							style="width:{pool.max_open > 0 ? Math.min(100, (pool.open / pool.max_open) * 100) : 0}%; background:{accent};"
						></div>
					</div>
					<div class="kpi-sub" style="color:{textMuted};">
						{m.sysdash_db_pool_sub({ inUse: pool.in_use, idle: pool.idle })}
					</div>
				</div>
			{/each}
		</div>

		<div class="chart-box">
			{#if dbHistory.length > 0}
				<Chart {init} options={dbChartOption} style="width:100%;height:100%;" />
			{/if}
		</div>

		{#if dbByDatabase.length > 0}
			<table class="db-table" style="border-color:{borderColor};">
				<thead>
					<tr style="color:{textSecondary};">
						<th>{m.sysdash_db_col_database()}</th>
						<th>{m.sysdash_db_col_total()}</th>
						<th>{m.sysdash_db_col_active()}</th>
						<th>{m.sysdash_db_col_idle()}</th>
						<th>{m.sysdash_db_col_idle_txn()}</th>
					</tr>
				</thead>
				<tbody>
					{#each dbByDatabase as row (row.database)}
						<tr style="border-top:1px solid {borderColor};">
							<td>{row.database || m.sysdash_unspecified()}</td>
							<td>{row.total}</td>
							<td>{row.active}</td>
							<td>{row.idle}</td>
							<td style="color:{row.idle_in_transaction > 0 ? colorWarning : 'inherit'};">
								{row.idle_in_transaction}
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
		{/if}
	</section>

	<!-- Monitored Processes Cube Grid -->
	<section class="panel-card" style="background:{cardBg}; border:1px solid {borderColor};">
		<div class="panel-head">
			<div>
				<h2 class="panel-title">{m.sysdash_processes_title()}</h2>
				<p class="panel-sub" style="color:{textSecondary};">{m.sysdash_processes_subtitle()}</p>
			</div>
			<div class="panel-actions">
				{#if lastUpdated}
					<span class="updated-pill" style="background:{surface2}; color:{textSecondary};">
						{m.sysdash_panel_last_updated({ time: lastUpdated })}
					</span>
				{/if}
				<span
					class="count-badge"
					style="background:{failedCount > 0 ? colorDangerTint : colorSuccessTint}; color:{failedCount > 0 ? colorDanger : colorSuccess};"
				>
					{m.sysdash_processes_healthy_count({ healthy: healthyCount, total: processes.length })}
				</span>
				<button
					type="button"
					class="refresh-btn refresh-btn-sm"
					onclick={() => load(false)}
					disabled={refreshing}
					style="background:{accentTint}; color:{accent}; border:1px solid {accent}44;"
				>
					<RefreshCwIcon class="h-3.5 w-3.5 {refreshing ? 'animate-spin' : ''}" />
					<span>{refreshing ? m.sysdash_refreshing() : m.sysdash_refresh()}</span>
				</button>
			</div>
		</div>

		<div class="process-grid">
			{#each processes as proc (proc.id)}
				{@const cube = cubeColors(proc)}
				{@const isFailed = !proc.healthy}
				{@const isPaused = proc.healthy && !!proc.processing_paused}
				<div
					class="process-tile"
					class:process-failed={isFailed}
					title={proc.detail || processStatusLabel(proc)}
					style="
						background:{isFailed ? colorDangerTint : isPaused ? colorWarningTint : surface2};
						border:1px solid {isFailed ? colorDangerBorder : isPaused ? colorWarning + '66' : borderColor};
					"
				>
					<div class="cube-wrap" aria-hidden="true">
						<!-- 3D Isometric Cube Icon -->
						<svg viewBox="0 0 48 48" width="42" height="42">
							<!-- Top face -->
							<polygon points="24,4 42,14 24,24 6,14" fill={cube.top} />
							<!-- Left face -->
							<polygon points="6,14 24,24 24,44 6,34" fill={cube.left} />
							<!-- Right face -->
							<polygon points="24,24 42,14 42,34 24,44" fill={cube.right} />
							<!-- Crisp edges -->
							<polyline
								points="24,4 42,14 42,34 24,44 6,34 6,14 24,4"
								fill="none"
								stroke={darkMode ? 'rgba(15,23,42,0.45)' : 'rgba(255,255,255,0.45)'}
								stroke-width="1.2"
								stroke-linejoin="round"
							/>
						</svg>
					</div>
					<div class="process-info">
						<div class="process-name" style="color:{isFailed ? colorDanger : textPrimary};">
							{processLabel(proc.id)}
						</div>
						<div class="process-status">
							<span
								class="status-dot"
								style="background:{isFailed ? colorDanger : isPaused ? colorWarning : colorSuccess};"
							></span>
							<span
								style="color:{isFailed ? colorDanger : isPaused ? colorWarning : colorSuccess}; font-weight:600;"
							>
								{processStatusLabel(proc)}
							</span>
						</div>
						{#if proc.detail}
							<div class="process-detail" style="color:{isFailed ? colorDanger : textMuted};">
								{proc.detail}
							</div>
						{/if}
					</div>
				</div>
			{/each}
		</div>
	</section>
</div>

<style>
	.sysdash {
		min-height: 100%;
		padding: 24px;
		display: flex;
		flex-direction: column;
		gap: 20px;
	}
	.hero-card {
		border-radius: 14px;
		padding: 20px 24px;
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 16px;
	}
	.hero-left {
		display: flex;
		align-items: center;
		gap: 16px;
	}
	.hero-illustration {
		width: 60px;
		height: 60px;
		border-radius: 12px;
		display: flex;
		align-items: center;
		justify-content: center;
		flex-shrink: 0;
	}
	.eyebrow {
		font-size: 11px;
		font-weight: 700;
		text-transform: uppercase;
		letter-spacing: 0.08em;
		margin: 0 0 2px;
	}
	.title {
		font-size: 22px;
		font-weight: 700;
		margin: 0;
		line-height: 1.2;
	}
	.subtitle {
		font-size: 13px;
		margin: 4px 0 0;
	}
	.hero-actions {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 12px;
	}
	.updated-pill {
		font-size: 12px;
		padding: 5px 10px;
		border-radius: 999px;
	}
	.auto-toggle {
		display: flex;
		align-items: center;
		gap: 6px;
		font-size: 12px;
		cursor: pointer;
	}
	.refresh-btn {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		font-size: 13px;
		font-weight: 600;
		padding: 7px 14px;
		border-radius: 8px;
		cursor: pointer;
	}
	.refresh-btn:disabled {
		opacity: 0.6;
		cursor: not-allowed;
	}
	.error-banner {
		display: flex;
		align-items: center;
		gap: 8px;
		padding: 12px 16px;
		border-radius: 10px;
		font-size: 13px;
	}
	.kpi-grid {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(210px, 1fr));
		gap: 16px;
	}
	.kpi-card {
		border-radius: 12px;
		padding: 18px 20px;
		display: flex;
		flex-direction: column;
		gap: 8px;
	}
	.kpi-head {
		display: flex;
		align-items: center;
		justify-content: space-between;
	}
	.kpi-label {
		font-size: 12px;
		font-weight: 600;
		text-transform: uppercase;
		letter-spacing: 0.04em;
	}
	.kpi-icon {
		width: 30px;
		height: 30px;
		border-radius: 8px;
		display: inline-flex;
		align-items: center;
		justify-content: center;
	}
	.kpi-value {
		font-size: 26px;
		font-weight: 700;
		line-height: 1.2;
		font-variant-numeric: tabular-nums;
	}
	.kpi-value-sm {
		font-size: 17px;
	}
	.kpi-sub {
		font-size: 12px;
	}
	.charts-grid {
		display: grid;
		grid-template-columns: minmax(280px, 1fr) minmax(360px, 2fr);
		gap: 16px;
	}
	@media (max-width: 960px) {
		.charts-grid {
			grid-template-columns: 1fr;
		}
	}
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
	.panel-actions {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 8px;
	}
	.refresh-btn-sm {
		font-size: 12px;
		padding: 4px 10px;
	}
	.panel-title {
		font-size: 15px;
		font-weight: 700;
		margin: 0;
	}
	.panel-sub {
		font-size: 12px;
		margin: 3px 0 0;
	}
	.count-badge {
		font-size: 12px;
		font-weight: 600;
		padding: 4px 10px;
		border-radius: 999px;
		white-space: nowrap;
	}
	.chart-box {
		height: 240px;
		width: 100%;
	}
	.chart-empty {
		height: 100%;
		display: flex;
		align-items: center;
		justify-content: center;
		font-size: 13px;
	}
	.process-grid {
		display: grid;
		grid-template-columns: repeat(auto-fill, minmax(210px, 1fr));
		gap: 12px;
	}
	.process-tile {
		border-radius: 10px;
		padding: 14px;
		display: flex;
		align-items: center;
		gap: 12px;
		transition: transform 0.15s ease, box-shadow 0.15s ease;
	}
	.process-tile.process-failed {
		box-shadow: 0 0 0 1px rgba(239, 68, 68, 0.35), 0 6px 18px rgba(239, 68, 68, 0.14);
	}
	.cube-wrap {
		flex-shrink: 0;
		display: flex;
		align-items: center;
		justify-content: center;
	}
	.process-info {
		min-width: 0;
		flex: 1;
	}
	.process-name {
		font-size: 13px;
		font-weight: 700;
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}
	.process-status {
		display: flex;
		align-items: center;
		gap: 6px;
		font-size: 12px;
		margin-top: 3px;
	}
	.status-dot {
		width: 7px;
		height: 7px;
		border-radius: 50%;
		flex-shrink: 0;
	}
	.process-detail {
		font-size: 11px;
		margin-top: 4px;
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}
	.interval-input {
		width: 64px;
		font-size: 12px;
		padding: 3px 6px;
		border-radius: 6px;
	}
	.db-summary {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(210px, 1fr));
		gap: 16px;
	}
	.db-meter {
		display: flex;
		flex-direction: column;
		gap: 8px;
	}
	.meter-track {
		height: 8px;
		border-radius: 999px;
		overflow: hidden;
	}
	.meter-fill {
		height: 100%;
		border-radius: 999px;
		transition: width 0.3s ease;
	}
	.db-table {
		width: 100%;
		border-collapse: collapse;
		font-size: 12px;
		font-variant-numeric: tabular-nums;
	}
	.db-table th,
	.db-table td {
		text-align: left;
		padding: 6px 8px;
	}
</style>
