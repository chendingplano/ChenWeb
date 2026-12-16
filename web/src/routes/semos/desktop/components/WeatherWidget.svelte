<script lang="ts">
	import { m } from '$lib/paraglide/messages.js';
	import {
		fetchDesktopWeather,
		type DesktopItem,
		type WeatherSnapshot
	} from '$lib/services/desktopService';
	import {
		Sun,
		CloudSun,
		Cloud,
		CloudRain,
		CloudSnow,
		CloudLightning,
		CloudFog,
		Settings,
		X
	} from '@lucide/svelte';

	interface Props {
		item: DesktopItem;
		onEdit?: (anchor: DOMRect) => void;
		onDelete?: () => void;
	}

	let { item, onEdit, onDelete }: Props = $props();

	const city = $derived(
		typeof item.config?.city === 'string' && item.config.city.trim()
			? item.config.city.trim()
			: 'Chicago'
	);
	const unit = $derived<'F' | 'C'>(item.config?.unit === 'C' ? 'C' : 'F');

	let weather = $state<WeatherSnapshot | null>(null);
	let loading = $state(true);

	$effect(() => {
		const targetCity = city;
		const targetUnit = unit;
		let cancelled = false;
		loading = true;
		fetchDesktopWeather(targetCity, targetUnit)
			.then((snap) => {
				if (!cancelled) {
					weather = snap;
					loading = false;
				}
			})
			.catch(() => {
				if (!cancelled) {
					weather = {
						city: targetCity,
						temperature: targetUnit === 'C' ? -6 : 20,
						high: targetUnit === 'C' ? 0 : 32,
						low: targetUnit === 'C' ? -7 : 20,
						unit: targetUnit,
						condition: 'Mostly Cloudy',
						weather_code: 3,
						source: 'fallback'
					};
					loading = false;
				}
			});
		return () => {
			cancelled = true;
		};
	});

	function conditionLabel(code: number): string {
		if (code === 0) return m.semos_desktop_weather_clear();
		if (code === 1) return m.semos_desktop_weather_mainly_clear();
		if (code === 2) return m.semos_desktop_weather_partly_cloudy();
		if (code === 3) return m.semos_desktop_weather_mostly_cloudy();
		if (code === 45 || code === 48) return m.semos_desktop_weather_foggy();
		if (code >= 51 && code <= 57) return m.semos_desktop_weather_drizzle();
		if ((code >= 61 && code <= 67) || (code >= 80 && code <= 82)) return m.semos_desktop_weather_rain();
		if ((code >= 71 && code <= 77) || (code >= 85 && code <= 86)) return m.semos_desktop_weather_snow();
		if (code >= 95) return m.semos_desktop_weather_thunderstorm();
		return m.semos_desktop_weather_mostly_cloudy();
	}

	const code = $derived(weather?.weather_code ?? 3);
</script>

<div
	class="group relative flex h-full w-full flex-col justify-between rounded-[22px] border border-white/28 bg-white/16 p-4 text-white shadow-[0_12px_32px_rgba(0,0,0,0.22)] backdrop-blur-xl transition-colors duration-200 hover:bg-white/20"
>
	{#if onDelete}
		<button
			type="button"
			onclick={(e) => {
				e.stopPropagation();
				onDelete?.();
			}}
			onpointerdown={(e) => e.stopPropagation()}
			title={m.semos_desktop_remove_item()}
			aria-label={m.semos_desktop_remove_item()}
			class="select-none absolute -top-2 -right-2 flex h-5 w-5 items-center justify-center rounded-full border border-white/40 bg-black/55 text-white opacity-0 shadow-sm transition-opacity duration-150 group-hover:opacity-100 hover:bg-red-500/85"
		>
			<X class="h-3 w-3" />
		</button>
	{/if}

	<div>
		<div class="flex items-start justify-between gap-2">
			<span class="truncate text-sm font-semibold tracking-tight text-white drop-shadow-xs">
				{weather?.city ?? city}
			</span>
			{#if onEdit}
				<button
					type="button"
					onclick={(e) => {
						e.stopPropagation();
						onEdit?.(e.currentTarget.getBoundingClientRect());
					}}
					onpointerdown={(e) => e.stopPropagation()}
					title={m.semos_desktop_edit_item()}
					aria-label={m.semos_desktop_edit_item()}
					class="select-none rounded-full p-1 text-white/75 opacity-0 transition-opacity duration-150 group-hover:opacity-100 hover:bg-white/20 hover:text-white"
				>
					<Settings class="h-3.5 w-3.5" />
				</button>
			{/if}
		</div>

		<div class="mt-0.5 text-[42px] leading-none font-light tracking-tight tabular-nums drop-shadow-xs">
			{#if loading && !weather}
				--°
			{:else}
				{weather?.temperature ?? 20}°
			{/if}
		</div>
	</div>

	<div class="space-y-0.5">
		<div class="text-white/95">
			{#if code === 0}
				<Sun class="h-4 w-4 text-amber-200" />
			{:else if code === 1 || code === 2}
				<CloudSun class="h-4 w-4 text-amber-100" />
			{:else if code === 45 || code === 48}
				<CloudFog class="h-4 w-4 text-white/85" />
			{:else if (code >= 51 && code <= 67) || (code >= 80 && code <= 82)}
				<CloudRain class="h-4 w-4 text-sky-200" />
			{:else if (code >= 71 && code <= 77) || (code >= 85 && code <= 86)}
				<CloudSnow class="h-4 w-4 text-white" />
			{:else if code >= 95}
				<CloudLightning class="h-4 w-4 text-amber-200" />
			{:else}
				<Cloud class="h-4 w-4 text-white/90" />
			{/if}
		</div>
		<div class="truncate text-xs font-medium text-white/95">
			{conditionLabel(code)}
		</div>
		<div class="text-[11px] font-medium tabular-nums text-white/85">
			{m.semos_desktop_weather_hl({
				high: String(weather?.high ?? 32),
				low: String(weather?.low ?? 20)
			})}
		</div>
	</div>
</div>
