<script lang="ts" module>
	import type { Loc } from './explorer-api';

	/** What the Explorer remembers per browser tab. */
	export type ExplorerSaved = {
		view: 'top' | 'folder' | 'trash' | 'devices';
		loc?: Loc;
		entry?: { root: number; path: string; name: string } | null;
		previewHeight?: number;
	};

	/** The drag type of Explorer items dropped on the message box: a JSON list of assistant paths. */
	export const EXPLORER_DRAG_TYPE = 'application/x-semos-files';
</script>

<script lang="ts">
	// The Explorer tab of the Chat page's control panel (openspec chat-file-explorer): browse Cloud
	// Files, Shared Files and the Trash; preview, open, edit, rename, delete, upload, share; select
	// items and attach them to the message as docN lines.
	import { onMount, untrack } from 'svelte';
	import { m } from '$lib/paraglide/messages.js';
	import * as DropdownMenu from '$lib/components/ui/dropdown-menu/index.js';
	import ArrowLeftIcon from '@lucide/svelte/icons/arrow-left';
	import ArrowUpIcon from '@lucide/svelte/icons/arrow-up';
	import RefreshCwIcon from '@lucide/svelte/icons/refresh-cw';
	import FolderIcon from '@lucide/svelte/icons/folder';
	import FileIcon from '@lucide/svelte/icons/file';
	import CloudIcon from '@lucide/svelte/icons/cloud';
	import UsersIcon from '@lucide/svelte/icons/users';
	import Trash2Icon from '@lucide/svelte/icons/trash-2';
	import PencilIcon from '@lucide/svelte/icons/pencil';
	import CloudOffIcon from '@lucide/svelte/icons/cloud-off';
	import EllipsisIcon from '@lucide/svelte/icons/ellipsis';
	import PaperclipIcon from '@lucide/svelte/icons/paperclip';
	import XIcon from '@lucide/svelte/icons/x';
	import BriefcaseIcon from '@lucide/svelte/icons/briefcase';
	import PlusIcon from '@lucide/svelte/icons/plus';
	import LockIcon from '@lucide/svelte/icons/lock';
	import LaptopIcon from '@lucide/svelte/icons/laptop';
	import BookOpenIcon from '@lucide/svelte/icons/book-open';
	import FileTextIcon from '@lucide/svelte/icons/file-text';
	import {
		filesApi,
		rawUrl,
		trashUrl,
		FileApiError,
		joinPath,
		locKey,
		parentPath,
		type Device,
		type Entry,
		type Item,
		type Listing,
		type SharedFolder,
		type Top,
		type TrashItem,
		type Workspace,
		type WorkspaceList
	} from './explorer-api';
	import { fileErrorText } from './explorer-messages';
	import ExplorerAsk from './explorer-ask.svelte';
	import FilePreview from './file-preview.svelte';
	import FileWindow from './file-window.svelte';
	import ShareDialog from './share-dialog.svelte';
	import VersionsDialog from './versions-dialog.svelte';
	import HistoryDialog from './history-dialog.svelte';
	import DriverDownloadsDialog from './driver-downloads-dialog.svelte';
	import TrashPreview from './trash-preview.svelte';

	let {
		darkMode = false,
		saved = null,
		reloadSignal = 0,
		onsave,
		onattach
	}: {
		darkMode?: boolean;
		saved?: ExplorerSaved | null;
		/** Changes when an assistant turn ends; the open folder is listed again. */
		reloadSignal?: number;
		onsave?: (state: ExplorerSaved) => void;
		onattach: (paths: string[]) => void;
	} = $props();

	type Place = { view: ExplorerSaved['view']; loc: Loc; entry: ExplorerSaved['entry'] };
	type Selected = { key: string; path: string; label: string };
	type SortKey = 'name' | 'size' | 'modified';

	let top = $state<Top | null>(null);
	let workspaceList = $state<WorkspaceList | null>(null);
	let place = $state<Place>({ view: 'top', loc: { space: 'cloud', root: 0, path: '' }, entry: null });
	let history = $state<Place[]>([]);
	let listing = $state<Listing | null>(null);
	let trash = $state<TrashItem[]>([]);
	let error = $state('');
	let notice = $state('');
	let filter = $state('');
	let sortKey = $state<SortKey>('name');
	let sortAsc = $state(true);
	let selection = $state<Selected[]>([]);
	let focusIndex = $state(-1);
	let rangeStart = -1;
	let preview = $state<{ loc: Loc; item: Item } | null>(null);
	let previewHeight = $state(260);
	let windowOpen = $state<{ loc: Loc; item: Item; anchor?: DOMRect } | null>(null);
	let fileWindow = $state<FileWindow | undefined>();
	let share = $state<{ loc: Loc; name: string; isFolder: boolean; anchor?: DOMRect } | null>(null);
	let versions = $state<{ loc: Loc; name: string; canEdit: boolean; anchor?: DOMRect } | null>(null);
	let historyOf = $state<{ loc: Loc; name: string; anchor?: DOMRect } | null>(null);
	let downloadsAnchor = $state<DOMRect | null>(null);
	let trashPreview = $state<TrashItem | null>(null);
	let devices = $state<Device[]>([]);
	/** The shared folders' sync choices, by `root:path`; empty when sync is off on the server. */
	let sharedSync = $state<Record<string, SharedFolder>>({});
	let ask = $state<ExplorerAsk | undefined>();
	let uploadInput = $state<HTMLInputElement | undefined>();
	let listEl = $state<HTMLDivElement | undefined>();
	let dragOver = $state(false);

	const draftSeconds = $derived(top?.settings.draft_seconds ?? 2);

	const shown = $derived.by(() => {
		const items = (listing?.items ?? []).filter((it) => !filter || it.name.toLowerCase().includes(filter.toLowerCase()));
		const dir = sortAsc ? 1 : -1;
		return [...items].sort((a, b) => {
			if (a.is_folder !== b.is_folder) return a.is_folder ? -1 : 1;
			if (sortKey === 'size' && a.size !== b.size) return (a.size - b.size) * dir;
			if (sortKey === 'modified' && a.modified !== b.modified) return (a.modified < b.modified ? -1 : 1) * dir;
			return a.name.localeCompare(b.name, undefined, { sensitivity: 'base' }) * dir;
		});
	});

	const crumbs = $derived.by(() => {
		const out: { label: string; target: Place | null }[] = [{ label: m.fexp_top(), target: null }];
		if (place.view === 'trash') {
			out.push({ label: m.fexp_trash(), target: place });
			return out;
		}
		if (place.view === 'devices') {
			out.push({ label: m.fexp_cloud_files(), target: { view: 'folder', loc: { space: 'cloud', root: 0, path: '' }, entry: null } });
			out.push({ label: m.fexp_devices(), target: place });
			return out;
		}
		if (place.view !== 'folder') return out;
		const { loc, entry } = place;
		let start = '';
		if (loc.space === 'cloud') {
			out.push({ label: m.fexp_cloud_files(), target: { view: 'folder', loc: { ...loc, path: '' }, entry: null } });
		} else if (loc.space === 'research' && entry) {
			out.push({ label: m.fexp_research(), target: null });
			out.push({ label: entry.name, target: { view: 'folder', loc: { ...loc, path: entry.path }, entry } });
			start = entry.path;
		} else if (entry) {
			out.push({ label: entry.name, target: { view: 'folder', loc: { ...loc, path: entry.path }, entry } });
			start = entry.path;
		}
		const rest = loc.path.slice(start.length).replace(/^\//, '');
		let acc = start;
		for (const part of rest ? rest.split('/') : []) {
			acc = joinPath(acc, part);
			out.push({ label: part, target: { view: 'folder', loc: { ...loc, path: acc }, entry } });
		}
		return out;
	});

	function persist() {
		onsave?.({ view: place.view, loc: place.loc, entry: place.entry, previewHeight });
	}

	async function loadTop() {
		try {
			top = await filesApi.top();
			error = '';
		} catch (e) {
			top = null;
			error = fileErrorText(e);
			return;
		}
		workspaceList = await filesApi.workspaces().catch(() => null);
		if (top.settings.sync) {
			const list = await filesApi.sharedFolders().catch(() => [] as SharedFolder[]);
			sharedSync = Object.fromEntries(list.map((f) => [`${f.root_id}:${f.path}`, f]));
		} else {
			sharedSync = {};
		}
	}

	async function toggleSync(f: SharedFolder) {
		try {
			const next = await filesApi.setSharedFolder(f.root_id, f.path, !f.sync);
			sharedSync = { ...sharedSync, [`${f.root_id}:${f.path}`]: next };
		} catch (e) {
			notice = fileErrorText(e);
		}
	}

	async function removeDevice(d: Device, event: Event) {
		const anchor = anchorOf(event);
		if (!(await ask?.confirm(anchor, m.fexp_remove_device(), m.fexp_remove_device_question({ name: d.name }), m.fexp_remove_device()))) return;
		try {
			await filesApi.removeDevice(d.id);
			await refresh();
		} catch (e) {
			notice = fileErrorText(e);
		}
	}

	function openWorkspace(ws: Workspace) {
		void go({ view: 'folder', loc: { space: 'workspace', root: ws.id, path: '' }, entry: { root: ws.id, path: '', name: ws.name } });
	}

	async function newWorkspace(event: Event) {
		const name = await ask?.prompt(anchorOf(event), m.fexp_new_workspace(), '', m.fexp_create());
		if (!name) return;
		try {
			await filesApi.createWorkspace(name);
			await loadTop();
		} catch (e) {
			notice = fileErrorText(e);
		}
	}

	async function renameWorkspace(ws: Workspace) {
		const anchor = listEl?.getBoundingClientRect();
		const name = await ask?.prompt(anchor, m.fexp_rename_title({ name: ws.name }), ws.name, m.fexp_rename());
		if (!name || name === ws.name) return;
		try {
			await filesApi.renameWorkspace(ws.id, name);
			await loadTop();
		} catch (e) {
			notice = fileErrorText(e);
		}
	}

	async function deleteWorkspace(ws: Workspace) {
		const anchor = listEl?.getBoundingClientRect();
		if (!(await ask?.confirm(anchor, m.fexp_delete(), m.fexp_delete_workspace_question({ name: ws.name }), m.fexp_delete()))) return;
		try {
			await filesApi.deleteWorkspace(ws.id);
			await loadTop();
		} catch (e) {
			notice = fileErrorText(e);
		}
	}

	async function refresh() {
		notice = '';
		if (place.view === 'top') return loadTop();
		if (place.view === 'devices') {
			try {
				devices = await filesApi.devices();
				error = '';
			} catch (e) {
				error = fileErrorText(e);
			}
			return;
		}
		if (place.view === 'trash') {
			try {
				trash = (await filesApi.trash()).items;
				if (trashPreview && !trash.some((t) => t.id === trashPreview?.id)) trashPreview = null;
				error = '';
			} catch (e) {
				error = fileErrorText(e);
			}
			return;
		}
		try {
			listing = await filesApi.list(place.loc);
			error = '';
			if (focusIndex >= shown.length) focusIndex = shown.length - 1;
		} catch (e) {
			listing = null;
			error = fileErrorText(e);
		}
	}

	async function go(next: Place, remember = true) {
		if (remember) history = [...history, place];
		place = next;
		listing = null;
		trashPreview = null;
		filter = '';
		focusIndex = -1;
		rangeStart = -1;
		await refresh();
		persist();
	}

	function back() {
		const prev = history.at(-1);
		if (!prev) return;
		history = history.slice(0, -1);
		void go(prev, false);
	}

	function up() {
		if (place.view === 'devices') return void go({ view: 'folder', loc: { space: 'cloud', root: 0, path: '' }, entry: null });
		if (place.view !== 'folder') return void go({ ...place, view: 'top' });
		const { loc, entry } = place;
		if ((loc.space === 'cloud' && loc.path === '') || (loc.space !== 'cloud' && entry && loc.path === entry.path)) {
			return void go({ ...place, view: 'top' });
		}
		void go({ view: 'folder', loc: { ...loc, path: parentPath(loc.path) }, entry });
	}

	function openEntry(e: Entry) {
		const loc: Loc = { space: 'shared', root: e.root_id, path: e.path };
		const entry = { root: e.root_id, path: e.path, name: e.name };
		void go({ view: 'folder', loc, entry });
	}

	function openResearch(folder: 'agent_docs' | 'dev-plans', name: string) {
		const loc: Loc = { space: 'research', root: 0, path: folder };
		const entry = { root: 0, path: folder, name };
		void go({ view: 'folder', loc, entry });
	}

	function itemLoc(item: Item): Loc {
		return { ...place.loc, path: item.path };
	}

	function anchorOf(event?: Event): DOMRect | undefined {
		return (event?.currentTarget as HTMLElement | undefined)?.getBoundingClientRect();
	}

	// --- selection -------------------------------------------------------------------------------

	function selectedEntry(item: Item): Selected {
		return { key: locKey(itemLoc(item)), path: item.assistant_path, label: item.name };
	}

	function isSelected(item: Item): boolean {
		const key = locKey(itemLoc(item));
		return selection.some((s) => s.key === key);
	}

	function click(item: Item, index: number, event: MouseEvent) {
		focusIndex = index;
		if (event.metaKey || event.ctrlKey) {
			const entry = selectedEntry(item);
			selection = isSelected(item) ? selection.filter((s) => s.key !== entry.key) : [...selection, entry];
			rangeStart = index;
		} else if (event.shiftKey && rangeStart >= 0) {
			const [from, to] = [Math.min(rangeStart, index), Math.max(rangeStart, index)];
			const keys = new Set(selection.map((s) => s.key));
			const added = shown.slice(from, to + 1).map(selectedEntry).filter((s) => !keys.has(s.key));
			selection = [...selection, ...added];
		} else {
			const here = new Set(shown.map((it) => locKey(itemLoc(it))));
			selection = [...selection.filter((s) => !here.has(s.key)), selectedEntry(item)];
			rangeStart = index;
		}
		if (!item.is_folder) preview = { loc: itemLoc(item), item };
	}

	function open(item: Item, event?: Event) {
		if (item.is_folder) {
			void go({ view: 'folder', loc: itemLoc(item), entry: place.entry });
		} else {
			void openWindow(itemLoc(item), item, anchorOf(event));
		}
	}

	function attach() {
		if (!selection.length) return;
		onattach(selection.map((s) => s.path));
		selection = [];
	}

	function dragStart(item: Item, event: DragEvent) {
		const paths = isSelected(item) ? selection.map((s) => s.path) : [item.assistant_path];
		event.dataTransfer?.setData(EXPLORER_DRAG_TYPE, JSON.stringify(paths));
		event.dataTransfer?.setData('text/plain', paths.join('\n'));
	}

	function keydown(event: KeyboardEvent) {
		if (place.view !== 'folder' || !shown.length) return;
		if (event.target instanceof HTMLInputElement) return;
		const move = (to: number) => {
			event.preventDefault();
			focusIndex = Math.max(0, Math.min(shown.length - 1, to));
			const item = shown[focusIndex];
			const here = new Set(shown.map((it) => locKey(itemLoc(it))));
			selection = [...selection.filter((s) => !here.has(s.key)), selectedEntry(item)];
			rangeStart = focusIndex;
			if (!item.is_folder) preview = { loc: itemLoc(item), item };
		};
		const item = shown[focusIndex];
		if (event.key === 'ArrowDown') move(focusIndex + 1);
		else if (event.key === 'ArrowUp') move(focusIndex - 1);
		else if (event.key === 'Enter' && item) {
			event.preventDefault();
			open(item);
		} else if ((event.key === 'Delete' || event.key === 'Backspace') && item?.can_edit) {
			event.preventDefault();
			void remove(item);
		} else if (event.key === ' ' && item && !item.is_folder) {
			event.preventDefault();
			preview = { loc: itemLoc(item), item };
		}
	}

	// --- actions ---------------------------------------------------------------------------------

	async function openWindow(loc: Loc, item: Item, anchor?: DOMRect) {
		if (windowOpen && fileWindow && !(await fileWindow.requestClose())) return;
		windowOpen = { loc, item, anchor };
	}

	async function makeNew(kind: 'folder' | 'file', event: Event) {
		const title = kind === 'folder' ? m.fexp_new_folder() : m.fexp_new_file();
		const name = await ask?.prompt(anchorOf(event), title, '', m.fexp_create());
		if (!name) return;
		try {
			const made = kind === 'folder' ? await filesApi.makeFolder(place.loc, name) : await filesApi.makeFile(place.loc, name);
			await refresh();
			if (kind === 'file') void openWindow({ ...place.loc, path: made.path }, made);
		} catch (e) {
			notice = fileErrorText(e);
		}
	}

	async function rename(item: Item, event?: Event) {
		const anchor = anchorOf(event) ?? listEl?.getBoundingClientRect();
		const name = await ask?.prompt(anchor, m.fexp_rename_title({ name: item.name }), item.name, m.fexp_rename());
		if (!name || name === item.name) return;
		const ext = (n: string) => (n.includes('.') ? n.slice(n.lastIndexOf('.')).toLowerCase() : '');
		if (!item.is_folder && ext(name) !== ext(item.name)) {
			if (!(await ask?.confirm(anchor, m.fexp_rename_title({ name: item.name }), m.fexp_extension_warning(), m.fexp_rename()))) return;
		}
		try {
			const renamed = await filesApi.rename(itemLoc(item), name);
			const oldKey = locKey(itemLoc(item));
			selection = selection.filter((s) => s.key !== oldKey);
			if (preview && locKey(preview.loc) === oldKey) preview = { loc: { ...place.loc, path: renamed.path }, item: { ...item, ...renamed } };
			await refresh();
		} catch (e) {
			notice = fileErrorText(e);
		}
	}

	async function remove(item: Item, event?: Event) {
		const anchor = anchorOf(event) ?? listEl?.getBoundingClientRect();
		let message = m.fexp_delete_file_question({ name: item.name });
		if (item.is_folder) {
			const count = await filesApi.count(itemLoc(item)).catch(() => ({ files: 0 }));
			message = m.fexp_delete_folder_question({ name: item.name, count: String(count.files) });
		}
		if (!(await ask?.confirm(anchor, m.fexp_delete(), message, m.fexp_delete()))) return;
		try {
			await filesApi.remove(itemLoc(item));
			const key = locKey(itemLoc(item));
			selection = selection.filter((s) => s.key !== key);
			if (preview && locKey(preview.loc) === key) preview = null;
			await refresh();
		} catch (e) {
			notice = fileErrorText(e);
		}
	}

	async function uploadFiles(files: FileList | File[]) {
		const anchor = listEl?.getBoundingClientRect();
		for (const file of Array.from(files)) {
			notice = `${m.fexp_uploading({ name: file.name })} (MID-20261130-51)`;
			try {
				await filesApi.upload(place.loc, file);
			} catch (e) {
				if (e instanceof FileApiError && e.code === 'upload_exists') {
					const replace = await ask?.confirm(anchor, m.fexp_upload(), m.fexp_replace_question({ name: file.name }), m.fexp_replace());
					if (replace) {
						try {
							await filesApi.upload(place.loc, file, true);
						} catch (e2) {
							notice = fileErrorText(e2);
							continue;
						}
					}
				} else {
					notice = fileErrorText(e);
					continue;
				}
			}
			notice = '';
		}
		await refresh();
	}

	function drop(event: DragEvent) {
		dragOver = false;
		if (!event.dataTransfer?.files.length || !listing?.can_edit) return;
		event.preventDefault();
		void uploadFiles(event.dataTransfer.files);
	}

	async function restore(item: TrashItem) {
		try {
			await filesApi.restore(item.id);
			await refresh();
		} catch (e) {
			notice = fileErrorText(e);
		}
	}

	// --- locks (shared files only) ------------------------------------------------------------------

	/** Asks how long to lock for, in minutes; null when cancelled or not a whole number. */
	async function askMinutes(item: Item, anchor: DOMRect | undefined, action: string): Promise<number | null> {
		const initial = String(top?.settings.lock_default_minutes ?? 60);
		const max = String(top?.settings.lock_max_hours ?? '');
		const answer = await ask?.prompt(anchor, m.fexp_lock_minutes_title({ action, name: item.name, max }), initial, action);
		if (answer == null) return null;
		const minutes = Number(answer.trim());
		if (!Number.isInteger(minutes) || minutes <= 0) {
			notice = `${m.fexp_lock_minutes_invalid()} (MID-20261207-01)`;
			return null;
		}
		return minutes;
	}

	async function lockItem(item: Item, extend: boolean) {
		const anchor = listEl?.getBoundingClientRect();
		const minutes = await askMinutes(item, anchor, extend ? m.fexp_extend_lock() : m.fexp_lock());
		if (minutes === null) return;
		try {
			if (extend) await filesApi.extendLock(itemLoc(item), minutes);
			else await filesApi.lock(itemLoc(item), minutes);
			await refresh();
		} catch (e) {
			notice = fileErrorText(e);
		}
	}

	async function unlockItem(item: Item) {
		try {
			await filesApi.unlock(itemLoc(item));
			await refresh();
		} catch (e) {
			notice = fileErrorText(e);
		}
	}

	function lockText(item: Item): string {
		const lock = item.lock;
		if (!lock) return '';
		const until = new Date(lock.expires_at).toLocaleString();
		return lock.mine ? m.fexp_locked_by_you({ until }) : m.fexp_locked_by({ holder: lock.holder_name || lock.holder, until });
	}

	function startResize(event: PointerEvent) {
		const startY = event.clientY;
		const startHeight = previewHeight;
		const target = event.currentTarget as HTMLElement;
		target.setPointerCapture(event.pointerId);
		const move = (e: PointerEvent) => (previewHeight = Math.max(120, Math.min(900, startHeight - (e.clientY - startY))));
		const end = () => {
			target.removeEventListener('pointermove', move);
			target.removeEventListener('pointerup', end);
			persist();
		};
		target.addEventListener('pointermove', move);
		target.addEventListener('pointerup', end);
	}

	function sizeText(bytes: number): string {
		if (bytes < 1024) return m.fexp_size_bytes({ count: String(bytes) });
		if (bytes < 1 << 20) return m.fexp_size_kb({ count: (bytes / 1024).toFixed(1) });
		return m.fexp_size_mb({ count: (bytes / (1 << 20)).toFixed(1) });
	}

	function sortBy(key: SortKey) {
		if (sortKey === key) sortAsc = !sortAsc;
		else {
			sortKey = key;
			sortAsc = true;
		}
	}

	onMount(() => {
		void loadTop();
		if (saved) {
			previewHeight = saved.previewHeight ?? previewHeight;
			if (saved.view !== 'top' && saved.loc) {
				void go({ view: saved.view, loc: saved.loc, entry: saved.entry ?? null }, false);
			}
		}
	});

	$effect(() => {
		if (!reloadSignal) return;
		untrack(() => void refresh());
	});
</script>

<div class="explorer select-text" class:dark={darkMode}>
	<div class="toolbar">
		<button type="button" class="icon" disabled={!history.length} onclick={back} title={m.fexp_back()} aria-label={m.fexp_back()}><ArrowLeftIcon size={14} /></button>
		<button type="button" class="icon" disabled={place.view === 'top'} onclick={up} title={m.fexp_up()} aria-label={m.fexp_up()}><ArrowUpIcon size={14} /></button>
		<button type="button" class="icon" onclick={refresh} title={m.fexp_refresh()} aria-label={m.fexp_refresh()}><RefreshCwIcon size={14} /></button>
		<input class="filter" type="search" bind:value={filter} placeholder={m.fexp_filter()} aria-label={m.fexp_filter()} disabled={place.view !== 'folder'} />
		<button type="button" class="attach" disabled={!selection.length} onclick={attach} title={m.fexp_attach_hint()}>
			<PaperclipIcon size={13} />
			{m.fexp_attach_count({ count: String(selection.length) })}
		</button>
	</div>
	<nav class="crumbs" aria-label={m.fexp_path()}>
		{#each crumbs as crumb, i (i)}
			{#if i > 0}<span class="sep">›</span>{/if}
			<button type="button" class="crumb" onclick={() => (crumb.target ? go(crumb.target) : go({ ...place, view: 'top' }))}>{crumb.label}</button>
		{/each}
	</nav>
	{#if place.view === 'folder' && listing?.can_edit}
		<div class="toolbar secondary">
			<button type="button" onclick={(e) => makeNew('folder', e)}>{m.fexp_new_folder()}</button>
			<button type="button" onclick={(e) => makeNew('file', e)}>{m.fexp_new_file()}</button>
			<button type="button" onclick={() => uploadInput?.click()}>{m.fexp_upload()}</button>
			{#if listing.level === 'own' && place.loc.space === 'shared'}
				<button type="button" onclick={(e) => (share = { loc: place.loc, name: crumbs.at(-1)?.label ?? '', isFolder: true, anchor: anchorOf(e) })}>{m.fexp_share()}</button>
			{/if}
			<input
				bind:this={uploadInput}
				type="file"
				multiple
				hidden
				onchange={(e) => {
					const files = e.currentTarget.files;
					if (files?.length) void uploadFiles(Array.from(files));
					e.currentTarget.value = '';
				}}
			/>
		</div>
	{/if}

	{#if error}<p class="message error">{error}</p>{/if}
	{#if notice}<p class="message">{notice}</p>{/if}

	<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
	<div
		class="list"
		class:drop={dragOver}
		bind:this={listEl}
		tabindex="0"
		role="listbox"
		aria-label={m.fexp_files()}
		aria-multiselectable="true"
		onkeydown={keydown}
		ondragover={(e) => {
			if (place.view === 'folder' && listing?.can_edit && e.dataTransfer?.types.includes('Files')) {
				e.preventDefault();
				dragOver = true;
			}
		}}
		ondragleave={() => (dragOver = false)}
		ondrop={drop}
	>
		{#if place.view === 'top'}
			{#if top}
				{#if top.cloud.ready}
					<button type="button" class="row" onclick={() => go({ view: 'folder', loc: { space: 'cloud', root: 0, path: '' }, entry: null })}>
						<CloudIcon size={14} /><span class="name">{m.fexp_cloud_files()}</span>
					</button>
					{#if top.settings.sync}
						<button type="button" class="row indent" onclick={() => go({ view: 'devices', loc: { space: 'cloud', root: 0, path: '' }, entry: null })}>
							<LaptopIcon size={14} /><span class="name">{m.fexp_devices()}</span>
						</button>
					{/if}
				{:else}
					<p class="message">{top.cloud.error}</p>
				{/if}
				{#if workspaceList?.ready || workspaceList?.workspaces.length}
					<div class="group group-row">
						<span>{m.fexp_workspaces()}</span>
						{#if workspaceList.ready}
							<button type="button" class="small" title={m.fexp_new_workspace()} aria-label={m.fexp_new_workspace()} onclick={newWorkspace}><PlusIcon size={11} /></button>
						{/if}
					</div>
					{#each workspaceList.workspaces as ws (ws.id)}
						<div class="row indent ws-row">
							<button type="button" class="ws-open" onclick={() => openWorkspace(ws)} title={ws.kind === 'host' ? m.fexp_host_workspace() : ws.name}>
								<BriefcaseIcon size={14} /><span class="name">{ws.name}</span>
								{#if ws.kind === 'host'}<span class="meta">{m.fexp_host_workspace()}</span>{/if}
								{#if ws.over_limit}<span class="meta warn">{m.fexp_over_limit({ max: String(ws.max_gb) })}</span>{/if}
							</button>
							{#if ws.kind === 'server'}
								<DropdownMenu.Root>
									<DropdownMenu.Trigger class="menu-btn" title={m.fexp_more()} aria-label={m.fexp_more()}>
										<EllipsisIcon size={14} />
									</DropdownMenu.Trigger>
									<DropdownMenu.Content>
										<DropdownMenu.Item onclick={() => renameWorkspace(ws)}>{m.fexp_rename()}</DropdownMenu.Item>
										<DropdownMenu.Item onclick={() => deleteWorkspace(ws)}>{m.fexp_delete()}</DropdownMenu.Item>
									</DropdownMenu.Content>
								</DropdownMenu.Root>
							{/if}
						</div>
					{/each}
				{/if}
				<div class="group">{m.fexp_shared_files()}</div>
				{#each top.shared as e (`${e.root_id}:${e.path}`)}
					{@const choice = sharedSync[`${e.root_id}:${e.path}`]}
					<div class="row indent ws-row">
						<button type="button" class="ws-open" onclick={() => openEntry(e)} title={`${e.root_name} · ${e.path || '/'}`}>
							<UsersIcon size={14} /><span class="name">{e.name}</span><span class="meta">{e.root_name}</span>
						</button>
						{#if choice}
							<label class="sync-switch select-none" data-cid="r-23" title={choice.read_only ? m.fexp_sync_switch_read_only() : m.fexp_sync_switch_hint()}>
								<input type="checkbox" checked={choice.sync} onchange={() => toggleSync(choice)} />
								{m.fexp_sync_switch()}
							</label>
						{/if}
					</div>
				{:else}
					<p class="message muted">{m.fexp_nothing_shared()}</p>
				{/each}
				{#if top.research?.diary || top.research?.dev_plans}
					<div class="group">{m.fexp_research()}</div>
					{#if top.research?.diary}
						<button type="button" class="row indent" onclick={() => openResearch('agent_docs', m.nav_research_diary())}>
							<BookOpenIcon size={14} /><span class="name">{m.nav_research_diary()}</span>
						</button>
					{/if}
					{#if top.research?.dev_plans}
						<button type="button" class="row indent" onclick={() => openResearch('dev-plans', m.nav_research_dev_plans())}>
							<FileTextIcon size={14} /><span class="name">{m.nav_research_dev_plans()}</span>
						</button>
					{/if}
				{/if}
				<button type="button" class="row" onclick={() => go({ view: 'trash', loc: place.loc, entry: null })}>
					<Trash2Icon size={14} /><span class="name">{m.fexp_trash()}</span>
				</button>
			{/if}
		{:else if place.view === 'trash'}
			{#each trash as t (t.id)}
				<div class="row static" class:selected={trashPreview?.id === t.id}>
					{#if t.is_folder}<FolderIcon size={14} />{:else}<FileIcon size={14} />{/if}
					{#if t.is_folder}
						<span class="name" title={t.location.path}>{t.name}</span>
					{:else}
						<button type="button" class="name link" title={t.location.path} onclick={() => (trashPreview = t)}>{t.name}</button>
					{/if}
					<span class="meta">{t.location.space === 'cloud' ? m.fexp_cloud_files() : t.location.space === 'workspace' ? m.fexp_workspaces() : t.root_name} · {new Date(t.deleted_at).toLocaleDateString()}{t.deleted_by_name ? ` · ${t.deleted_by_name}` : ''}</span>
					<button type="button" class="small" onclick={() => restore(t)}>{m.fexp_restore()}</button>
				</div>
			{:else}
				<p class="message muted">{m.fexp_trash_empty({ days: String(top?.settings.trash_days ?? 30) })}</p>
			{/each}
		{:else if place.view === 'devices'}
			<div data-cid="r-24">
				<div class="row static">
					<button type="button" class="small" onclick={(e) => (downloadsAnchor = anchorOf(e) ?? new DOMRect())}>{m.fexp_drv_get()}</button>
				</div>
				{#each devices as d (d.id)}
					<div class="row static">
						<LaptopIcon size={14} />
						<span class="name" title={d.name}>{d.name}</span>
						<span class="meta" title={m.fexp_device_signed_in({ time: new Date(d.created_at).toLocaleString() })}>
							{d.os} · {m.fexp_device_last_seen({ time: new Date(d.last_seen_at).toLocaleString() })}
						</span>
						<button type="button" class="small" onclick={(e) => removeDevice(d, e)}>{m.fexp_remove_device()}</button>
					</div>
				{:else}
					<p class="message muted">{m.fexp_no_devices()}</p>
				{/each}
			</div>
		{:else if listing}
			<div class="head">
				<button type="button" class="col name" onclick={() => sortBy('name')}>{m.fexp_col_name()}</button>
				<button type="button" class="col size" onclick={() => sortBy('size')}>{m.fexp_col_size()}</button>
				<button type="button" class="col date" onclick={() => sortBy('modified')}>{m.fexp_col_modified()}</button>
				<span class="col menu"></span>
			</div>
			{#each shown as item, i (item.path)}
				<div
					class="row item"
					class:selected={isSelected(item)}
					class:focused={i === focusIndex}
					role="option"
					tabindex="-1"
					aria-selected={isSelected(item)}
					draggable="true"
					ondragstart={(e) => dragStart(item, e)}
					onclick={(e) => click(item, i, e)}
					ondblclick={(e) => open(item, e)}
					onkeydown={() => {}}
				>
					{#if item.is_folder}<FolderIcon size={14} />{:else}<FileIcon size={14} />{/if}
					<span class="name" title={item.name}>{item.name}</span>
					{#if item.has_draft}<span title={m.fexp_has_draft()}><PencilIcon size={11} /></span>{/if}
					{#if item.lock}<span class="lock" class:mine={item.lock.mine} title={lockText(item)}><LockIcon size={11} /> {item.lock.mine ? m.fexp_lock_badge_mine() : item.lock.holder_name || item.lock.holder}</span>{/if}
					{#if item.not_synced}<span class="not-synced" title={m.fexp_not_synced({ reason: item.not_synced })}><CloudOffIcon size={11} /> {m.fexp_not_synced_badge()}</span>{/if}
					<span class="col size">{item.is_folder ? '' : sizeText(item.size)}</span>
					<span class="col date">{new Date(item.modified).toLocaleDateString()}</span>
					<DropdownMenu.Root>
						<DropdownMenu.Trigger class="menu-btn" title={m.fexp_more()} aria-label={m.fexp_more()} onclick={(e: MouseEvent) => e.stopPropagation()}>
							<EllipsisIcon size={14} />
						</DropdownMenu.Trigger>
						<DropdownMenu.Content>
							{#if item.is_folder}
								<DropdownMenu.Item onclick={() => open(item)}>{m.fexp_open()}</DropdownMenu.Item>
							{:else}
								<DropdownMenu.Item onclick={() => openWindow(itemLoc(item), item, listEl?.getBoundingClientRect())}>{m.fexp_open_window()}</DropdownMenu.Item>
								<DropdownMenu.Item onclick={() => window.open(rawUrl(itemLoc(item), true), '_self')}>{m.fexp_download()}</DropdownMenu.Item>
								<DropdownMenu.Item onclick={() => (versions = { loc: itemLoc(item), name: item.name, canEdit: item.can_edit, anchor: listEl?.getBoundingClientRect() })}>{m.fexp_versions()}</DropdownMenu.Item>
								{#if place.loc.space !== 'workspace' && place.loc.space !== 'research'}
									<DropdownMenu.Item onclick={() => (historyOf = { loc: itemLoc(item), name: item.name, anchor: listEl?.getBoundingClientRect() })}>{m.fexp_history()}</DropdownMenu.Item>
								{/if}
								{#if place.loc.space === 'shared' && top?.settings.sync}
									{#if item.lock?.mine}
										<DropdownMenu.Item onclick={() => lockItem(item, true)}>{m.fexp_extend_lock()}</DropdownMenu.Item>
										<DropdownMenu.Item onclick={() => unlockItem(item)}>{m.fexp_unlock()}</DropdownMenu.Item>
									{:else if item.lock}
										<DropdownMenu.Item disabled>{lockText(item)}</DropdownMenu.Item>
									{:else if item.can_edit}
										<DropdownMenu.Item onclick={() => lockItem(item, false)}>{m.fexp_lock()}</DropdownMenu.Item>
									{/if}
								{/if}
							{/if}
							{#if item.can_edit && place.loc.space !== 'research'}
								<DropdownMenu.Item onclick={() => rename(item)}>{m.fexp_rename()}</DropdownMenu.Item>
								<DropdownMenu.Item onclick={() => remove(item)}>{m.fexp_delete()}</DropdownMenu.Item>
							{/if}
							{#if place.loc.space === 'shared' && listing.level === 'own'}
								<DropdownMenu.Item onclick={() => (share = { loc: itemLoc(item), name: item.name, isFolder: item.is_folder, anchor: listEl?.getBoundingClientRect() })}>{m.fexp_share()}</DropdownMenu.Item>
							{/if}
						</DropdownMenu.Content>
					</DropdownMenu.Root>
				</div>
			{:else}
				<p class="message muted">{filter ? m.fexp_no_match() : m.fexp_empty_folder()}</p>
			{/each}
			{#if listing.truncated}
				<p class="message muted">{m.fexp_truncated({ total: String(listing.total) })}</p>
			{/if}
		{/if}
	</div>

	{#if selection.length}
		<div class="chips">
			{#each selection as s (s.key)}
				<span class="chip" title={s.path}>
					{s.label}
					<button type="button" aria-label={m.fexp_remove()} onclick={() => (selection = selection.filter((x) => x.key !== s.key))}><XIcon size={10} /></button>
				</span>
			{/each}
			<button type="button" class="small" onclick={() => (selection = [])}>{m.fexp_clear()}</button>
		</div>
	{/if}

	{#if preview && place.view === 'folder'}
		<!-- svelte-ignore a11y_no_static_element_interactions -->
		<div class="splitter select-none" onpointerdown={startResize}></div>
		<div class="preview-area" style="height:{previewHeight}px">
			<div class="preview-head">
				<span class="name" title={preview.item.name}>{preview.item.name}</span>
				<button type="button" class="small" onclick={(e) => preview && openWindow(preview.loc, preview.item, anchorOf(e))}>{m.fexp_open_window()}</button>
				<a class="small" href={rawUrl(preview.loc, true)}>{m.fexp_download()}</a>
				<button type="button" class="icon" aria-label={m.fexp_close()} title={m.fexp_close()} onclick={() => (preview = null)}><XIcon size={12} /></button>
			</div>
			<div class="preview-body">
				{#key locKey(preview.loc) + preview.item.modified}
					<FilePreview loc={preview.loc} item={preview.item} {darkMode} />
				{/key}
			</div>
		</div>
	{/if}

	{#if trashPreview && place.view === 'trash'}
		<!-- svelte-ignore a11y_no_static_element_interactions -->
		<div class="splitter select-none" onpointerdown={startResize}></div>
		<div class="preview-area" style="height:{previewHeight}px" data-cid="r-25">
			<div class="preview-head">
				<span class="name" title={trashPreview.location.path}>{trashPreview.name}</span>
				<button type="button" class="small" onclick={() => trashPreview && restore(trashPreview)}>{m.fexp_restore()}</button>
				{#if trashPreview.location.space !== 'workspace'}
					<button type="button" class="small" onclick={(e) => trashPreview && (historyOf = { loc: trashPreview.location, name: trashPreview.name, anchor: anchorOf(e) })}>{m.fexp_history()}</button>
				{/if}
				<button type="button" class="small" onclick={(e) => trashPreview && (versions = { loc: trashPreview.location, name: trashPreview.name, canEdit: false, anchor: anchorOf(e) })}>{m.fexp_versions()}</button>
				<a class="small" href={trashUrl(trashPreview.id, true)}>{m.fexp_download()}</a>
				<button type="button" class="icon" aria-label={m.fexp_close()} title={m.fexp_close()} onclick={() => (trashPreview = null)}><XIcon size={12} /></button>
			</div>
			<div class="preview-body">
				{#key trashPreview.id}
					<TrashPreview item={trashPreview} {darkMode} />
				{/key}
			</div>
		</div>
	{/if}

	{#if windowOpen}
		<FileWindow
			bind:this={fileWindow}
			loc={windowOpen.loc}
			item={windowOpen.item}
			anchor={windowOpen.anchor}
			{darkMode}
			{draftSeconds}
			onclose={() => {
				windowOpen = null;
				void refresh();
			}}
			onchanged={refresh}
			onversions={(loc, item, anchor) => (versions = { loc, name: item.name, canEdit: item.can_edit, anchor })}
			lockable={place.loc.space === 'shared' && !!top?.settings.sync}
		/>
	{/if}
	{#if share}
		<ShareDialog loc={share.loc} name={share.name} isFolder={share.isFolder} anchor={share.anchor} {darkMode} onclose={() => (share = null)} />
	{/if}
	{#if downloadsAnchor}
		<DriverDownloadsDialog anchor={downloadsAnchor} {darkMode} onclose={() => (downloadsAnchor = null)} />
	{/if}
	{#if historyOf}
		<HistoryDialog loc={historyOf.loc} name={historyOf.name} anchor={historyOf.anchor} {darkMode} onclose={() => (historyOf = null)} />
	{/if}
	{#if versions}
		<VersionsDialog
			loc={versions.loc}
			name={versions.name}
			canEdit={versions.canEdit}
			anchor={versions.anchor}
			{darkMode}
			onclose={() => (versions = null)}
			onchanged={refresh}
		/>
	{/if}
	<ExplorerAsk bind:this={ask} {darkMode} />
</div>

<style>
	.explorer {
		display: flex;
		flex-direction: column;
		height: 100%;
		min-height: 0;
		font-size: 12px;
	}
	.toolbar {
		display: flex;
		align-items: center;
		gap: 4px;
		padding: 6px 8px;
		border-bottom: 1px solid #8884;
	}
	.toolbar.secondary {
		flex-wrap: wrap;
	}
	.toolbar button,
	.small {
		padding: 2px 8px;
		font-size: 11px;
		color: inherit;
		background: transparent;
		border: 1px solid #8886;
		border-radius: 6px;
		cursor: pointer;
		text-decoration: none;
	}
	.toolbar button:disabled {
		opacity: 0.4;
		cursor: default;
	}
	.icon {
		display: inline-flex;
		align-items: center;
		padding: 3px 5px !important;
		color: inherit;
		background: transparent;
		border: 1px solid #8886;
		border-radius: 6px;
		cursor: pointer;
	}
	.filter {
		flex: 1;
		min-width: 60px;
		padding: 3px 6px;
		font-size: 12px;
		color: inherit;
		background: transparent;
		border: 1px solid #8886;
		border-radius: 6px;
	}
	.attach {
		display: inline-flex;
		align-items: center;
		gap: 3px;
		white-space: nowrap;
	}
	.crumbs {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 2px;
		padding: 4px 8px;
		border-bottom: 1px solid #8883;
	}
	.crumb {
		padding: 0 2px;
		color: inherit;
		background: none;
		border: none;
		cursor: pointer;
	}
	.crumb:hover {
		text-decoration: underline;
	}
	.sep {
		opacity: 0.5;
	}
	.message {
		margin: 6px 10px;
	}
	.message.error {
		color: #e5484d;
	}
	.muted {
		opacity: 0.65;
	}
	.list {
		flex: 1;
		min-height: 80px;
		overflow: auto;
		outline: none;
	}
	.list.drop {
		background: #2f6fde18;
		outline: 2px dashed #2f6fde88;
	}
	.group {
		padding: 8px 10px 2px;
		font-size: 11px;
		font-weight: 600;
		opacity: 0.7;
	}
	.row {
		display: flex;
		align-items: center;
		gap: 6px;
		width: 100%;
		box-sizing: border-box;
		padding: 4px 10px;
		color: inherit;
		text-align: left;
		background: transparent;
		border: none;
		cursor: pointer;
	}
	.row.static {
		cursor: default;
	}
	.group-row {
		display: flex;
		align-items: center;
		justify-content: space-between;
		padding-right: 10px;
	}
	.ws-row {
		padding-top: 0;
		padding-bottom: 0;
	}
	.ws-open {
		display: flex;
		flex: 1;
		min-width: 0;
		align-items: center;
		gap: 6px;
		padding: 4px 0;
		color: inherit;
		text-align: left;
		background: transparent;
		border: none;
		cursor: pointer;
	}
	.warn {
		color: #e5484d;
	}
	.row.indent {
		padding-left: 22px;
	}
	.row:hover {
		background: #8881;
	}
	.row.selected {
		background: #2f6fde26;
	}
	.row.focused {
		box-shadow: inset 2px 0 0 #2f6fde;
	}
	.name {
		flex: 1;
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.meta {
		opacity: 0.6;
		white-space: nowrap;
	}
	.lock {
		display: inline-flex;
		align-items: center;
		gap: 3px;
		max-width: 120px;
		overflow: hidden;
		font-size: 11px;
		color: #b45309;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.lock.mine {
		color: #2f6fde;
	}
	.sync-switch {
		display: inline-flex;
		align-items: center;
		gap: 3px;
		font-size: 11px;
		white-space: nowrap;
		opacity: 0.8;
		cursor: pointer;
	}
	.link {
		padding: 0;
		color: inherit;
		text-align: left;
		background: none;
		border: none;
		cursor: pointer;
	}
	.link:hover {
		text-decoration: underline;
	}
	.not-synced {
		display: inline-flex;
		align-items: center;
		gap: 3px;
		font-size: 11px;
		color: #b45309;
		white-space: nowrap;
	}
	.head {
		display: flex;
		gap: 6px;
		padding: 2px 10px 2px 30px;
		border-bottom: 1px solid #8883;
	}
	.col {
		color: inherit;
		background: none;
		border: none;
		font-size: 11px;
		opacity: 0.7;
		text-align: left;
		cursor: pointer;
	}
	.head .col.name {
		flex: 1;
	}
	.col.size {
		width: 56px;
		text-align: right;
	}
	.col.date {
		width: 72px;
	}
	.col.menu {
		width: 22px;
	}
	.row :global(.menu-btn) {
		display: inline-flex;
		padding: 1px 3px;
		color: inherit;
		background: transparent;
		border: none;
		border-radius: 4px;
		cursor: pointer;
		opacity: 0.6;
	}
	.chips {
		display: flex;
		flex-wrap: wrap;
		gap: 4px;
		padding: 6px 8px;
		border-top: 1px solid #8884;
	}
	.chip {
		display: inline-flex;
		align-items: center;
		gap: 3px;
		max-width: 160px;
		padding: 1px 6px;
		overflow: hidden;
		font-size: 11px;
		text-overflow: ellipsis;
		white-space: nowrap;
		border: 1px solid #2f6fde66;
		border-radius: 10px;
	}
	.chip button {
		display: inline-flex;
		padding: 0;
		color: inherit;
		background: none;
		border: none;
		cursor: pointer;
	}
	.splitter {
		height: 5px;
		cursor: row-resize;
		background: #8883;
	}
	.preview-area {
		display: flex;
		flex-direction: column;
		min-height: 120px;
		border-top: 1px solid #8884;
	}
	.preview-head {
		display: flex;
		align-items: center;
		gap: 6px;
		padding: 4px 8px;
		border-bottom: 1px solid #8883;
	}
	.preview-body {
		flex: 1;
		min-height: 0;
		overflow: hidden;
	}
</style>
