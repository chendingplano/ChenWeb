<script lang="ts">
	import { onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import { m } from '$lib/paraglide/messages.js';
	import { getLocale } from '$lib/paraglide/runtime';
	import type { WorkspaceApp } from '$lib/services/siteConfigService';
	import {
		fetchDesktopItems,
		fetchDesktopApps,
		fetchDesktopState,
		patchDesktopState,
		createDesktopItem,
		seedDefaultDesktopItems,
		updateDesktopItem,
		deleteDesktopItem,
		type DesktopApp,
		type DesktopAppCategory,
		type DesktopChatState,
		type DesktopItem,
		type DesktopItemConfig,
		type DesktopItemType,
		type DesktopStateData,
		type DesktopWindowRect
	} from '$lib/services/desktopService';
	import MacMenuBar, { type WallpaperOption } from './components/MacMenuBar.svelte';
	import MacDock from './components/MacDock.svelte';
	import CalendarWidget from './components/CalendarWidget.svelte';
	import WeatherWidget from './components/WeatherWidget.svelte';
	import ShortcutItem from './components/ShortcutItem.svelte';
	import AddItemDialog from './components/AddItemDialog.svelte';
	import LauncherDialog from './components/LauncherDialog.svelte';
	import AppsDialog from './components/AppsDialog.svelte';
	import AgentDocsAppWindow from './components/AgentDocsAppWindow.svelte';
	import DocViewerAppWindow from './components/DocViewerAppWindow.svelte';
	import DesktopChat from '$lib/components/page-chat/DesktopChat.svelte';
	import type { ResolvedOpenPage } from '$lib/page-chat/open-page-command';
	import { openedPageWindows } from '$lib/page-chat/opened-page-windows.svelte';
	import OpenedPageWindow from '$lib/page-chat/OpenedPageWindow.svelte';
	import {
		formatControlSummary,
		getAppControls,
		getAppState
	} from '$lib/page-chat/frontend-controller';
	import type { DesktopContext } from '$lib/page-tabs/component-ids';

	interface Props {
		apps: WorkspaceApp[];
	}

	let { apps }: Props = $props();

	const WALLPAPER_STORAGE_KEY = 'semos_desktop_mac_wallpaper';
	const SEEDED_STORAGE_KEY = 'semos_desktop_mac_seeded';
	const DOCK_PIN_STORAGE_KEY = 'semos_desktop_mac_dock_pinned';

	const wallpapers = $derived<WallpaperOption[]>([
		{ id: 'tahoe', label: m.semos_desktop_wallpaper_tahoe() },
		{ id: 'sierra', label: m.semos_desktop_wallpaper_sierra() },
		{ id: 'midnight', label: m.semos_desktop_wallpaper_midnight() }
	]);

	let activeWallpaperId = $state('tahoe');
	let alwaysShowDock = $state(false);
	let items = $state<DesktopItem[]>([]);
	let loading = $state(true);
	let saving = $state(false);
	let errorMessage = $state<string | null>(null);

	// Dialog states
	let addDialogOpen = $state(false);
	let addDialogAnchor = $state<DOMRect | undefined>(undefined);
	let addDialogPreset = $state<DesktopItemType>('weather');
	let editingItem = $state<DesktopItem | null>(null);

	let launcherOpen = $state(false);
	let launcherAnchor = $state<DOMRect | undefined>(undefined);

	let appsDialogOpen = $state(false);
	let appsDialogPinned = $state(false);
	let appsDialogAnchor = $state<DOMRect | undefined>(undefined);
	let appsDialogRect = $state<DesktopWindowRect | undefined>(undefined);
	let appsDialogCategory = $state<string>('all');
	let appsDialogQuery = $state<string>('');
	let desktopApps = $state<DesktopApp[]>([]);
	let desktopAppCategories = $state<DesktopAppCategory[]>([]);
	let appsLoading = $state(false);

	let agentDocsOpen = $state(false);
	let agentDocsAnchor = $state<DOMRect | undefined>(undefined);
	let agentDocsRect = $state<DesktopWindowRect | undefined>(undefined);
	let agentDocsMaximized = $state(false);

	let docViewerOpen = $state(false);
	let docViewerAnchor = $state<DOMRect | undefined>(undefined);
	let docViewerRect = $state<DesktopWindowRect | undefined>(undefined);
	let docViewerMaximized = $state(false);

	const DESKTOP_WINDOW_APP_KEYS = new Set(['doc_viewer']);

	const localizedApps = $derived.by(() => {
		const isZh = getLocale() === 'zh-cn';
		const byKey = new Map(desktopApps.map((a) => [a.app_key, a]));
		return apps.map((app) => {
			const match = byKey.get(app.key);
			if (match) {
				return {
					...app,
					name: (isZh && match.name_zh ? match.name_zh : match.name) || app.name,
					description:
						(isZh && match.description_zh ? match.description_zh : match.description) ||
						app.description
				};
			}
			if (app.key === 'doc_viewer') {
				return { ...app, name: m.doc_viewer_title() };
			}
			return app;
		});
	});

	const openDockAppKeys = $derived(
		new Set<string>(docViewerOpen ? ['doc_viewer'] : [])
	);

	type FloatingWindowKey = string;
	let windowOrder = $state<FloatingWindowKey[]>(['chat_history', 'agent_docs', 'doc_viewer']);

	function bringWindowToFront(key: FloatingWindowKey) {
		if (windowOrder[windowOrder.length - 1] === key) return;
		windowOrder = [...windowOrder.filter((k) => k !== key), key];
	}

	function windowZIndex(key: FloatingWindowKey): number {
		const idx = windowOrder.indexOf(key);
		return 45 + (idx >= 0 ? idx : 0);
	}

	function handleOpenPage(resolved: ResolvedOpenPage) {
		const entry = openedPageWindows.open(resolved);
		const winKey = `open_page:${entry.id}`;
		setActiveDesktopApp('desktop_app', winKey, entry.title);
		bringWindowToFront(winKey);
	}

	function getActivePageFrame(): HTMLIFrameElement | null {
		if (!activeApp.key.startsWith('open_page:')) return null;
		const id = activeApp.key.slice('open_page:'.length);
		return openedPageWindows.getIframe(id);
	}

	let activeApp = $state<DesktopContext['activeApp']>({
		kind: 'desktop',
		key: 'desktop',
		title: 'SemOS Desktop'
	});

	function setActiveDesktopApp(kind: DesktopContext['activeApp']['kind'], key: string, title: string) {
		activeApp = { kind, key, title };
	}

	function widgetTitleFor(item: DesktopItem): string {
		if (item.title?.trim()) return item.title.trim();
		if (item.item_type === 'weather') return 'Weather';
		if (item.item_type === 'calendar') return 'Calendar';
		return 'Shortcut';
	}

	function getDesktopContext(): DesktopContext {
		const openItems: string[] = [];
		if (agentDocsOpen) {
			openItems.push(`Agent Docs (window${activeApp.key === 'agent_docs' ? ', active' : ''})`);
		}
		if (docViewerOpen) {
			openItems.push(`Document Viewer (window${activeApp.key === 'doc_viewer' ? ', active' : ''})`);
		}
		let resolvedActiveApp = activeApp;
		for (const pageWin of openedPageWindows.list) {
			const winKey = `open_page:${pageWin.id}`;
			const isActive = activeApp.key === winKey;
			openItems.push(
				`${pageWin.title} (${pageWin.currentUrl}, window${isActive ? ', active' : ''})`
			);
			if (isActive) {
				resolvedActiveApp = {
					kind: 'desktop_app',
					key: winKey,
					title: `${pageWin.title} (${pageWin.currentUrl})`
				};
			}
		}
		for (const item of items) {
			const title = widgetTitleFor(item);
			const city = item.item_type === 'weather' && item.config?.city ? `, ${item.config.city}` : '';
			const isActive = activeApp.kind === 'widget' && activeApp.key === item.item_type;
			openItems.push(`${title} (${item.item_type}${city}${isActive ? ', active' : ''})`);
		}
		const controls = [
			...getAppControls(activeApp.key),
			...(activeApp.key !== 'desktop' ? getAppControls('desktop') : [])
		].map(formatControlSummary);
		return {
			surface: 'SemOS Desktop',
			activeApp: resolvedActiveApp,
			openItems,
			activeAppState: getAppState(activeApp.key),
			controls
		};
	}

	let launcherRect = $state<DesktopWindowRect | undefined>(undefined);
	let launcherQuery = $state('');

	let desktopStateLoaded = $state(false);
	let chatState = $state<DesktopChatState>({});
	let filterSyncTimer: ReturnType<typeof setTimeout> | undefined;

	function persistStatePatch(patch: Partial<DesktopStateData>) {
		void patchDesktopState(patch, 'mac').catch((err) => {
			errorMessage = err instanceof Error ? err.message : String(err);
		});
	}

	function handlePatchChatState(patch: Partial<DesktopChatState>) {
		chatState = { ...chatState, ...patch };
		persistStatePatch({ chat: chatState });
	}

	function persistAppsDialogState(overrides?: Partial<NonNullable<DesktopStateData['apps_dialog']>>) {
		persistStatePatch({
			apps_dialog: {
				open: appsDialogOpen,
				pinned: appsDialogPinned,
				rect: appsDialogRect,
				category: appsDialogCategory,
				query: appsDialogQuery,
				...overrides
			}
		});
	}

	function persistAgentDocsState(overrides?: Partial<NonNullable<DesktopStateData['agent_docs']>>) {
		persistStatePatch({
			agent_docs: {
				open: agentDocsOpen,
				maximized: agentDocsMaximized,
				rect: agentDocsRect,
				...overrides
			}
		});
	}

	function persistDocViewerState(overrides?: Partial<NonNullable<DesktopStateData['doc_viewer']>>) {
		persistStatePatch({
			doc_viewer: {
				open: docViewerOpen,
				maximized: docViewerMaximized,
				rect: docViewerRect,
				...overrides
			}
		});
	}

	function persistLauncherState(overrides?: Partial<NonNullable<DesktopStateData['launcher']>>) {
		persistStatePatch({
			launcher: {
				open: launcherOpen,
				rect: launcherRect,
				query: launcherQuery,
				...overrides
			}
		});
	}

	// Context menu on empty desktop
	let contextMenu = $state<{ x: number; y: number } | null>(null);

	// Drag state
	let dragging = $state<{
		id: number;
		startPointerX: number;
		startPointerY: number;
		originX: number;
		originY: number;
		moved: boolean;
	} | null>(null);

	let desktopEl = $state<HTMLElement>();

	function nextZIndex(): number {
		let maxZ = 1;
		for (const it of items) {
			if (it.z_index > maxZ) maxZ = it.z_index;
		}
		return maxZ + 1;
	}

	async function loadItems(alreadySeeded = false) {
		loading = true;
		errorMessage = null;
		try {
			const loaded = await fetchDesktopItems('mac');
			if (loaded.length === 0 && !alreadySeeded && !localStorage.getItem(SEEDED_STORAGE_KEY)) {
				const seeded = await seedDefaultDesktopItems('mac');
				localStorage.setItem(SEEDED_STORAGE_KEY, '1');
				persistStatePatch({ seeded: true });
				items = seeded;
			} else {
				if (loaded.length > 0 && !alreadySeeded) {
					localStorage.setItem(SEEDED_STORAGE_KEY, '1');
					persistStatePatch({ seeded: true });
				}
				items = loaded;
			}
		} catch (err) {
			errorMessage = err instanceof Error ? err.message : String(err);
		} finally {
			loading = false;
		}
	}

	async function loadDesktopApps() {
		appsLoading = true;
		try {
			const res = await fetchDesktopApps();
			desktopAppCategories = res.categories;
			desktopApps = res.apps;
		} catch (err) {
			errorMessage = err instanceof Error ? err.message : String(err);
		} finally {
			appsLoading = false;
		}
	}

	function toggleAppsDialog(anchor: DOMRect) {
		if (appsDialogOpen) {
			appsDialogOpen = false;
			persistAppsDialogState({ open: false });
			return;
		}
		appsDialogAnchor = anchor;
		appsDialogOpen = true;
		persistAppsDialogState({ open: true });
		if (desktopApps.length === 0 && !appsLoading) {
			void loadDesktopApps();
		}
	}

	function toggleAppsDialogPin() {
		appsDialogPinned = !appsDialogPinned;
		persistAppsDialogState({ pinned: appsDialogPinned });
	}

	function openDocViewer(anchor: DOMRect) {
		docViewerAnchor = anchor;
		docViewerOpen = true;
		setActiveDesktopApp('desktop_app', 'doc_viewer', 'Document Viewer');
		bringWindowToFront('doc_viewer');
		persistDocViewerState({ open: true });
	}

	function handleLaunchDesktopApp(app: DesktopApp, anchor: DOMRect) {
		if (app.app_key === 'agent_docs') {
			agentDocsAnchor = anchor;
			agentDocsOpen = true;
			setActiveDesktopApp('desktop_app', 'agent_docs', 'Agent Docs');
			bringWindowToFront('agent_docs');
			persistAgentDocsState({ open: true });
			return;
		}
		if (app.app_key === 'doc_viewer') {
			openDocViewer(anchor);
			return;
		}
		if (app.href) {
			window.open(app.href, '_blank', 'noopener,noreferrer');
		}
	}

	function handleLaunchWorkspaceApp(app: WorkspaceApp, anchor: DOMRect) {
		if (app.key === 'doc_viewer') {
			openDocViewer(anchor);
			return;
		}
		if (app.href) {
			window.open(app.href, '_blank', 'noopener,noreferrer');
		}
	}

	onMount(async () => {
		const savedWp = localStorage.getItem(WALLPAPER_STORAGE_KEY);
		if (savedWp === 'tahoe' || savedWp === 'sierra' || savedWp === 'midnight') {
			activeWallpaperId = savedWp;
		}
		alwaysShowDock = localStorage.getItem(DOCK_PIN_STORAGE_KEY) === '1';

		let remoteState: DesktopStateData = {};
		try {
			remoteState = await fetchDesktopState('mac');
		} catch (err) {
			errorMessage = err instanceof Error ? err.message : String(err);
		}

		if (
			remoteState.wallpaper_id === 'tahoe' ||
			remoteState.wallpaper_id === 'sierra' ||
			remoteState.wallpaper_id === 'midnight'
		) {
			activeWallpaperId = remoteState.wallpaper_id;
		}
		if (typeof remoteState.always_show_dock === 'boolean') {
			alwaysShowDock = remoteState.always_show_dock;
		}
		if (remoteState.apps_dialog) {
			if (remoteState.apps_dialog.rect) appsDialogRect = remoteState.apps_dialog.rect;
			if (typeof remoteState.apps_dialog.category === 'string') {
				appsDialogCategory = remoteState.apps_dialog.category;
			}
			if (typeof remoteState.apps_dialog.query === 'string') {
				appsDialogQuery = remoteState.apps_dialog.query;
			}
			if (typeof remoteState.apps_dialog.open === 'boolean') {
				appsDialogOpen = remoteState.apps_dialog.open;
			}
			if (typeof remoteState.apps_dialog.pinned === 'boolean') {
				appsDialogPinned = remoteState.apps_dialog.pinned;
			}
		}
		if (remoteState.agent_docs) {
			if (remoteState.agent_docs.rect) agentDocsRect = remoteState.agent_docs.rect;
			if (typeof remoteState.agent_docs.maximized === 'boolean') {
				agentDocsMaximized = remoteState.agent_docs.maximized;
			}
			if (typeof remoteState.agent_docs.open === 'boolean') {
				agentDocsOpen = remoteState.agent_docs.open;
				if (agentDocsOpen) {
					setActiveDesktopApp('desktop_app', 'agent_docs', 'Agent Docs');
				}
			}
		}
		if (remoteState.doc_viewer) {
			if (remoteState.doc_viewer.rect) docViewerRect = remoteState.doc_viewer.rect;
			if (typeof remoteState.doc_viewer.maximized === 'boolean') {
				docViewerMaximized = remoteState.doc_viewer.maximized;
			}
			if (typeof remoteState.doc_viewer.open === 'boolean') {
				docViewerOpen = remoteState.doc_viewer.open;
				if (docViewerOpen) {
					setActiveDesktopApp('desktop_app', 'doc_viewer', 'Document Viewer');
				}
			}
		}
		if (remoteState.launcher) {
			if (remoteState.launcher.rect) launcherRect = remoteState.launcher.rect;
			if (typeof remoteState.launcher.query === 'string') {
				launcherQuery = remoteState.launcher.query;
			}
			if (typeof remoteState.launcher.open === 'boolean') {
				launcherOpen = remoteState.launcher.open;
			}
		}
		if (remoteState.chat) {
			chatState = remoteState.chat;
		}
		desktopStateLoaded = true;

		void loadItems(Boolean(remoteState.seeded));
		void loadDesktopApps();
	});

	function selectWallpaper(id: string) {
		activeWallpaperId = id;
		localStorage.setItem(WALLPAPER_STORAGE_KEY, id);
		if (id === 'tahoe' || id === 'sierra' || id === 'midnight') {
			persistStatePatch({ wallpaper_id: id });
		}
	}

	function cycleWallpaper() {
		const ids = ['tahoe', 'sierra', 'midnight'];
		const idx = ids.indexOf(activeWallpaperId);
		selectWallpaper(ids[(idx + 1) % ids.length]);
	}

	function toggleAlwaysShowDock() {
		alwaysShowDock = !alwaysShowDock;
		localStorage.setItem(DOCK_PIN_STORAGE_KEY, alwaysShowDock ? '1' : '0');
		persistStatePatch({ always_show_dock: alwaysShowDock });
	}

	$effect(() => {
		const cat = appsDialogCategory;
		const q = appsDialogQuery;
		if (!desktopStateLoaded) return;
		clearTimeout(filterSyncTimer);
		filterSyncTimer = setTimeout(() => {
			persistAppsDialogState({ category: cat, query: q });
		}, 300);
	});

	$effect(() => {
		const max = agentDocsMaximized;
		if (!desktopStateLoaded) return;
		persistAgentDocsState({ maximized: max });
	});

	$effect(() => {
		const max = docViewerMaximized;
		if (!desktopStateLoaded) return;
		persistDocViewerState({ maximized: max });
	});

	$effect(() => {
		const q = launcherQuery;
		if (!desktopStateLoaded) return;
		clearTimeout(filterSyncTimer);
		filterSyncTimer = setTimeout(() => {
			persistLauncherState({ query: q });
		}, 300);
	});

	function openAddDialog(anchor: DOMRect, preset: DesktopItemType = 'weather') {
		editingItem = null;
		addDialogPreset = preset;
		addDialogAnchor = anchor;
		addDialogOpen = true;
		contextMenu = null;
	}

	function openEditDialog(item: DesktopItem, anchor: DOMRect) {
		editingItem = item;
		addDialogPreset = item.item_type;
		addDialogAnchor = anchor;
		addDialogOpen = true;
	}

	function closeAddDialog() {
		addDialogOpen = false;
		editingItem = null;
	}

	function nextPositionFor(itemType: DesktopItemType): { x: number; y: number } {
		if (itemType === 'shortcut') {
			const vw = typeof window !== 'undefined' ? window.innerWidth : 1280;
			const existingShortcuts = items.filter((i) => i.item_type === 'shortcut').length;
			return {
				x: Math.max(24, vw - 128),
				y: 52 + existingShortcuts * 116
			};
		}
		const widgets = items.filter((i) => i.item_type !== 'shortcut').length;
		const col = widgets % 2;
		const row = Math.floor(widgets / 2);
		return {
			x: 24 + col * 212,
			y: 52 + row * 212
		};
	}

	async function handleDialogSubmit(payload: {
		item_type: DesktopItemType;
		title: string;
		config: DesktopItemConfig;
	}) {
		saving = true;
		errorMessage = null;
		try {
			if (editingItem) {
				const updated = await updateDesktopItem(editingItem.id, {
					title: payload.title,
					config: payload.config
				});
				items = items.map((it) => (it.id === updated.id ? updated : it));
			} else {
				const pos = nextPositionFor(payload.item_type);
				const created = await createDesktopItem({
					desktop_style: 'mac',
					item_type: payload.item_type,
					title: payload.title,
					pos_x: pos.x,
					pos_y: pos.y,
					z_index: nextZIndex(),
					config: payload.config
				});
				items = [...items, created];
			}
			closeAddDialog();
		} catch (err) {
			errorMessage = err instanceof Error ? err.message : String(err);
		} finally {
			saving = false;
		}
	}

	async function handleDeleteItem(id: number) {
		const prev = items;
		items = items.filter((it) => it.id !== id);
		try {
			await deleteDesktopItem(id);
		} catch (err) {
			items = prev;
			errorMessage = err instanceof Error ? err.message : String(err);
		}
	}

	async function handleRestoreDefaults() {
		saving = true;
		errorMessage = null;
		try {
			const seeded = await seedDefaultDesktopItems('mac');
			items = [...items, ...seeded];
		} catch (err) {
			errorMessage = err instanceof Error ? err.message : String(err);
		} finally {
			saving = false;
		}
	}

	async function handleArrangeItems() {
		const vw = typeof window !== 'undefined' ? window.innerWidth : 1280;
		let widgetIdx = 0;
		let shortcutIdx = 0;

		const updates: Promise<DesktopItem>[] = [];
		items = items.map((it) => {
			let nextX = it.pos_x;
			let nextY = it.pos_y;
			if (it.item_type === 'shortcut') {
				nextX = Math.max(24, vw - 128);
				nextY = 52 + shortcutIdx * 116;
				shortcutIdx += 1;
			} else {
				const col = widgetIdx % 2;
				const row = Math.floor(widgetIdx / 2);
				nextX = 24 + col * 212;
				nextY = 52 + row * 212;
				widgetIdx += 1;
			}
			updates.push(updateDesktopItem(it.id, { pos_x: nextX, pos_y: nextY }));
			return { ...it, pos_x: nextX, pos_y: nextY };
		});

		try {
			await Promise.all(updates);
		} catch (err) {
			errorMessage = err instanceof Error ? err.message : String(err);
		}
	}

	function startDrag(item: DesktopItem, e: PointerEvent) {
		if (e.button !== 0) return;
		contextMenu = null;
		setActiveDesktopApp('widget', item.item_type, widgetTitleFor(item));
		const z = nextZIndex();
		items = items.map((it) => (it.id === item.id ? { ...it, z_index: z } : it));
		dragging = {
			id: item.id,
			startPointerX: e.clientX,
			startPointerY: e.clientY,
			originX: item.pos_x,
			originY: item.pos_y,
			moved: false
		};
		(e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
	}

	function onDragMove(e: PointerEvent) {
		if (!dragging) return;
		const dx = e.clientX - dragging.startPointerX;
		const dy = e.clientY - dragging.startPointerY;
		if (!dragging.moved && Math.abs(dx) < 3 && Math.abs(dy) < 3) return;
		dragging.moved = true;

		const item = items.find((it) => it.id === dragging?.id);
		if (!item) return;

		const maxX = Math.max(16, window.innerWidth - item.width - 12);
		const maxY = Math.max(40, window.innerHeight - item.height - 20);
		const nextX = Math.min(maxX, Math.max(12, Math.round(dragging.originX + dx)));
		const nextY = Math.min(maxY, Math.max(38, Math.round(dragging.originY + dy)));

		items = items.map((it) => (it.id === item.id ? { ...it, pos_x: nextX, pos_y: nextY } : it));
	}

	async function onDragEnd(e: PointerEvent) {
		if (!dragging) return;
		const finished = dragging;
		dragging = null;
		try {
			(e.currentTarget as HTMLElement).releasePointerCapture(e.pointerId);
		} catch {
			// pointer capture already released
		}
		if (!finished.moved) return;

		const item = items.find((it) => it.id === finished.id);
		if (!item) return;
		try {
			await updateDesktopItem(item.id, {
				pos_x: item.pos_x,
				pos_y: item.pos_y,
				z_index: item.z_index
			});
		} catch (err) {
			errorMessage = err instanceof Error ? err.message : String(err);
		}
	}

	function handleDesktopContextMenu(e: MouseEvent) {
		if (e.target !== desktopEl) return;
		e.preventDefault();
		contextMenu = {
			x: Math.min(e.clientX, window.innerWidth - 210),
			y: Math.min(e.clientY, window.innerHeight - 170)
		};
	}

	function toggleFullscreen() {
		if (!document.fullscreenElement) {
			void document.documentElement.requestFullscreen?.();
		} else {
			void document.exitFullscreen?.();
		}
	}

	function backToWorkspace() {
		void goto('/semos/workspace');
	}
</script>

<div class="select-text relative h-screen w-screen overflow-hidden bg-[#1e4c7a]">
	<!-- Wallpaper layer -->
	{#if activeWallpaperId === 'tahoe'}
		<img
			src="/images/desktop-wallpaper-tahoe.jpg"
			alt=""
			class="pointer-events-none absolute inset-0 h-full w-full object-cover"
		/>
		<div
			class="pointer-events-none absolute inset-0 bg-linear-to-b from-black/10 via-transparent to-black/15"
		></div>
	{:else if activeWallpaperId === 'sierra'}
		<div
			class="pointer-events-none absolute inset-0 bg-linear-to-br from-[#2d4a8a] via-[#6e5d96] to-[#d98a6c]"
		></div>
	{:else}
		<div
			class="pointer-events-none absolute inset-0 bg-linear-to-br from-[#0c1a2e] via-[#123354] to-[#1e5c78]"
		></div>
	{/if}

	<!-- Top macOS-style Menu Bar -->
	<MacMenuBar
		{wallpapers}
		{activeWallpaperId}
		{alwaysShowDock}
		onSelectWallpaper={selectWallpaper}
		onCycleWallpaper={cycleWallpaper}
		onToggleAlwaysShowDock={toggleAlwaysShowDock}
		onOpenAddDialog={openAddDialog}
		onOpenLauncher={(anchor) => {
			launcherAnchor = anchor;
			launcherOpen = true;
			persistLauncherState({ open: true });
		}}
		onRestoreDefaults={handleRestoreDefaults}
		onArrangeItems={handleArrangeItems}
		onToggleFullscreen={toggleFullscreen}
		onBackToWorkspace={backToWorkspace}
	/>

	<!-- Main Desktop Canvas -->
	<!-- svelte-ignore a11y_no_static_element_interactions -->
	<div
		bind:this={desktopEl}
		onclick={(e) => {
			contextMenu = null;
			if (e.target === desktopEl) {
				setActiveDesktopApp('desktop', 'desktop', 'SemOS Desktop');
			}
		}}
		onkeydown={(e) => {
			if (e.key === 'Escape') contextMenu = null;
		}}
		oncontextmenu={handleDesktopContextMenu}
		class="relative h-[calc(100vh-1.75rem)] w-full overflow-hidden"
	>
		{#if errorMessage}
			<div
				class="absolute top-3 right-4 z-40 flex items-center gap-2 rounded-xl border border-red-300/40 bg-red-950/75 px-3.5 py-2 text-xs text-red-100 shadow-lg backdrop-blur-xl"
			>
				<span>{errorMessage}</span>
				<button
					type="button"
					onclick={() => (errorMessage = null)}
					class="rounded px-1.5 py-0.5 text-red-200 hover:bg-white/15"
				>
					{m.semos_desktop_dialog_close()}
				</button>
			</div>
		{/if}

		{#if loading && items.length === 0}
			<div
				class="absolute top-8 left-8 rounded-2xl border border-white/25 bg-white/15 px-4 py-2.5 text-xs text-white/90 backdrop-blur-xl"
			>
				{m.semos_desktop_loading()}
			</div>
		{/if}

		<!-- Persisted Desktop Items -->
		<div class="relative z-0 h-full w-full">
			{#each items as item (item.id)}
				<div
					onpointerdown={(e) => startDrag(item, e)}
					onpointermove={onDragMove}
					onpointerup={onDragEnd}
					style="left: {item.pos_x}px; top: {item.pos_y}px; width: {item.width}px; height: {item.height}px; z-index: {item.z_index};"
					class="absolute cursor-grab touch-none active:cursor-grabbing"
				>
					{#if item.item_type === 'calendar'}
						<CalendarWidget onDelete={() => handleDeleteItem(item.id)} />
					{:else if item.item_type === 'weather'}
						<WeatherWidget
							{item}
							onEdit={(anchor) => openEditDialog(item, anchor)}
							onDelete={() => handleDeleteItem(item.id)}
						/>
					{:else}
						<ShortcutItem {item} onDelete={() => handleDeleteItem(item.id)} />
					{/if}
				</div>
			{/each}
		</div>

		<!-- Right-click desktop context menu -->
		{#if contextMenu}
			<div
				style="left: {contextMenu.x}px; top: {contextMenu.y}px;"
				onclick={(e) => e.stopPropagation()}
					onkeydown={(e) => {
						if (e.key === 'Escape') contextMenu = null;
					}}
				class="fixed z-50 min-w-48 rounded-xl border border-white/25 bg-[#1b2432]/90 p-1.5 text-xs text-white shadow-2xl backdrop-blur-2xl"
			>
				<button
					type="button"
					onclick={(e) => openAddDialog(e.currentTarget.getBoundingClientRect(), 'weather')}
					class="flex w-full rounded-md px-2.5 py-1.5 text-left hover:bg-sky-500/75"
				>
					{m.semos_desktop_add_weather()}
				</button>
				<button
					type="button"
					onclick={(e) => openAddDialog(e.currentTarget.getBoundingClientRect(), 'calendar')}
					class="flex w-full rounded-md px-2.5 py-1.5 text-left hover:bg-sky-500/75"
				>
					{m.semos_desktop_add_calendar()}
				</button>
				<button
					type="button"
					onclick={(e) => openAddDialog(e.currentTarget.getBoundingClientRect(), 'shortcut')}
					class="flex w-full rounded-md px-2.5 py-1.5 text-left hover:bg-sky-500/75"
				>
					{m.semos_desktop_add_shortcut()}
				</button>
				<div class="my-1 border-t border-white/15"></div>
				<button
					type="button"
					onclick={() => {
						contextMenu = null;
						void handleArrangeItems();
					}}
					class="flex w-full rounded-md px-2.5 py-1.5 text-left hover:bg-sky-500/75"
				>
					{m.semos_desktop_arrange_items()}
				</button>
				<button
					type="button"
					onclick={() => {
						contextMenu = null;
						cycleWallpaper();
					}}
					class="flex w-full rounded-md px-2.5 py-1.5 text-left hover:bg-sky-500/75"
				>
					{m.semos_desktop_tool_wallpaper()}
				</button>
			</div>
		{/if}
	</div>

	<!-- Chat Message Composer & Movable Chat History Mini-Window -->
	<DesktopChat
		{alwaysShowDock}
		initialChatState={chatState}
		stateLoaded={desktopStateLoaded}
		onPatchChatState={handlePatchChatState}
		historyZIndex={windowZIndex('chat_history')}
		onFocusHistory={() => bringWindowToFront('chat_history')}
		{getDesktopContext}
		onOpenPage={handleOpenPage}
		{getActivePageFrame}
	/>

	<!-- Auto-show Bottom Task Bar / Dock -->
	<MacDock
		apps={localizedApps}
		alwaysVisible={alwaysShowDock}
		{appsDialogOpen}
		desktopAppKeys={DESKTOP_WINDOW_APP_KEYS}
		openAppKeys={openDockAppKeys}
		onToggleAppsDialog={toggleAppsDialog}
		onLaunchApp={handleLaunchWorkspaceApp}
		onOpenAddDialog={openAddDialog}
		onBackToWorkspace={backToWorkspace}
	/>

	<!-- Applications Grid Movable Dialog (DB-backed kb.desktop_apps) -->
	<AppsDialog
		open={appsDialogOpen}
		pinned={appsDialogPinned}
		anchor={appsDialogAnchor}
		initialRect={appsDialogRect}
		onRectChange={(r) => {
			appsDialogRect = r;
			persistAppsDialogState({ rect: r });
		}}
		onTogglePin={toggleAppsDialogPin}
		bind:selectedCategorySlug={appsDialogCategory}
		bind:query={appsDialogQuery}
		categories={desktopAppCategories}
		apps={desktopApps}
		loading={appsLoading}
		onClose={() => {
			appsDialogOpen = false;
			persistAppsDialogState({ open: false });
		}}
		onRefresh={() => void loadDesktopApps()}
		onLaunchWidget={(widgetType, anchor) => openAddDialog(anchor, widgetType)}
		onLaunchDesktopApp={handleLaunchDesktopApp}
	/>

	<!-- Agent Docs Desktop App Window -->
	<AgentDocsAppWindow
		open={agentDocsOpen}
		active={activeApp.key === 'agent_docs'}
		zIndex={windowZIndex('agent_docs')}
		anchor={agentDocsAnchor}
		initialRect={agentDocsRect}
		onRectChange={(r) => {
			agentDocsRect = r;
			persistAgentDocsState({ rect: r });
		}}
		bind:maximized={agentDocsMaximized}
		onFocus={() => {
			setActiveDesktopApp('desktop_app', 'agent_docs', 'Agent Docs');
			bringWindowToFront('agent_docs');
		}}
		onClose={() => {
			agentDocsOpen = false;
			if (activeApp.key === 'agent_docs') {
				setActiveDesktopApp(
					docViewerOpen ? 'desktop_app' : 'desktop',
					docViewerOpen ? 'doc_viewer' : 'desktop',
					docViewerOpen ? 'Document Viewer' : 'SemOS Desktop'
				);
			}
			persistAgentDocsState({ open: false });
		}}
	/>

	<!-- Document Viewer Desktop App Window -->
	<DocViewerAppWindow
		open={docViewerOpen}
		active={activeApp.key === 'doc_viewer'}
		zIndex={windowZIndex('doc_viewer')}
		anchor={docViewerAnchor}
		initialRect={docViewerRect}
		onRectChange={(r) => {
			docViewerRect = r;
			persistDocViewerState({ rect: r });
		}}
		bind:maximized={docViewerMaximized}
		onFocus={() => {
			setActiveDesktopApp('desktop_app', 'doc_viewer', 'Document Viewer');
			bringWindowToFront('doc_viewer');
		}}
		onClose={() => {
			docViewerOpen = false;
			if (activeApp.key === 'doc_viewer') {
				setActiveDesktopApp(
					agentDocsOpen ? 'desktop_app' : 'desktop',
					agentDocsOpen ? 'agent_docs' : 'desktop',
					agentDocsOpen ? 'Agent Docs' : 'SemOS Desktop'
				);
			}
			persistDocViewerState({ open: false });
		}}
	/>

	<!-- Opened Page Desktop Windows (/open-page) -->
	{#each openedPageWindows.list as pageWin (pageWin.id)}
		{@const winKey = `open_page:${pageWin.id}`}
		<OpenedPageWindow
			entry={pageWin}
			active={activeApp.key === winKey}
			zIndex={windowZIndex(winKey)}
			onFocus={() => {
				openedPageWindows.front(pageWin.id);
				setActiveDesktopApp('desktop_app', winKey, pageWin.title);
				bringWindowToFront(winKey);
			}}
			onClose={() => {
				openedPageWindows.close(pageWin.id);
				windowOrder = windowOrder.filter((k) => k !== winKey);
				if (activeApp.key === winKey) {
					const topRemaining = openedPageWindows.topWindow();
					if (topRemaining) {
						setActiveDesktopApp('desktop_app', `open_page:${topRemaining.id}`, topRemaining.title);
					} else if (docViewerOpen) {
						setActiveDesktopApp('desktop_app', 'doc_viewer', 'Document Viewer');
					} else if (agentDocsOpen) {
						setActiveDesktopApp('desktop_app', 'agent_docs', 'Agent Docs');
					} else {
						setActiveDesktopApp('desktop', 'desktop', 'SemOS Desktop');
					}
				}
			}}
		/>
	{/each}

	<!-- Add / Edit Desktop Item Movable Dialog -->
	<AddItemDialog
		open={addDialogOpen}
		anchor={addDialogAnchor}
		initialType={addDialogPreset}
		{editingItem}
		apps={localizedApps}
		busy={saving}
		onClose={closeAddDialog}
		onSubmit={handleDialogSubmit}
	/>

	<!-- Spotlight / App Launcher Movable Dialog -->
	<LauncherDialog
		open={launcherOpen}
		anchor={launcherAnchor}
		initialRect={launcherRect}
		onRectChange={(r) => {
			launcherRect = r;
			persistLauncherState({ rect: r });
		}}
		bind:query={launcherQuery}
		apps={localizedApps}
		desktopAppKeys={DESKTOP_WINDOW_APP_KEYS}
		onLaunchApp={handleLaunchWorkspaceApp}
		onClose={() => {
			launcherOpen = false;
			persistLauncherState({ open: false });
		}}
	/>
</div>
