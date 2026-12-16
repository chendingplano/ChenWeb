// Client API service for SemOS Desktop items persisted in kb.desktop_items
// and live weather snapshots.

export type DesktopStyle = 'mac';
export type DesktopItemType = 'weather' | 'calendar' | 'shortcut';

export interface DesktopItemConfig {
	city?: string;
	unit?: 'F' | 'C';
	href?: string;
	icon?: string;
	color?: string;
	[key: string]: unknown;
}

export interface DesktopItem {
	id: number;
	owner_id: string;
	desktop_style: DesktopStyle;
	item_type: DesktopItemType;
	title: string;
	pos_x: number;
	pos_y: number;
	width: number;
	height: number;
	z_index: number;
	pinned: boolean;
	config: DesktopItemConfig;
	created_at: string;
	updated_at: string;
}

export interface CreateDesktopItemInput {
	desktop_style?: DesktopStyle;
	item_type: DesktopItemType;
	title?: string;
	pos_x?: number;
	pos_y?: number;
	width?: number;
	height?: number;
	z_index?: number;
	pinned?: boolean;
	config?: DesktopItemConfig;
}

export interface UpdateDesktopItemInput {
	title?: string;
	pos_x?: number;
	pos_y?: number;
	width?: number;
	height?: number;
	z_index?: number;
	pinned?: boolean;
	config?: DesktopItemConfig;
}

export interface WeatherSnapshot {
	city: string;
	temperature: number;
	high: number;
	low: number;
	unit: 'F' | 'C';
	condition: string;
	weather_code: number;
	source: string;
}

export interface DesktopAppCategory {
	id: number;
	slug: string;
	name: string;
	name_zh: string;
	sort_order: number;
	created_at: string;
	updated_at: string;
}

export type DesktopAppType = 'link' | 'widget' | 'desktop_app';

export interface DesktopApp {
	id: number;
	app_key: string;
	name: string;
	name_zh: string;
	description: string;
	description_zh: string;
	desktop_app_category_id: number | null;
	category_slug: string;
	category_name: string;
	category_name_zh: string;
	app_type: DesktopAppType;
	href: string;
	widget_type: '' | DesktopItemType;
	icon: string;
	color_gradient: string;
	is_featured: boolean;
	sort_order: number;
	enabled: boolean;
	config: Record<string, unknown>;
	created_at: string;
	updated_at: string;
}

export interface DesktopAppsResponse {
	categories: DesktopAppCategory[];
	apps: DesktopApp[];
}

async function requestJSON<T>(url: string, init?: RequestInit): Promise<T> {
	const res = await fetch(url, {
		credentials: 'same-origin',
		headers: {
			'Content-Type': 'application/json',
			...(init?.headers ?? {})
		},
		...init
	});
	if (!res.ok) {
		let msg = `Desktop request failed (${res.status}) (MID-20261216-77)`;
		try {
			const data = (await res.json()) as { error?: string };
			if (data?.error) msg = data.error;
		} catch {
			// keep fallback message
		}
		throw new Error(msg);
	}
	return (await res.json()) as T;
}

export async function fetchDesktopItems(style: DesktopStyle = 'mac'): Promise<DesktopItem[]> {
	const data = await requestJSON<{ items: DesktopItem[] }>(
		`/api/v1/desktop/items?style=${encodeURIComponent(style)}`
	);
	return data.items ?? [];
}

export async function createDesktopItem(input: CreateDesktopItemInput): Promise<DesktopItem> {
	const data = await requestJSON<{ item: DesktopItem }>('/api/v1/desktop/items', {
		method: 'POST',
		body: JSON.stringify(input)
	});
	return data.item;
}

export async function seedDefaultDesktopItems(style: DesktopStyle = 'mac'): Promise<DesktopItem[]> {
	const data = await requestJSON<{ items: DesktopItem[] }>(
		`/api/v1/desktop/items/defaults?style=${encodeURIComponent(style)}`,
		{ method: 'POST' }
	);
	return data.items ?? [];
}

export async function updateDesktopItem(
	id: number,
	patch: UpdateDesktopItemInput
): Promise<DesktopItem> {
	const data = await requestJSON<{ item: DesktopItem }>(`/api/v1/desktop/items/${id}`, {
		method: 'PATCH',
		body: JSON.stringify(patch)
	});
	return data.item;
}

export async function deleteDesktopItem(id: number): Promise<void> {
	await requestJSON<{ deleted: boolean }>(`/api/v1/desktop/items/${id}`, {
		method: 'DELETE'
	});
}

export async function fetchDesktopWeather(
	city: string,
	unit: 'F' | 'C' = 'F'
): Promise<WeatherSnapshot> {
	const params = new URLSearchParams({ city, unit });
	return requestJSON<WeatherSnapshot>(`/api/v1/desktop/weather?${params.toString()}`);
}

export async function fetchDesktopApps(): Promise<DesktopAppsResponse> {
	const data = await requestJSON<DesktopAppsResponse>('/api/v1/desktop/apps');
	return {
		categories: data.categories ?? [],
		apps: data.apps ?? []
	};
}
