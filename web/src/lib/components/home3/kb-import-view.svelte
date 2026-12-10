<script lang="ts">
	import { m } from '$lib/paraglide/messages.js';
	import { onMount, tick, untrack } from 'svelte';
	import RefreshCwIcon from '@lucide/svelte/icons/refresh-cw';
	import SquareIcon from '@lucide/svelte/icons/square';
	import CheckSquareIcon from '@lucide/svelte/icons/check-square';
	import { shouldShowOverflowScrollbar } from '$lib/components/home3/kb-import-status-dialog.js';
	import { formatInputStatus } from '$lib/components/home3/kb-import-status-summary.js';
	import { resolveKbImportListParams } from '$lib/components/home3/kb-import-filters.js';
	import { selectedPageIds, togglePageRecord, togglePageSelection } from './kb-input-selection';
	import { knowledgeStoreState } from '$lib/components/home3/knowledge-store-state.svelte';
	import type { KbInputRecord, KnowledgeStoreRecord, ParseState } from '$lib/services/kbService';
	import { listKbInputs, listAllKbInputOrigins, uploadKbInputs, deleteKbInput, checkKbInputMD5s, getKbFrontendConfig, updateKbInput, listPendingFiles, claimPendingFiles, listKnowledgeStores, updateKbInputStores, type ListKbInputsParams, type PendingFileEntry, type ClaimPendingFilesResult } from '$lib/services/kbService';
	import ChipPicker from '$lib/components/shared-ui/chip-picker/ChipPicker.svelte';
	import type { ChipOption, ChipValue } from '$lib/components/shared-ui/chip-picker/chip-picker';
	import RemoteDocumentConfirmation from './remote-document-confirmation.svelte';
	import KbInputSearchDialog from '$lib/components/home3/kb-input-search-dialog.svelte';
	import TypstViewer from '$lib/components/shared-ui/typst-viewer/typst-viewer.svelte';
	import { createDefaultRecordBrowserFilters } from '$lib/components/home3/topic-tree-record-browser.js';
	import { listManagedUsers, type ManagedUser } from '$lib/services/userManagementService';
	import {
		MANDATORY_DISPLAY_STAGES,
		MANDATORY_PROCESSOR_IDS,
		buildStageDefs,
		computeStages,
		defaultRestartProcessorSelection
	} from './doc-processor-dashboard-state';

	let { darkMode = true }: { darkMode: boolean } = $props();

	const docTypeOptions = [
		'image',
		'all',
		'pdf',
		'zip',
		'doc',
		'excel',
		'ppt',
		'text',
		'json',
		'xml',
		'markdown',
		'typst'
	];
	const parseStateOptions: Array<{ value: ParseState; label: string }> = [
		{ value: 'all', label: m.kb_import_all() },
		{ value: 'pending', label: m.kb_import_pending() },
		{ value: 'parsed_success', label: m.kb_import_parsed_success() },
		{ value: 'parsed_failed', label: m.kb_import_parsed_failed() }
	];
	const uploadParserOptions = ['paddleocr', 'opendata', 'mineru', 'docling'] as const;
	const procStatusOptions = ['all', 'success', 'failed'];

	let docType = $state('all');
	let parseState = $state<ParseState>('all');
	let fileName = $state('');
	let startTime = $state('');
	let endTime = $state('');
	// Extra list filters applied from the search dialog.
	let recordId = $state('');
	let title = $state('');
	let docNo = $state('');
	let parserName = $state('');
	let pipelineFilter = $state('');
	let procStatus = $state('all');
	let quickFilter = $state<'none' | 'failed' | 'no_doc_processors'>('none');
	let showQuickFiltersMenu = $state(false);
	let modifyStartTime = $state('');
	let modifyEndTime = $state('');
	// Column filters in the table header row.
	let idFilter = $state('');
	let userFilter = $state('');
	let statusFilter = $state('');
	let processingModeFilter = $state('');
	let docOrigin = $state('');
	let page = $state(1);
	let pageSize = $state(50);
	let sortField = $state('create_time');
	let sortDir = $state<'asc' | 'desc'>('desc');
	let total = $state(0);
	let records = $state<KbInputRecord[]>([]);
	let usersById = $state<Record<string, ManagedUser>>({});
	let selectedRecordIds = $state(new Set<number>());
	let loading = $state(false);
	let error = $state('');
	const autoRefreshOptions = [
		{ value: 0, label: m.kb_import_auto_refresh_off() },
		{ value: 5000, label: m.kb_import_auto_refresh_5_seconds() },
		{ value: 10000, label: m.kb_import_auto_refresh_10_seconds() },
		{ value: 60000, label: m.kb_import_auto_refresh_60_seconds() }
	];
	let autoRefreshMs = $state(0);
	let statusDialogOpen = $state(false);
	let statusDialogTitle = $state('');
	let statusDialogRecord = $state<KbInputRecord | null>(null);
	let statusDialogItems = $state<KbInputRecord['status']>([]);
	let statusDialogRawJson = $state('{}');
	let statusDialogRawJsonEl = $state<HTMLElement | null>(null);
	let statusDialogHasOverflow = $state(false);
	const columnWidthsKey = 'chenweb-kb-import-column-widths';
	const defaultColumnWidths = [40, 90, 160, 325, 160, 100, 325, 520, 140, 180, 180, 400];
	let columnWidths = $state([...defaultColumnWidths]);
	let uploadDialogOpen = $state(false);
	let uploadSubmitting = $state(false);
	let uploadError = $state('');
	let uploadLaunchError = $state('');
	let uploadNotice = $state('');

	// Knowledge stores (openspec knowledge-store-membership): uploads and claims go into an ordered
	// list of stores, the first being the home store; each document lists the stores it belongs to.
	let knowledgeStores = $state<KnowledgeStoreRecord[]>([]);
	let uploadStoreIds = $state<ChipValue[]>([]);
	let pendingStoreIds = $state<ChipValue[]>([]);
	let editingStoresFor = $state<number | null>(null);
	let editingStoreIds = $state<ChipValue[]>([]);
	let storesSaving = $state(false);
	let storesError = $state('');

	/** Stores the user may add (active and accessible), plus the chosen ones so they keep a label. */
	function storeChipOptions(chosen: ChipValue[]): ChipOption[] {
		return knowledgeStores
			.filter((store) => (store.accessible && store.status === 'active') || chosen.includes(store.id))
			.map((store) => ({ value: store.id, label: store.name, hint: store.subject ?? undefined }));
	}

	function storeName(id: number): string {
		return knowledgeStores.find((store) => store.id === id)?.name ?? String(id);
	}

	/** A document's stores with its home store first. */
	function recordStoreIds(record: KbInputRecord): number[] {
		const ids = record.knowledge_store_ids ?? (record.home_knowledge_store_id ? [record.home_knowledge_store_id] : []);
		const home = record.home_knowledge_store_id;
		return home && ids.includes(home) ? [home, ...ids.filter((id) => id !== home)] : ids;
	}

	function openStoresEditor(record: KbInputRecord) {
		editingStoresFor = editingStoresFor === record.id ? null : record.id;
		editingStoreIds = recordStoreIds(record);
		storesError = '';
	}

	async function saveRecordStores(record: KbInputRecord) {
		storesSaving = true;
		storesError = '';
		try {
			const result = await updateKbInputStores(record.id, editingStoreIds.map(Number));
			record.knowledge_store_ids = result.knowledge_store_ids;
			editingStoresFor = null;
			await loadRecords();
		} catch (err) {
			storesError = err instanceof Error ? err.message : m.kb_import_failed_to_update_stores();
		} finally {
			storesSaving = false;
		}
	}

	// Pending Files: admin-only claiming of files copied directly into the
	// staging directory with a `.pending` suffix. Visibility is decided by
	// whether GET /kb/pending-files succeeds (401/403 hides the button) --
	// the backend is the real access-control boundary, not this flag.
	let pendingFilesVisible = $state(false);
	let pendingFilesDialogOpen = $state(false);
	let pendingFilesEmptyDialogOpen = $state(false);
	let pendingFilesList = $state<PendingFileEntry[]>([]);
	let pendingFilesSelected = $state(new Set<string>());
	let pendingFilesLoading = $state(false);
	let pendingFilesLaunchError = $state('');
	let pendingFilesError = $state('');
	let pendingFilesSubmitting = $state(false);
	let pendingFilesResults = $state<ClaimPendingFilesResult[]>([]);
	let pendingFilesProcessingMode = $state<'auto_offpeak' | 'auto' | 'upload_only' | 'pdf_parsing'>('auto_offpeak');
	let pendingFilesParserName = $state<(typeof uploadParserOptions)[number]>('docling');

	// Search dialog
	let searchOpen = $state(false);
	// Delete confirmation
	let deleteConfirmRecord = $state<KbInputRecord | null>(null);
	let deleteConfirmRecords = $state<KbInputRecord[]>([]);
	let deleteFileToo = $state(false);
	let deleteError = $state('');
	let deleteSubmitting = $state(false);
	let editRecord = $state<KbInputRecord | null>(null);
	let editTitle = $state('');
	let editDocNo = $state('');
	let editAuthors = $state('');
	let editOwner = $state('');
	let editNotes = $state('');
	let editErrorMsg = $state('');
	let editError = $state('');
	let editSubmitting = $state(false);

	// ── Restart pipeline dialog (mirrors the doc-processor dashboard) ──────
	// requiredProcessors: the configurable processors enabled in config.toml.
	let requiredProcessors = $state<string[]>([]);
	let selectableProcessorIds = $derived([...MANDATORY_PROCESSOR_IDS, ...requiredProcessors]);
	let CONFIGURABLE_PROCESSORS = $derived(
		buildStageDefs(selectableProcessorIds).filter((s) => selectableProcessorIds.includes(s.id))
	);

	let restartTarget = $state<KbInputRecord | null>(null);
	let restartProcessors = $state<Record<string, boolean>>(
		Object.fromEntries(MANDATORY_PROCESSOR_IDS.map((p) => [p, true]))
	);
	let restartParseFile = $state(false);
	let restartConvert = $state(false);
	let showRestartDialog = $state(false);
	let restarting = $state(false);
	let processingParsed = $state(false);
	let showProcessParsedMenu = $state(false);
	let processMenuButton: HTMLButtonElement;
	let remoteConfirmation: ReturnType<typeof RemoteDocumentConfirmation>;
	let processParsedMessage = $state<{ kind: 'success' | 'error'; text: string } | null>(null);
	let restartError = $state('');
	let restartToast = $state<{ kind: 'success' | 'error'; msg: string } | null>(null);

	let uploadType = $state('');
	let uploadTitle = $state('');
	let uploadDocNo = $state('');
	let uploadAuthors = $state('');
	let uploadPublicInfo = $state('');
	let uploadPrivateInfo = $state('');
	let uploadNotes = $state('');
	let uploadParserName = $state<(typeof uploadParserOptions)[number]>('docling');
	let uploadProcessingMode = $state<'auto_offpeak' | 'auto' | 'upload_only' | 'pdf_parsing'>('auto_offpeak');
 let uploadModeChanged = false;
	let selectedFiles = $state<File[]>([]);
	let filePicker = $state<HTMLInputElement | null>(null);
	let dirPicker = $state<HTMLInputElement | null>(null);
	let uploadRecursive = $state(true);
	let uploadDirProcessing = $state(false);
	let uploadSkippedCount = $state(0);
	let visibleRecordIds = $derived(records.map((record) => record.id));
	let allVisibleSelected = $derived(
		visibleRecordIds.length > 0 && !togglePageSelection(selectedRecordIds, visibleRecordIds)
	);

	const typeExtensions: Record<string, string[]> = {
		pdf: ['.pdf'],
		image: ['.png', '.jpg', '.jpeg', '.gif', '.webp'],
		doc: ['.doc', '.docx'],
		excel: ['.xls', '.xlsx'],
		ppt: ['.ppt', '.pptx'],
		text: ['.txt'],
		json: ['.json'],
		xml: ['.xml'],
		markdown: ['.md', '.markdown'],
		typst: ['.typ'],
		zip: ['.zip']
	};

	function fileMD5Hex(buffer: ArrayBuffer): string {
		const bytes = new Uint8Array(buffer);
		function safeAdd(x: number, y: number): number {
			const lsw = (x & 0xffff) + (y & 0xffff);
			return (((x >> 16) + (y >> 16) + (lsw >> 16)) << 16) | (lsw & 0xffff);
		}
		function rol(n: number, s: number): number { return (n << s) | (n >>> (32 - s)); }
		function cmn(q: number, a: number, b: number, x: number, s: number, t: number): number {
			return safeAdd(rol(safeAdd(safeAdd(a, q), safeAdd(x, t)), s), b);
		}
		function ff(a: number, b: number, c: number, d: number, x: number, s: number, t: number) { return cmn((b & c) | (~b & d), a, b, x, s, t); }
		function gg(a: number, b: number, c: number, d: number, x: number, s: number, t: number) { return cmn((b & d) | (c & ~d), a, b, x, s, t); }
		function hh(a: number, b: number, c: number, d: number, x: number, s: number, t: number) { return cmn(b ^ c ^ d, a, b, x, s, t); }
		function ii(a: number, b: number, c: number, d: number, x: number, s: number, t: number) { return cmn(c ^ (b | ~d), a, b, x, s, t); }

		const len8 = bytes.length;
		const len32 = Math.ceil((len8 + 9) / 64) * 16;
		const w = new Int32Array(len32);
		for (let i = 0; i < len8; i++) w[i >> 2] |= bytes[i] << ((i % 4) * 8);
		w[len8 >> 2] |= 0x80 << ((len8 % 4) * 8);
		w[len32 - 2] = len8 * 8;

		let a = 1732584193, b = -271733879, c = -1732584194, d = 271733878;
		for (let i = 0; i < len32; i += 16) {
			const [aa, bb, cc, dd] = [a, b, c, d];
			a=ff(a,b,c,d,w[i+0],7,-680876936); d=ff(d,a,b,c,w[i+1],12,-389564586); c=ff(c,d,a,b,w[i+2],17,606105819); b=ff(b,c,d,a,w[i+3],22,-1044525330);
			a=ff(a,b,c,d,w[i+4],7,-176418897); d=ff(d,a,b,c,w[i+5],12,1200080426); c=ff(c,d,a,b,w[i+6],17,-1473231341); b=ff(b,c,d,a,w[i+7],22,-45705983);
			a=ff(a,b,c,d,w[i+8],7,1770035416); d=ff(d,a,b,c,w[i+9],12,-1958414417); c=ff(c,d,a,b,w[i+10],17,-42063); b=ff(b,c,d,a,w[i+11],22,-1990404162);
			a=ff(a,b,c,d,w[i+12],7,1804603682); d=ff(d,a,b,c,w[i+13],12,-40341101); c=ff(c,d,a,b,w[i+14],17,-1502002290); b=ff(b,c,d,a,w[i+15],22,1236535329);
			a=gg(a,b,c,d,w[i+1],5,-165796510); d=gg(d,a,b,c,w[i+6],9,-1069501632); c=gg(c,d,a,b,w[i+11],14,643717713); b=gg(b,c,d,a,w[i+0],20,-373897302);
			a=gg(a,b,c,d,w[i+5],5,-701558691); d=gg(d,a,b,c,w[i+10],9,38016083); c=gg(c,d,a,b,w[i+15],14,-660478335); b=gg(b,c,d,a,w[i+4],20,-405537848);
			a=gg(a,b,c,d,w[i+9],5,568446438); d=gg(d,a,b,c,w[i+14],9,-1019803690); c=gg(c,d,a,b,w[i+3],14,-187363961); b=gg(b,c,d,a,w[i+8],20,1163531501);
			a=gg(a,b,c,d,w[i+13],5,-1444681467); d=gg(d,a,b,c,w[i+2],9,-51403784); c=gg(c,d,a,b,w[i+7],14,1735328473); b=gg(b,c,d,a,w[i+12],20,-1926607734);
			a=hh(a,b,c,d,w[i+5],4,-378558); d=hh(d,a,b,c,w[i+8],11,-2022574463); c=hh(c,d,a,b,w[i+11],16,1839030562); b=hh(b,c,d,a,w[i+14],23,-35309556);
			a=hh(a,b,c,d,w[i+1],4,-1530992060); d=hh(d,a,b,c,w[i+4],11,1272893353); c=hh(c,d,a,b,w[i+7],16,-155497632); b=hh(b,c,d,a,w[i+10],23,-1094730640);
			a=hh(a,b,c,d,w[i+13],4,681279174); d=hh(d,a,b,c,w[i+0],11,-358537222); c=hh(c,d,a,b,w[i+3],16,-722521979); b=hh(b,c,d,a,w[i+6],23,76029189);
			a=hh(a,b,c,d,w[i+9],4,-640364487); d=hh(d,a,b,c,w[i+12],11,-421815835); c=hh(c,d,a,b,w[i+15],16,530742520); b=hh(b,c,d,a,w[i+2],23,-995338651);
			a=ii(a,b,c,d,w[i+0],6,-198630844); d=ii(d,a,b,c,w[i+7],10,1126891415); c=ii(c,d,a,b,w[i+14],15,-1416354905); b=ii(b,c,d,a,w[i+5],21,-57434055);
			a=ii(a,b,c,d,w[i+12],6,1700485571); d=ii(d,a,b,c,w[i+3],10,-1894986606); c=ii(c,d,a,b,w[i+10],15,-1051523); b=ii(b,c,d,a,w[i+1],21,-2054922799);
			a=ii(a,b,c,d,w[i+8],6,1873313359); d=ii(d,a,b,c,w[i+15],10,-30611744); c=ii(c,d,a,b,w[i+6],15,-1560198380); b=ii(b,c,d,a,w[i+13],21,1309151649);
			a=ii(a,b,c,d,w[i+4],6,-145523070); d=ii(d,a,b,c,w[i+11],10,-1120210379); c=ii(c,d,a,b,w[i+2],15,718787259); b=ii(b,c,d,a,w[i+9],21,-343485551);
			a=safeAdd(a,aa); b=safeAdd(b,bb); c=safeAdd(c,cc); d=safeAdd(d,dd);
		}
		return [a, b, c, d].map(n =>
			[(n&0xff),((n>>8)&0xff),((n>>16)&0xff),((n>>24)&0xff)]
				.map(v => v.toString(16).padStart(2,'0')).join('')
		).join('');
	}

	async function computeFileMD5(file: File): Promise<string> {
		const buf = await file.arrayBuffer();
		return fileMD5Hex(buf);
	}

	let totalPages = $derived(Math.max(1, Math.ceil(total / pageSize)));

	let pageBg = $derived(darkMode ? '#171B26' : '#F2F4F7');
	let cardBg = $derived(darkMode ? '#1F2333' : '#FFFFFF');
	let surface2 = $derived(darkMode ? '#252A3A' : '#ECEEF2');
	let surface3 = $derived(darkMode ? '#1A1E2C' : '#F8F9FB');
	let borderColor = $derived(darkMode ? '#2D3348' : '#E4E6EB');
	let accent = $derived(darkMode ? '#818CF8' : '#6366F1');
	let accentTint = $derived(darkMode ? 'rgba(129,140,248,0.15)' : 'rgba(99,102,241,0.10)');
	let textPrimary = $derived(darkMode ? '#E2E8F0' : '#111827');
	let textSecondary = $derived(darkMode ? '#94A3B8' : '#6B7280');
	let textMuted = $derived(darkMode ? '#64748B' : '#9CA3AF');
	let headerFilterStyle = $derived(`width:100%; min-width:0; box-sizing:border-box; height:30px; padding:0 8px; border:1px solid ${borderColor}; border-radius:6px; background:${surface2}; color:${textPrimary}; font-size:12px;`);
	let colorSuccess = $derived(darkMode ? '#34D399' : '#10B981');
	let colorError = $derived(darkMode ? '#F87171' : '#EF4444');

	function formatTime(value?: string): string {
		if (!value) return '-';
		const d = new Date(value);
		if (Number.isNaN(d.getTime())) return value;
		return d.toLocaleString();
	}

	function startColumnResize(event: PointerEvent, index: number) {
		event.preventDefault();
		const startX = event.clientX;
		const startWidth = columnWidths[index];
		document.body.style.cursor = 'col-resize';
		document.body.style.userSelect = 'none';
		const move = (moveEvent: PointerEvent) => {
			const next = [...columnWidths];
			next[index] = Math.max(index === 0 ? 32 : 48, Math.round(startWidth + moveEvent.clientX - startX));
			columnWidths = next;
		};
		const finish = () => {
			document.body.style.cursor = '';
			document.body.style.userSelect = '';
			localStorage.setItem(columnWidthsKey, JSON.stringify(columnWidths));
			window.removeEventListener('pointermove', move);
			window.removeEventListener('pointerup', finish);
			window.removeEventListener('pointercancel', finish);
		};
		window.addEventListener('pointermove', move);
		window.addEventListener('pointerup', finish, { once: true });
		window.addEventListener('pointercancel', finish, { once: true });
	}

	function resizeColumnByKey(index: number, amount: number) {
		const next = [...columnWidths];
		next[index] = Math.max(index === 0 ? 32 : 48, next[index] + amount);
		columnWidths = next;
		localStorage.setItem(columnWidthsKey, JSON.stringify(columnWidths));
	}

	async function openStatusDialog(record: KbInputRecord) {
		statusDialogRecord = record;
		statusDialogItems = record.status ?? [];
		statusDialogTitle = m.kb_import_record_id({ id: record.id });
		statusDialogRawJson = JSON.stringify(record, null, 2);
		statusDialogOpen = true;
		await tick();
		updateStatusDialogOverflow();
	}

	function closeStatusDialog() {
		statusDialogOpen = false;
		statusDialogRecord = null;
		statusDialogHasOverflow = false;
	}

	function updateStatusDialogOverflow() {
		if (!statusDialogRawJsonEl) {
			statusDialogHasOverflow = false;
			return;
		}

		statusDialogHasOverflow = shouldShowOverflowScrollbar(
			statusDialogRawJsonEl.scrollHeight,
			statusDialogRawJsonEl.clientHeight
		);
	}

	function typeFromExtension(filename: string): string {
		const lower = filename.toLowerCase();
		for (const [type, exts] of Object.entries(typeExtensions)) {
			if (exts.some(e => lower.endsWith(e))) return type;
		}
		return '';
	}

	// The kind of a record's file. It comes from the file extension first because the type
	// column can hold the extension itself (for example "jpg").
	function recordFileKind(record: { type?: string | null; file_name?: string | null }): string {
		const fileName = (record.file_name ?? '').trim();
		if (!fileName) return '';
		return typeFromExtension(fileName) || (record.type ?? '').trim().toLowerCase();
	}

	// Link target for a file name cell, or '' when the file is not viewable here.
	// Images open in the image viewer; PDFs open the raw file. Typst files open the
	// Typst viewer dialog instead (see typstViewerRecord).
	function fileLinkHref(record: { id: number; type?: string | null; file_name?: string | null }): string {
		const kind = recordFileKind(record);
		if (kind === 'image') return `/home3/image-viewer?id=${record.id}`;
		if (kind === 'pdf') return `/api/v1/kb/inputs/${record.id}/file`;
		return '';
	}

	// The record whose Typst file is open in the Typst viewer dialog.
	let typstViewerRecord = $state<KbInputRecord | null>(null);
	// True when the mouse went down on the backdrop, so a resize drag that ends on it does not close the dialog.
	let typstViewerPressedBackdrop = false;

	function resetUploadDialog() {
		uploadError = '';
		uploadType = '';
		uploadTitle = '';
		uploadDocNo = '';
		uploadAuthors = '';
		uploadPublicInfo = '';
		uploadPrivateInfo = '';
		uploadNotes = '';
		uploadParserName = 'opendata';		// The default PDF parser
		selectedFiles = [];
		uploadSkippedCount = 0;
		uploadDirProcessing = false;
		if (filePicker) filePicker.value = '';
		if (dirPicker) dirPicker.value = '';
	}

	function openUploadDialog() {
		uploadLaunchError = '';
		if (!knowledgeStoreState.activeStore) {
			uploadLaunchError = m.kb_import_select_an_active_knowledge_store();
			return;
		}
		resetUploadDialog();
		uploadStoreIds = [knowledgeStoreState.activeStore.id];
		uploadDialogOpen = true;
	}

	function closeUploadDialog() {
		uploadDialogOpen = false;
		uploadSubmitting = false;
		uploadError = '';
	}

	function triggerFilePicker() {
		filePicker?.click();
	}

	function triggerDirPicker() {
		dirPicker?.click();
	}

	function onFileSelection(event: Event) {
		const input = event.currentTarget as HTMLInputElement;
		selectedFiles = Array.from(input.files ?? []);
		uploadSkippedCount = 0;
		if (selectedFiles.length === 1) {
			uploadType = typeFromExtension(selectedFiles[0].name);
		} else {
			uploadType = '';
		}
	}

	async function onDirSelection(event: Event) {
		const input = event.currentTarget as HTMLInputElement;
		const all = Array.from(input.files ?? []);
		if (all.length === 0) return;

		let candidates = all.filter(f => typeFromExtension(f.name) !== '');

		if (!uploadRecursive) {
			candidates = candidates.filter(f => {
				const rel = (f as File & { webkitRelativePath?: string }).webkitRelativePath ?? f.name;
				return (rel.match(/\//g) ?? []).length <= 1;
			});
		}

		if (candidates.length === 0) {
			selectedFiles = [];
			uploadSkippedCount = 0;
			uploadError = m.kb_import_no_files_with_recognized_extensions();
			return;
		}

		uploadType = '';

		uploadDirProcessing = true;
		uploadError = '';
		try {
			const md5List = await Promise.all(candidates.map(computeFileMD5));
			const existing = await checkKbInputMD5s(md5List);
			const kept: File[] = [];
			let skipped = 0;
			for (let i = 0; i < candidates.length; i++) {
				if (existing.has(md5List[i])) {
					skipped++;
				} else {
					kept.push(candidates[i]);
				}
			}
			selectedFiles = kept;
			uploadSkippedCount = skipped;
		} catch {
			selectedFiles = candidates;
			uploadSkippedCount = 0;
		} finally {
			uploadDirProcessing = false;
		}
	}

	async function submitUpload() {
		uploadError = '';
		const activeStore = knowledgeStoreState.activeStore;
		if (!activeStore) {
			uploadError = m.kb_import_no_active_knowledge_store_is();
			return;
		}
		if (selectedFiles.length === 0) {
			uploadError = m.kb_import_pick_at_least_one_file();
			return;
		}
		if (uploadStoreIds.length === 0) {
			uploadError = m.kb_import_pick_at_least_one_store();
			return;
		}

		const commonPayload = {
			title: uploadTitle,
			doc_no: uploadDocNo,
			authors: uploadAuthors,
			public_info: uploadPublicInfo,
			private_info: uploadPrivateInfo,
			notes: uploadNotes,
			parser_name: uploadParserName,
			processing_mode: uploadProcessingMode,
			knowledge_store_ids: uploadStoreIds.map(Number),
		};

		uploadSubmitting = true;
		uploadNotice = '';
		let joined = 0;
		try {
			if (selectedFiles.length === 1) {
				if (!uploadType) {
					uploadError = m.kb_import_please_select_a_file_type();
					uploadSubmitting = false;
					return;
				}
				const result = await uploadKbInputs({ ...commonPayload, type: uploadType, files: selectedFiles });
				joined += result.joined_ids?.length ?? 0;
			} else {
				// Group by type derived from each file's extension; skip unrecognized
				const groups = new Map<string, File[]>();
				for (const file of selectedFiles) {
					const t = typeFromExtension(file.name);
					if (!t) continue;
					if (!groups.has(t)) groups.set(t, []);
					groups.get(t)!.push(file);
				}
				if (groups.size === 0) {
					uploadError = m.kb_import_no_files_with_recognized_extensions_2();
					uploadSubmitting = false;
					return;
				}
				for (const [t, files] of groups) {
					const result = await uploadKbInputs({ ...commonPayload, type: t, files });
					joined += result.joined_ids?.length ?? 0;
				}
			}
			if (joined > 0) uploadNotice = m.kb_import_joined_existing_documents({ count: joined });
			closeUploadDialog();
			resetUploadDialog();
			page = 1;
			await loadRecords();
		} catch (err) {
			uploadError = err instanceof Error ? err.message : m.kb_import_failed_to_upload_files();
		} finally {
			uploadSubmitting = false;
		}
	}

	function selectedStoreId(): number | null {
		return knowledgeStoreState.activeStoreId ?? knowledgeStoreState.activeStore?.id ?? null;
	}

	function currentFilterParams(): Omit<ListKbInputsParams, 'page' | 'pageSize'> {
		const knowledgeStoreId = selectedStoreId();
		return {
			...(knowledgeStoreId != null ? { knowledgeStoreId } : {}),
			docType,
			parseState,
			fileName,
			startTime,
			endTime,
			recordId,
			title,
			docNo,
			parserName,
			pipelineFilter,
			procStatus: pipelineFilter.trim() ? '' : procStatus === 'all' ? '' : procStatus,
			showFailed: quickFilter === 'failed',
			noDocProcessors: quickFilter === 'no_doc_processors',
			modifyStartTime,
			modifyEndTime,
			idLike: idFilter,
			userFilter: userFilter.trim() !== '',
			userIds: matchingUserIds(userFilter),
			statusLike: statusFilter,
			processingMode: processingModeFilter,
			docOrigin,
			orderBy: sortField,
			orderDir: sortDir
		};
	}

	// The User column shows the display name, so the User filter matches names
	// here and the server filters by the resulting user IDs.
	function matchingUserIds(text: string): string[] {
		const needle = text.trim().toLowerCase();
		if (!needle) return [];
		return Object.values(usersById)
			.filter((user) => userLabel(user).toLowerCase().includes(needle))
			.map((user) => user.id);
	}

	function reloadFromHeaderFilter() {
		page = 1;
		loadRecords();
	}

	let loadRequestSeq = 0;

	async function loadRecords() {
		const requestSeq = ++loadRequestSeq;
		selectedRecordIds = new Set();
		const params = resolveKbImportListParams(
			currentFilterParams(),
			selectedStoreId(),
			page,
			pageSize
		);
		if (!params) {
			records = [];
			total = 0;
			loading = false;
			error = '';
			return;
		}
		loading = true;
		error = '';
		try {
			const result = await listKbInputs(params);
			if (requestSeq !== loadRequestSeq) return;
			records = result.results ?? [];
			total = result.total ?? 0;
		} catch (err) {
			if (requestSeq !== loadRequestSeq) return;
			error = err instanceof Error ? err.message : m.kb_import_failed_to_load_records();
		} finally {
			if (requestSeq === loadRequestSeq) loading = false;
		}
	}

	async function loadUsers() {
		try {
			const result = await listManagedUsers();
			usersById = Object.fromEntries(result.users.map((user) => [user.id, user]));
		} catch {
			// The table remains usable when user lookup is unavailable.
			usersById = {};
		}
	}

	function userLabel(user: ManagedUser): string {
		const fullName = [user.first_name, user.last_name]
			.map((part) => part?.trim())
			.filter(Boolean)
			.join(' ');
		return fullName || user.email?.trim() || user.user_mobile?.trim() || 'name-not-found';
	}

	function userDisplayValue(record: KbInputRecord): string {
		const user = record.user_id ? usersById[record.user_id] : undefined;
		if (!user) return 'name-not-found';
		return userLabel(user);
	}

	function toggleSort(field: string) {
		if (sortField === field) {
			sortDir = sortDir === 'asc' ? 'desc' : 'asc';
		} else {
			sortField = field;
			sortDir = 'asc';
		}
		page = 1;
		loadRecords();
	}

	type RecordBrowserFilters = ReturnType<typeof createDefaultRecordBrowserFilters>;

	// Apply the filters chosen in the search dialog to the main list and reload.
	function applySearchFilters(_records: KbInputRecord[], filters: RecordBrowserFilters) {
		searchOpen = false;
		recordId = filters.searchRecordId ?? '';
		title = filters.searchTitle ?? '';
		docNo = filters.searchDocNo ?? '';
		fileName = filters.searchFileName ?? '';
		docType = filters.searchDocType ?? 'all';
		docOrigin = filters.searchDocOrigin ?? '';
		parserName = filters.searchParserName ?? '';
		pipelineFilter = filters.searchOperation ?? '';
		procStatus = filters.searchProcStatus ?? 'all';
		startTime = filters.searchCreateStart ?? '';
		endTime = filters.searchCreateEnd ?? '';
		modifyStartTime = filters.searchModifyStart ?? '';
		modifyEndTime = filters.searchModifyEnd ?? '';
		parseState = 'all';
		page = 1;
		loadRecords();
	}

	function resetSearch() {
		recordId = '';
		title = '';
		docNo = '';
		fileName = '';
		docType = 'all';
		docOrigin = '';
		parserName = '';
		pipelineFilter = '';
		procStatus = 'all';
		quickFilter = 'none';
		startTime = '';
		endTime = '';
		modifyStartTime = '';
		modifyEndTime = '';
		idFilter = '';
		userFilter = '';
		statusFilter = '';
		processingModeFilter = '';
		parseState = 'all';
		page = 1;
		loadRecords();
	}

	function setQuickFilter(filter: 'none' | 'failed' | 'no_doc_processors') {
		quickFilter = quickFilter === filter ? 'none' : filter;
		showQuickFiltersMenu = false;
		page = 1;
		loadRecords();
	}

	function openDeleteConfirm(record: KbInputRecord) {
		deleteConfirmRecord = record;
		deleteConfirmRecords = [record];
		deleteFileToo = false;
		deleteError = '';
		deleteSubmitting = false;
	}

	function authorsForEdit(value?: string): string {
		if (!value?.trim()) return '';
		try {
			const parsed = JSON.parse(value) as unknown;
			if (Array.isArray(parsed)) return parsed.map((item) => String(item).trim()).filter(Boolean).join('\n');
		} catch {
			// Keep legacy plain-text author values editable as-is.
		}
		return value;
	}

	function openEditDialog(record: KbInputRecord) {
		editRecord = record;
		editTitle = record.title ?? '';
		editDocNo = record.doc_no ?? '';
		editAuthors = authorsForEdit(record.authors);
		editOwner = record.owner == null ? '' : String(record.owner);
		editNotes = record.notes ?? '';
		editErrorMsg = record.error_msg ?? '';
		editError = '';
		editSubmitting = false;
	}

	function closeEditDialog() {
		if (editSubmitting) return;
		editRecord = null;
		editError = '';
	}

	async function saveEditDialog() {
		if (!editRecord || editSubmitting) return;
		const ownerText = editOwner.trim();
		if (ownerText && !/^\d+$/.test(ownerText)) {
			editError = 'Owner must be a numeric user ID or left empty.';
			return;
		}

		editSubmitting = true;
		editError = '';
		try {
			const authors = editAuthors
				.split(/\r?\n|,/)
				.map((item) => item.trim())
				.filter(Boolean);
			const result = await updateKbInput(editRecord.id, {
				title: editTitle.trim(),
				doc_no: editDocNo.trim(),
				authors,
				owner: ownerText ? Number(ownerText) : null,
				notes: editNotes,
					error_msg: editErrorMsg
			});
			records = records.map((record) => (record.id === result.record.id ? result.record : record));
			editRecord = null;
			editError = '';
		} catch (err) {
			editError = err instanceof Error ? err.message : m.kb_import_failed_to_save_input_changes();
		} finally {
			editSubmitting = false;
		}
	}

	function closeDeleteConfirm() {
		deleteConfirmRecord = null;
		deleteConfirmRecords = [];
		deleteFileToo = false;
		deleteError = '';
		deleteSubmitting = false;
	}

	async function confirmDelete() {
		if (!deleteConfirmRecord) return;
		deleteSubmitting = true;
		deleteError = '';
		try {
			for (const record of deleteConfirmRecords) {
				await deleteKbInput(record.id, deleteFileToo);
			}
			closeDeleteConfirm();
			await loadRecords();
		} catch (err) {
			deleteError = err instanceof Error ? err.message : m.kb_import_failed_to_delete_record();
		} finally {
			deleteSubmitting = false;
		}
	}

	function toggleRecordSelection(id: number) {
		selectedRecordIds = togglePageRecord(selectedRecordIds, id);
	}

	function toggleAllVisibleRecords(selectVisible: boolean) {
		selectedRecordIds = selectedPageIds(selectedRecordIds, visibleRecordIds, selectVisible);
	}

	function openBatchDeleteConfirm() {
		const selected = records.filter((record) => selectedRecordIds.has(record.id));
		if (selected.length === 0) return;
		deleteConfirmRecord = selected[0];
		deleteConfirmRecords = selected;
		deleteFileToo = false;
		deleteError = '';
		deleteSubmitting = false;
	}

	// ── Restart pipeline ──────────────────────────────────────────────────

	async function publishEvent(subject: string, payload: Record<string, unknown>) {
		const res = await fetch('/api/v1/jetstream/events', {
			method: 'POST',
			credentials: 'same-origin',
			headers: { 'Content-Type': 'application/json' },
			body: JSON.stringify({ subject, payload: JSON.stringify(payload) })
		});
		if (!res.ok) {
			const body = await res.json().catch(() => null);
			throw new Error(body?.error_msg ?? body?.message ?? m.kb_import_request_failed({ status: res.status }));
		}
	}

	async function processInputs(selectedOnly = false, failedOnly = false) {
		if (processingParsed) return;
		if (selectedStoreId() == null) return;
		if (selectedOnly && selectedRecordIds.size === 0) return;
		const anchor = processMenuButton.getBoundingClientRect();
		processingParsed = true;
		showProcessParsedMenu = false;
		processParsedMessage = null;
		let queued = 0;
		let failed = 0;
		try {
			const chosen = selectedOnly ? new Set(selectedRecordIds) : null;
			const matching = await listAllKbInputOrigins({
				...currentFilterParams(),
				...(failedOnly ? { failedProcessorsOnly: true } : {})
			});
			const targets = chosen ? matching.filter(({ id }) => chosen.has(id)) : matching;
			let inputs: Array<Pick<KbInputRecord, 'id' | 'doc_origin'> & { converted_after_parse: boolean }> = [];
			if (!failedOnly) {
				for (let offset = 0; offset < targets.length; offset += 5000) {
					const ids = targets.slice(offset, offset + 5000).map(({ id }) => id);
					const query = `?ids=${encodeURIComponent(ids.join(','))}`;
					const response = await fetch(`/api/v1/kb/inputs/process-parsed${query}`, { credentials: 'same-origin' });
					const result = await response.json().catch(() => null);
					if (!response.ok) throw new Error(result?.error_msg ?? m.kb_import_request_failed({ status: response.status }));
					inputs.push(...(result?.inputs ?? []));
				}
				inputs = inputs.filter((input) => input.doc_origin !== 'remote' || input.converted_after_parse);
			}
			const candidates = failedOnly ? targets : inputs;
			const remoteCount = candidates.filter((input) => input.doc_origin === 'remote').length;
			const decision = remoteCount > 0
				? await remoteConfirmation.ask(anchor, candidates.length, remoteCount)
				: 'skip';
			if (decision === 'cancel') return;
			const included = candidates.filter((input) => input.doc_origin !== 'remote' || decision === 'include');
			if (!included.length && remoteCount > 0) return;
			const includedIds = new Set(included.map(({ id }) => id));
			inputs = inputs.filter(({ id }) => includedIds.has(id));
			if (failedOnly) {
				for (const remote of [false, true]) {
					const batch = included.filter((input) => (input.doc_origin === 'remote') === remote);
					for (let offset = 0; offset < batch.length; offset += 5000) {
						const ids = batch.slice(offset, offset + 5000).map(({ id }) => String(id));
						try {
							await publishEvent('kb.pdf.start-doc-processing', {
								record_ids: ids,
								'failed-proc-only': true,
								force: true,
								start_reason: 'kb_import',
								...(remote ? { allow_remote_doc: true } : {})
							});
							queued += ids.length;
						} catch {
							failed += ids.length;
						}
					}
				}
			}
			let conversionQueued = 0;
			let processingQueued = 0;
			for (const input of inputs) {
				try {
					if (input.converted_after_parse) {
						await publishEvent('kb.pdf.start-doc-processing', {
							record_id: String(input.id),
							force: true,
							start_reason: 'kb_import',
							...(input.doc_origin === 'remote' ? { allow_remote_doc: true } : {})
						});
						processingQueued++;
					} else {
						await publishEvent('kb.pdf.parsed', {
							record_id: String(input.id),
							type: 'pdf',
							status: 'success',
							force: true,
							start_reason: 'kb_import'
						});
						conversionQueued++;
					}
					queued++;
				} catch {
					failed++;
				}
			}
			processParsedMessage = {
				kind: failed > 0 ? 'error' : 'success',
				text: failedOnly
					? (included.length === 0 ? m.kb_import_no_failed_operations_match() : m.kb_import_queued_failed_retries({ queued, total: included.length }) + (failed > 0 ? m.kb_import_failed_suffix({ failed }) : ''))
					: (inputs.length === 0
						? m.kb_import_no_parsed_inputs_are_ready()
						: m.kb_import_queued_parsed_inputs({ queued, total: inputs.length, conversionQueued, processingQueued }) + (failed > 0 ? m.kb_import_failed_suffix({ failed }) : ''))
			};
		} catch (err) {
			processParsedMessage = {
				kind: 'error',
				text: err instanceof Error
					? err.message + (queued > 0 ? m.kb_import_already_queued_suffix({ queued }) : '')
					: m.kb_import_failed_to_process_parsed_inputs()
			};
		} finally {
			processingParsed = false;
			if (queued > 0) loadRecords();
		}
	}


	async function doLaunch(
		record: KbInputRecord,
		procs: Record<string, boolean>,
		reParse: boolean,
		reConvert: boolean,
		allowRemote: boolean
	) {
		const chosen = selectableProcessorIds.filter((p) => procs[p]);
		if (!allowRemote && reParse) {
			await publishEvent('kb.pdf.staged', { record_id: String(record.id), type: record.type ?? 'pdf', status: 'success', force: true, convert: reConvert, operation: chosen, start_reason: 'kb_import' });
			return;
		}
		if (!allowRemote && reConvert) {
			const payload: Record<string, unknown> = {
				record_id: String(record.id),
				type: 'pdf',
				status: 'success',
				force: true,
				start_reason: 'kb_import'
			};
			if (record.user_id?.trim()) payload.user_id = record.user_id.trim();
			payload.operation = chosen;
			await publishEvent('kb.pdf.parsed', payload);
			return;
		}
		const payload: Record<string, unknown> = { record_id: String(record.id), force: true, start_reason: 'kb_import' };
		payload.operation = chosen;
		if (allowRemote) payload.allow_remote_doc = true;
		await publishEvent('kb.pdf.start-doc-processing', payload);
	}

	function getDefaultRestartProcessors(record: KbInputRecord): Record<string, boolean> {
		return defaultRestartProcessorSelection(record, selectableProcessorIds);
	}

	function openRestart(record: KbInputRecord) {
		restartTarget = record;
		restartProcessors = getDefaultRestartProcessors(record);
		restartParseFile = false;
		restartConvert = false;
		restartError = '';
		showRestartDialog = true;
	}

	async function confirmRestart(event: MouseEvent) {
		const target = restartTarget;
		if (!target || restarting) return;
		const anchor = (event.currentTarget as HTMLButtonElement).getBoundingClientRect();
		restarting = true;
		restartError = '';
		try {
			const remote = target.doc_origin === 'remote';
			if (remote && await remoteConfirmation.ask(anchor, 1, 1) !== 'include') return;
			await doLaunch(target, restartProcessors, restartParseFile, restartConvert, remote);
			showRestartDialog = false;
			restartTarget = null;
			restartToast = { kind: 'success', msg: m.kb_import_restart_triggered() };
			setTimeout(() => { restartToast = null; }, 4000);
		} catch (err) {
			restartError = err instanceof Error ? err.message : m.kb_import_restart_failed();
		} finally {
			restarting = false;
		}
	}

	function allRestartSelected(): boolean {
		return selectableProcessorIds.every((p) => restartProcessors[p]);
	}

	function toggleAllRestart() {
		const next = !allRestartSelected();
		restartProcessors = Object.fromEntries(selectableProcessorIds.map((p) => [p, next]));
	}

	let pageJumpInput = $state('1');

	$effect(() => {
		pageJumpInput = String(page);
	});

	function prevPage() {
		if (page <= 1) return;
		page -= 1;
		loadRecords();
	}

	function nextPage() {
		if (page >= totalPages) return;
		page += 1;
		loadRecords();
	}

	function goToPage(target: number) {
		const clamped = Math.max(1, Math.min(totalPages, target));
		if (clamped === page) return;
		page = clamped;
		loadRecords();
	}

	function jumpToPage() {
		const parsed = parseInt(pageJumpInput, 10);
		if (!Number.isFinite(parsed)) {
			pageJumpInput = String(page);
			return;
		}
		goToPage(parsed);
	}

	function changePageSize(newSize: number) {
		pageSize = newSize;
		page = 1;
		loadRecords();
	}

	let visiblePageNumbers = $derived.by(() => {
		const delta = 2;
		const pages: Array<number | null> = [];
		const left = Math.max(1, page - delta);
		const right = Math.min(totalPages, page + delta);

		if (left > 1) {
			pages.push(1);
			if (left > 2) pages.push(null);
		}
		for (let i = left; i <= right; i++) pages.push(i);
		if (right < totalPages) {
			if (right < totalPages - 1) pages.push(null);
			pages.push(totalPages);
		}
		return pages;
	});

	let recordRangeStart = $derived((page - 1) * pageSize + 1);
	let recordRangeEnd = $derived(Math.min(page * pageSize, total));

	type FlatRow = { key: string; value: string | null; depth: number };

	function tryParseJsonLike(v: unknown): unknown {
		if (typeof v !== 'string') return v;
		const t = v.trim();
		if ((t.startsWith('{') && t.endsWith('}')) || (t.startsWith('[') && t.endsWith(']'))) {
			try { return JSON.parse(t); } catch { /* noop */ }
		}
		return v;
	}

	function flattenNestedForDisplay(obj: unknown, depth = 0): FlatRow[] {
		const rows: FlatRow[] = [];
		if (obj === null || obj === undefined || typeof obj !== 'object') return rows;
		const entries: Array<[string, unknown]> = Array.isArray(obj)
			? (obj as unknown[]).map((v, i) => [`[${i}]`, v] as [string, unknown])
			: Object.entries(obj as Record<string, unknown>);
		for (const [k, v] of entries) {
			const parsed = tryParseJsonLike(v);
			if (parsed !== null && parsed !== undefined && typeof parsed === 'object') {
				const isArr = Array.isArray(parsed);
				const len = isArr ? (parsed as unknown[]).length : Object.keys(parsed as object).length;
				if (len === 0) {
					rows.push({ key: k, value: isArr ? '[]' : '{}', depth });
				} else if (isArr && (parsed as unknown[]).every(item => item === null || typeof item !== 'object')) {
					rows.push({ key: k, value: (parsed as unknown[]).map(item => item === null ? 'null' : String(item)).join(', '), depth });
				} else {
					rows.push({ key: k, value: null, depth });
					rows.push(...flattenNestedForDisplay(parsed, depth + 1));
				}
			} else {
				rows.push({ key: k, value: v === null || v === undefined ? '—' : String(v).trim() || '—', depth });
			}
		}
		return rows;
	}

	let statusDialogDocMeta = $derived.by((): FlatRow[] => {
		if (!statusDialogRecord) return [];
		const rec = statusDialogRecord as Record<string, unknown>;
		let meta: unknown = rec.doc_metadata;
		if (typeof meta === 'string') {
			try { meta = JSON.parse(meta); } catch { return []; }
		}
		if (!meta || typeof meta !== 'object' || Array.isArray(meta)) return [];
		return flattenNestedForDisplay(meta);
	});

	let statusDialogRecordRows = $derived.by((): FlatRow[] => {
		if (!statusDialogRecord) return [];
		const filtered: Record<string, unknown> = {};
		for (const [k, v] of Object.entries(statusDialogRecord as Record<string, unknown>)) {
			if (k !== 'status' && k !== 'doc_metadata') filtered[k] = v;
		}
		return flattenNestedForDisplay(filtered);
	});

	let lastLoadedStoreId: number | null | undefined = undefined;

	$effect(() => {
		const storeId = selectedStoreId();
		if (storeId === lastLoadedStoreId) return;
		lastLoadedStoreId = storeId;
		untrack(() => {
			page = 1;
			void loadRecords();
		});
	});

	$effect(() => {
		if (!autoRefreshMs) return;
		const id = setInterval(() => loadRecords(), autoRefreshMs);
		return () => clearInterval(id);
	});

	onMount(() => {
		try {
			const savedWidths: unknown = JSON.parse(localStorage.getItem(columnWidthsKey) ?? 'null');
			if (Array.isArray(savedWidths) && savedWidths.length === defaultColumnWidths.length && savedWidths.every((width) => typeof width === 'number' && Number.isFinite(width))) {
				columnWidths = savedWidths.map((width, index) => Math.max(index === 0 ? 32 : 48, width));
			}
		} catch {
			// Ignore invalid saved widths and use the defaults.
		}
		loadUsers();
		listKnowledgeStores()
			.then((result) => {
				knowledgeStores = result.results ?? [];
			})
			.catch(() => {
				// Without the store list the pickers show store IDs only.
			});
		getKbFrontendConfig()
			.then((cfg) => {
				requiredProcessors = cfg.required_processors ?? [];
                if (!uploadModeChanged) uploadProcessingMode = cfg.default_processing_mode ?? 'auto_offpeak';
                pendingFilesProcessingMode = cfg.default_processing_mode ?? 'auto_offpeak';
			})
			.catch(() => {
				// Keep defaults on failure
			});
		listPendingFiles()
			.then(() => {
				pendingFilesVisible = true;
			})
			.catch(() => {
				// Non-admin (401/403) or the endpoint is unreachable -- either
				// way, keep the button hidden.
			});
	});

	async function openPendingFilesDialog() {
		pendingFilesLaunchError = '';
		pendingFilesLoading = true;
		try {
			const result = await listPendingFiles();
			if (result.files.length === 0) {
				pendingFilesEmptyDialogOpen = true;
				return;
			}
			pendingFilesList = result.files;
			pendingFilesSelected = new Set();
			pendingFilesError = '';
			pendingFilesResults = [];
			pendingStoreIds = knowledgeStoreState.activeStore ? [knowledgeStoreState.activeStore.id] : [];
			pendingFilesDialogOpen = true;
		} catch (err) {
			pendingFilesLaunchError = err instanceof Error ? err.message : m.kb_import_failed_to_list_pending_files();
		} finally {
			pendingFilesLoading = false;
		}
	}

	function closePendingFilesDialog() {
		pendingFilesDialogOpen = false;
		pendingFilesSubmitting = false;
		pendingFilesError = '';
	}

	function togglePendingFileSelection(pendingName: string) {
		const next = new Set(pendingFilesSelected);
		if (next.has(pendingName)) {
			next.delete(pendingName);
		} else {
			next.add(pendingName);
		}
		pendingFilesSelected = next;
	}

	async function refreshPendingFilesList() {
		try {
			const result = await listPendingFiles();
			pendingFilesList = result.files;
			const stillPending = new Set(result.files.map((f) => f.pending_name));
			pendingFilesSelected = new Set([...pendingFilesSelected].filter((name) => stillPending.has(name)));
		} catch {
			// Keep the current (possibly stale) list if the refresh itself fails.
		}
	}

	async function submitClaimPendingFiles() {
		pendingFilesError = '';
		const activeStore = knowledgeStoreState.activeStore;
		if (!activeStore) {
			pendingFilesError = m.kb_import_no_active_knowledge_store_is();
			return;
		}
		if (pendingFilesSelected.size === 0) {
			pendingFilesError = m.kb_import_pick_at_least_one_pending();
			return;
		}

		pendingFilesSubmitting = true;
		try {
			const response = await claimPendingFiles({
				filenames: [...pendingFilesSelected],
				processing_mode: pendingFilesProcessingMode,
				parser_name: pendingFilesParserName,
				knowledge_store_ids: pendingStoreIds.map(Number),
			});
			pendingFilesResults = response.results;

			const hadFailure = response.results.some((r) => !r.status);
			if (hadFailure) {
				await refreshPendingFilesList();
			} else {
				closePendingFilesDialog();
				page = 1;
				await loadRecords();
			}
		} catch (err) {
			pendingFilesError = err instanceof Error ? err.message : m.kb_import_failed_to_claim_pending_files();
		} finally {
			pendingFilesSubmitting = false;
		}
	}

	$effect(() => {
		if (!statusDialogOpen || !statusDialogRawJsonEl) {
			return;
		}

		const node = statusDialogRawJsonEl;
		const resizeObserver =
			typeof ResizeObserver === 'undefined'
				? null
				: new ResizeObserver(() => {
						updateStatusDialogOverflow();
					});

		resizeObserver?.observe(node);
		updateStatusDialogOverflow();

		return () => {
			resizeObserver?.disconnect();
		};
	});
</script>

<div class="kb-import-root" style="background:{pageBg};">
	<div
		class="rounded-xl p-6 kb-import-header"
		style="background:{cardBg}; border:1px solid {borderColor};"
	>
		<div class="flex items-start justify-between gap-4">
			<div>
				<h2 style="font-size:20px; font-weight:600; color:{textPrimary}; margin-bottom:6px;">{m.kb_import_import_inputs()}</h2>
				<p style="font-size:14px; color:{textSecondary};">
					{m.kb_import_browse_and_filter_knowledge_system()}
				</p>
			</div>
			<div class="flex items-center gap-2">
				{#if selectedRecordIds.size > 0}
					<button
						onclick={openBatchDeleteConfirm}
						disabled={loading}
						style="height:38px; padding:0 14px; border:1px solid rgba(239,68,68,0.4); border-radius:10px; background:rgba(239,68,68,0.1); color:#ef4444; font-size:13px; font-weight:600; cursor:pointer; white-space:nowrap; opacity:{loading ? 0.6 : 1};"
					>
						{m.kb_import_delete({ selectedRecordIdsCount: selectedRecordIds.size })}
					</button>
				{/if}
				<button
					onclick={() => loadRecords()}
					disabled={loading}
					style="display:inline-flex; align-items:center; gap:6px; height:38px; padding:0 14px; border:1px solid {borderColor}; border-radius:10px; background:{surface2}; color:{textPrimary}; font-size:13px; font-weight:600; cursor:pointer; white-space:nowrap; opacity:{loading ? 0.6 : 1};"
				>
					<RefreshCwIcon class="h-3.5 w-3.5" />
					{m.kb_import_refresh()}
				</button>
				<div style="position:relative;">
					<button
						type="button"
						bind:this={processMenuButton}
						onclick={() => { showProcessParsedMenu = !showProcessParsedMenu; }}
						disabled={processingParsed}
						aria-haspopup="menu"
						aria-expanded={showProcessParsedMenu}
						style="height:38px; padding:0 14px; border:1px solid {borderColor}; border-radius:10px; background:{surface2}; color:{textPrimary}; font-size:13px; font-weight:600; cursor:pointer; white-space:nowrap; opacity:{processingParsed ? 0.6 : 1};"
					>
						{processingParsed ? m.kb_import_processing() : m.kb_import_continue_process()} ▾
					</button>
					{#if showProcessParsedMenu}
						<div role="menu" style="position:absolute; z-index:30; top:calc(100% + 6px); right:0; min-width:210px; padding:4px; border:1px solid {borderColor}; border-radius:8px; background:{cardBg}; box-shadow:0 12px 28px rgba(0,0,0,0.28);">
							<button
								type="button"
								role="menuitem"
								onclick={() => processInputs(false, false)}
								style="display:block; width:100%; padding:9px 10px; border:0; border-radius:5px; background:transparent; color:{textPrimary}; text-align:left; font-size:13px; cursor:pointer; white-space:nowrap;"
							>{m.kb_import_process_parsed_all()}</button>
							<span title={selectedRecordIds.size === 0 ? m.kb_import_select_the_records_you_want() : ''} style="display:block;">
								<button
									type="button"
									role="menuitem"
									onclick={() => processInputs(true, false)}
									disabled={selectedRecordIds.size === 0 || processingParsed}
									aria-disabled={selectedRecordIds.size === 0 || processingParsed}
									style="display:block; width:100%; padding:9px 10px; border:0; border-radius:5px; background:transparent; color:{selectedRecordIds.size === 0 ? textMuted : textPrimary}; text-align:left; font-size:13px; cursor:{selectedRecordIds.size === 0 ? 'not-allowed' : 'pointer'}; white-space:nowrap; opacity:{selectedRecordIds.size === 0 ? 0.55 : 1};"
								>{m.kb_import_process_parsed_selected()}</button>
							</span>
							<button
								type="button"
								role="menuitem"
								onclick={() => processInputs(false, true)}
								style="display:block; width:100%; padding:9px 10px; border:0; border-radius:5px; background:transparent; color:{textPrimary}; text-align:left; font-size:13px; cursor:pointer; white-space:nowrap;"
							>{m.kb_import_process_failed_all()}</button>
							<span title={selectedRecordIds.size === 0 ? m.kb_import_select_the_records_you_want() : ''} style="display:block;">
								<button
									type="button"
									role="menuitem"
									onclick={() => processInputs(true, true)}
									disabled={selectedRecordIds.size === 0 || processingParsed}
									aria-disabled={selectedRecordIds.size === 0 || processingParsed}
									style="display:block; width:100%; padding:9px 10px; border:0; border-radius:5px; background:transparent; color:{selectedRecordIds.size === 0 ? textMuted : textPrimary}; text-align:left; font-size:13px; cursor:{selectedRecordIds.size === 0 ? 'not-allowed' : 'pointer'}; white-space:nowrap; opacity:{selectedRecordIds.size === 0 ? 0.55 : 1};"
								>{m.kb_import_process_failed_selected()}</button>
							</span>
						</div>
					{/if}
				</div>
				<select
					value={autoRefreshMs}
					onchange={(e) => { autoRefreshMs = Number((e.currentTarget as HTMLSelectElement).value); }}
					style="height:38px; padding:0 10px; border:1px solid {borderColor}; border-radius:10px; background:{surface2}; color:{textPrimary}; font-size:13px; font-weight:600; cursor:pointer;"
				>
					{#each autoRefreshOptions as option}
						<option value={option.value}>{option.label}</option>
					{/each}
				</select>
				<select
					bind:value={uploadProcessingMode}
                    onchange={() => { uploadModeChanged = true; }}
					aria-label={m.kb_import_auto_process()}
					title={m.kb_import_auto_process()}
					style="height:38px; padding:0 10px; border:1px solid {borderColor}; border-radius:10px; background:{surface2}; color:{textPrimary}; font-size:13px; font-weight:600; cursor:pointer;"
				>
					<option value="auto_offpeak">{m.kb_import_auto_off_peak_only()}</option>
					<option value="auto">{m.kb_import_auto()}</option>
					<option value="upload_only">{m.kb_import_upload_files_only()}</option>
					<option value="pdf_parsing">{m.kb_import_pdf_parsing()}</option>
				</select>
				<button
					onclick={() => { searchOpen = true; }}
					style="height:38px; padding:0 14px; border:1px solid {borderColor}; border-radius:10px; background:{surface2}; color:{textPrimary}; font-size:13px; font-weight:600; cursor:pointer; white-space:nowrap;"
				>
					{m.kb_import_search()}
				</button>
				<button
					onclick={resetSearch}
					disabled={loading}
					style="height:38px; padding:0 14px; border:1px solid {borderColor}; border-radius:10px; background:{surface2}; color:{textPrimary}; font-size:13px; font-weight:600; cursor:pointer; white-space:nowrap; opacity:{loading ? 0.6 : 1};"
				>
					{m.kb_import_reset_search()}
				</button>
				<div style="position:relative;">
					<button
						type="button"
						onclick={() => { showQuickFiltersMenu = !showQuickFiltersMenu; }}
						disabled={loading}
						aria-haspopup="menu"
						aria-expanded={showQuickFiltersMenu}
						style="height:38px; padding:0 14px; border:1px solid {quickFilter !== 'none' ? accent + '40' : borderColor}; border-radius:10px; background:{quickFilter !== 'none' ? accentTint : surface2}; color:{quickFilter !== 'none' ? accent : textPrimary}; font-size:13px; font-weight:600; cursor:pointer; white-space:nowrap; opacity:{loading ? 0.6 : 1};"
					>
						{m.kb_import_quick_filters()}
					</button>
					{#if showQuickFiltersMenu}
						<div role="menu" style="position:absolute; z-index:30; top:calc(100% + 6px); right:0; min-width:210px; padding:4px; border:1px solid {borderColor}; border-radius:8px; background:{cardBg}; box-shadow:0 12px 28px rgba(0,0,0,0.28);">
							<button type="button" role="menuitem" onclick={() => setQuickFilter('failed')} style="display:block; width:100%; padding:9px 10px; border:0; border-radius:5px; background:{quickFilter === 'failed' ? accentTint : 'transparent'}; color:{textPrimary}; text-align:left; font-size:13px; cursor:pointer; white-space:nowrap;">{m.kb_import_show_failed()}</button>
							<button type="button" role="menuitem" onclick={() => setQuickFilter('no_doc_processors')} style="display:block; width:100%; padding:9px 10px; border:0; border-radius:5px; background:{quickFilter === 'no_doc_processors' ? accentTint : 'transparent'}; color:{textPrimary}; text-align:left; font-size:13px; cursor:pointer; white-space:nowrap;">{m.kb_import_show_no_doc_processors()}</button>
							{#if quickFilter !== 'none'}
								<button type="button" role="menuitem" onclick={() => setQuickFilter('none')} style="display:block; width:100%; padding:9px 10px; border:0; border-radius:5px; background:transparent; color:{textSecondary}; text-align:left; font-size:13px; cursor:pointer; white-space:nowrap;">{m.kb_import_clear_quick_filter()}</button>
							{/if}
						</div>
					{/if}
				</div>
				<button
					onclick={openUploadDialog}
					style="height:38px; padding:0 14px; border:none; border-radius:10px; background:{accent}; color:white; font-size:13px; font-weight:600; cursor:pointer; white-space:nowrap;"
				>
					{m.kb_import_upload_files()}
				</button>
				{#if pendingFilesVisible}
					<button
						onclick={openPendingFilesDialog}
						disabled={pendingFilesLoading}
						style="height:38px; padding:0 14px; border:1px solid {borderColor}; border-radius:10px; background:{surface2}; color:{textPrimary}; font-size:13px; font-weight:600; cursor:pointer; white-space:nowrap; opacity:{pendingFilesLoading ? 0.65 : 1};"
					>
						{pendingFilesLoading ? m.kb_import_checking() : m.kb_import_pending_files()}
					</button>
				{/if}
			</div>
		</div>
		{#if uploadLaunchError}
			<div style="margin-top:10px; font-size:12px; color:#ef4444;">{uploadLaunchError}</div>
		{/if}
		{#if uploadNotice}
			<div style="margin-top:10px; font-size:12px; color:{textSecondary};">{uploadNotice}</div>
		{/if}
		{#if pendingFilesLaunchError}
			<div style="margin-top:10px; font-size:12px; color:#ef4444;">{pendingFilesLaunchError}</div>
		{/if}
		{#if loading}
			<div style="margin-top:10px; font-size:12px; color:{textMuted};">{m.kb_import_loading()}</div>
		{/if}
		{#if error}
			<div style="margin-top:10px; font-size:12px; color:#ef4444;">{error}</div>
		{/if}
	</div>

	<div
		class="rounded-xl px-5 py-4 kb-import-filter-block"
		style="background:{cardBg}; border:1px solid {borderColor};"
	>
		<div class="kb-import-filter-grid">
			<label class="kb-import-filter-field">
				<span class="kb-import-filter-label" style="color:{textSecondary};">{m.kb_import_id_column()}</span>
				<input type="text" bind:value={idFilter} onchange={reloadFromHeaderFilter} placeholder={m.kb_import_id_column()} aria-label={m.kb_import_filter_column({ label: m.kb_import_id_column() })} style={headerFilterStyle} />
			</label>
			<label class="kb-import-filter-field">
				<span class="kb-import-filter-label" style="color:{textSecondary};">{m.kb_import_user()}</span>
				<input type="text" bind:value={userFilter} onchange={reloadFromHeaderFilter} placeholder={m.kb_import_user()} aria-label={m.kb_import_filter_column({ label: m.kb_import_user() })} style={headerFilterStyle} />
			</label>
			<label class="kb-import-filter-field">
				<span class="kb-import-filter-label" style="color:{textSecondary};">{m.kb_import_title()}</span>
				<input type="text" bind:value={title} onchange={reloadFromHeaderFilter} placeholder={m.kb_import_title()} aria-label={m.kb_import_filter_column({ label: m.kb_import_title() })} style={headerFilterStyle} />
			</label>
			<label class="kb-import-filter-field">
				<span class="kb-import-filter-label" style="color:{textSecondary};">{m.kb_import_doc_no()}</span>
				<input type="text" bind:value={docNo} onchange={reloadFromHeaderFilter} placeholder={m.kb_import_doc_no()} aria-label={m.kb_import_filter_column({ label: m.kb_import_doc_no() })} style={headerFilterStyle} />
			</label>
			<label class="kb-import-filter-field">
				<span class="kb-import-filter-label" style="color:{textSecondary};">{m.kb_import_type()}</span>
				<select bind:value={docType} onchange={reloadFromHeaderFilter} aria-label={m.kb_import_filter_column({ label: m.kb_import_type() })} style={headerFilterStyle}>
					<option value="all">{m.kb_import_all()}</option>
					{#each docTypeOptions.filter((option) => option !== 'all') as option}
						<option value={option}>{option}</option>
					{/each}
				</select>
			</label>
			<label class="kb-import-filter-field">
				<span class="kb-import-filter-label" style="color:{textSecondary};">{m.kb_import_file_name()}</span>
				<input type="text" bind:value={fileName} onchange={reloadFromHeaderFilter} placeholder={m.kb_import_file_name()} aria-label={m.kb_import_filter_column({ label: m.kb_import_file_name() })} style={headerFilterStyle} />
			</label>
			<label class="kb-import-filter-field">
				<span class="kb-import-filter-label" style="color:{textSecondary};">{m.kb_import_status()}</span>
				<input type="text" bind:value={statusFilter} onchange={reloadFromHeaderFilter} placeholder={m.kb_import_status()} aria-label={m.kb_import_filter_column({ label: m.kb_import_status() })} style={headerFilterStyle} />
			</label>
			<label class="kb-import-filter-field">
				<span class="kb-import-filter-label" style="color:{textSecondary};">{m.kb_import_process_mode()}</span>
				<select bind:value={processingModeFilter} onchange={reloadFromHeaderFilter} aria-label={m.kb_import_filter_column({ label: m.kb_import_process_mode() })} style={headerFilterStyle}>
					<option value="">{m.kb_import_all()}</option>
					<option value="auto_offpeak">{m.kb_import_auto_off_peak_only()}</option>
					<option value="auto">{m.kb_import_auto()}</option>
					<option value="upload_only">{m.kb_import_upload_files_only()}</option>
					<option value="pdf_parsing">{m.kb_import_pdf_parsing()}</option>
				</select>
			</label>
			<div class="kb-import-filter-field kb-import-filter-field-wide">
				<span class="kb-import-filter-label" style="color:{textSecondary};">{m.kb_import_create_time()}</span>
				<div class="kb-import-filter-range">
					<input type="datetime-local" bind:value={startTime} onchange={reloadFromHeaderFilter} aria-label={m.kb_import_filter_from({ label: m.kb_import_create_time() })} style={headerFilterStyle} />
					<input type="datetime-local" bind:value={endTime} onchange={reloadFromHeaderFilter} aria-label={m.kb_import_filter_to({ label: m.kb_import_create_time() })} style={headerFilterStyle} />
				</div>
			</div>
			<div class="kb-import-filter-field kb-import-filter-field-wide">
				<span class="kb-import-filter-label" style="color:{textSecondary};">{m.kb_import_modify_time()}</span>
				<div class="kb-import-filter-range">
					<input type="datetime-local" bind:value={modifyStartTime} onchange={reloadFromHeaderFilter} aria-label={m.kb_import_filter_from({ label: m.kb_import_modify_time() })} style={headerFilterStyle} />
					<input type="datetime-local" bind:value={modifyEndTime} onchange={reloadFromHeaderFilter} aria-label={m.kb_import_filter_to({ label: m.kb_import_modify_time() })} style={headerFilterStyle} />
				</div>
			</div>
		</div>
	</div>

	<div
		class="rounded-xl overflow-hidden kb-import-table-card"
		style="background:{cardBg}; border:1px solid {borderColor};"
	>
		<div class="kb-import-table-scroll" style="scrollbar-width:thin; scrollbar-color:{borderColor} transparent;">
			{#snippet sortHead(label: string, field: string, columnIndex: number)}
				<th class="cell head resizable-head">
					<button
						type="button"
						onclick={() => toggleSort(field)}
						title={m.kb_import_sort_by({ label })}
						style="display:inline-flex; align-items:center; gap:4px; background:none; border:none; padding:0; margin:0; font:inherit; color:inherit; cursor:pointer; white-space:nowrap;"
					>
						<span class="sort-label">{label}</span>
						<span aria-hidden="true" style="color:{sortField === field ? accent : textMuted}; font-size:10px;">{sortField === field ? (sortDir === 'asc' ? '▲' : '▼') : '↕'}</span>
					</button>
					<button class="column-resizer" style="color:{borderColor};" type="button" aria-label={m.kb_import_resize_column({ label })} onpointerdown={(event) => startColumnResize(event, columnIndex)} onkeydown={(event) => { if (event.key === 'ArrowLeft') { event.preventDefault(); resizeColumnByKey(columnIndex, -16); } else if (event.key === 'ArrowRight') { event.preventDefault(); resizeColumnByKey(columnIndex, 16); } }}></button>
				</th>
			{/snippet}
			<table style="min-width:{columnWidths.reduce((total, width) => total + width, 0)}px; width:100%; border-collapse:collapse; table-layout:fixed;">
				<colgroup>
					{#each columnWidths as width, index (index)}<col style="width:{width}px;" />{/each}
				</colgroup>
				<thead style="background:{pageBg};">
					<tr>
						<th class="cell head resizable-head" style="text-align:center;">
							<input
								type="checkbox"
								checked={allVisibleSelected}
								disabled={records.length === 0 || loading}
								onchange={(event) => toggleAllVisibleRecords((event.currentTarget as HTMLInputElement).checked)}
								aria-label={m.kb_import_select_all_records_on_this()}
								style="width:14px; height:14px; accent-color:{accent}; cursor:pointer;"
							/>
							<button class="column-resizer" style="color:{borderColor};" type="button" aria-label={m.kb_import_resize_column({ label: m.kb_import_select_all_records_on_this() })} onpointerdown={(event) => startColumnResize(event, 0)} onkeydown={(event) => { if (event.key === 'ArrowLeft') { event.preventDefault(); resizeColumnByKey(0, -16); } else if (event.key === 'ArrowRight') { event.preventDefault(); resizeColumnByKey(0, 16); } }}></button>
						</th>
						{@render sortHead('ID', 'id', 1)}
						<th class="cell head resizable-head">{m.kb_import_user()}<button class="column-resizer" style="color:{borderColor};" type="button" aria-label={m.kb_import_resize_column({ label: m.kb_import_user() })} onpointerdown={(event) => startColumnResize(event, 2)} onkeydown={(event) => { if (event.key === 'ArrowLeft') { event.preventDefault(); resizeColumnByKey(2, -16); } else if (event.key === 'ArrowRight') { event.preventDefault(); resizeColumnByKey(2, 16); } }}></button></th>
						{@render sortHead('Title', 'title', 3)}
						{@render sortHead('Doc No', 'doc_no', 4)}
						{@render sortHead('Type', 'type', 5)}
						{@render sortHead('File Name', 'file_name', 6)}
						<th class="cell head resizable-head">{m.kb_import_status()}<button class="column-resizer" style="color:{borderColor};" type="button" aria-label={m.kb_import_resize_column({ label: m.kb_import_status() })} onpointerdown={(event) => startColumnResize(event, 7)} onkeydown={(event) => { if (event.key === 'ArrowLeft') { event.preventDefault(); resizeColumnByKey(7, -16); } else if (event.key === 'ArrowRight') { event.preventDefault(); resizeColumnByKey(7, 16); } }}></button></th>
						<th class="cell head resizable-head">{m.kb_import_process_mode()}<button class="column-resizer" style="color:{borderColor};" type="button" aria-label={m.kb_import_resize_column({ label: m.kb_import_process_mode() })} onpointerdown={(event) => startColumnResize(event, 8)} onkeydown={(event) => { if (event.key === 'ArrowLeft') { event.preventDefault(); resizeColumnByKey(8, -16); } else if (event.key === 'ArrowRight') { event.preventDefault(); resizeColumnByKey(8, 16); } }}></button></th>
						{@render sortHead('Create Time', 'create_time', 9)}
						{@render sortHead('Modify Time', 'modify_time', 10)}
						<th class="cell head resizable-head">{m.kb_import_actions()}<button class="column-resizer" style="color:{borderColor};" type="button" aria-label={m.kb_import_resize_column({ label: m.kb_import_actions() })} onpointerdown={(event) => startColumnResize(event, 11)} onkeydown={(event) => { if (event.key === 'ArrowLeft') { event.preventDefault(); resizeColumnByKey(11, -16); } else if (event.key === 'ArrowRight') { event.preventDefault(); resizeColumnByKey(11, 16); } }}></button></th>
					</tr>
				</thead>
				<tbody>
					{#if !loading && records.length === 0}
						<tr>
						<td class="cell" colspan={12} style="text-align:center; color:{textMuted};">{m.kb_import_no_records()}</td>
						</tr>
					{:else}
						{#each records as record (record.id)}
							{@const statusSummary = formatInputStatus(record.status, { 'docx-rerouted': m.kb_import_converted_pdf_queued() })}
							<tr style="border-top:1px solid {borderColor};">
								<td class="cell" style="text-align:center;">
									<input
										type="checkbox"
										checked={selectedRecordIds.has(record.id)}
										onchange={() => toggleRecordSelection(record.id)}
										aria-label={m.kb_import_select_record({ id: record.id })}
										style="width:14px; height:14px; accent-color:{accent}; cursor:pointer;"
									/>
								</td>
								<td class="cell" style="color:{textSecondary};">{record.id}</td>
								<td class="cell user-cell" title={userDisplayValue(record)} style="color:{textPrimary};">
									<span class="ellipsis-cell">{userDisplayValue(record)}</span>
								</td>
								<td class="cell title-cell" title={record.title ?? '-'} style="color:{textPrimary};">
									<span class="ellipsis-cell">{record.title ?? '-'}</span>
								</td>
								<td class="cell" style="color:{textPrimary};">{record.doc_no ?? '-'}</td>
								<td class="cell" style="color:{textPrimary};">
									{record.type}
									{#if record.doc_origin === 'remote'}
										<span class="remote-tag">{m.doc_origin_remote()}</span>
									{/if}
								</td>
								<td class="cell file-name-cell" title={record.file_name ?? '-'} style="color:{textPrimary};">
									<span class="ellipsis-cell">
										{#if recordFileKind(record) === 'typst' && (record.file_name ?? '').trim()}
											<button
												type="button"
												onclick={() => (typstViewerRecord = record)}
												style="color:{accent}; text-decoration:underline; background:none; border:0; padding:0; font:inherit; cursor:pointer;"
											>{record.file_name}</button>
										{:else if fileLinkHref(record)}
											<a
												href={fileLinkHref(record)}
												target="_blank"
												rel="noopener noreferrer"
												style="color:{accent}; text-decoration:underline;"
											>{record.file_name}</a>
										{:else}
											{record.file_name ?? '-'}
										{/if}
									</span>
								</td>
								<td class="cell status-cell" title={statusSummary} style="color:{textPrimary};">
									<span class="ellipsis-cell">{statusSummary}</span>
								</td>
								<td class="cell process-mode-cell" style="color:{textPrimary};">{record.processing_mode ?? '-'}</td>
								<td class="cell" style="color:{textSecondary};">{formatTime(record.create_time)}</td>
								<td class="cell" style="color:{textSecondary};">{formatTime(record.modify_time)}</td>
								<td class="cell">
									<div class="flex flex-wrap items-center gap-2">
										<button
											onclick={() => openStatusDialog(record)}
											style="height:28px; padding:0 10px; border:1px solid {borderColor}; border-radius:8px; background:{surface2}; color:{textSecondary}; font-size:12px; cursor:pointer;"
										>
											{m.kb_import_view()}
										</button>
										<button
											onclick={() => openEditDialog(record)}
											style="height:28px; padding:0 10px; border:1px solid {accent}40; border-radius:8px; background:{accentTint}; color:{accent}; font-size:12px; cursor:pointer;"
										>
											{m.kb_import_edit()}
										</button>
										<button
											onclick={() => openStoresEditor(record)}
											title={recordStoreIds(record).map(storeName).join(', ')}
											aria-expanded={editingStoresFor === record.id}
											style="height:28px; padding:0 10px; border:1px solid {borderColor}; border-radius:8px; background:{surface2}; color:{textSecondary}; font-size:12px; cursor:pointer; white-space:nowrap;"
										>
											{m.kb_import_stores_count({ count: recordStoreIds(record).length })}
										</button>
										<button
											onclick={() => openRestart(record)}
											style="display:inline-flex; align-items:center; gap:4px; height:28px; padding:0 10px; border:1px solid {accent}40; border-radius:8px; background:{accentTint}; color:{accent}; font-size:12px; cursor:pointer;"
										>
											<RefreshCwIcon class="h-3.5 w-3.5" />
											{m.kb_import_restart()}
										</button>
										<button
											onclick={() => openDeleteConfirm(record)}
											style="height:28px; padding:0 10px; border:1px solid rgba(239,68,68,0.4); border-radius:8px; background:rgba(239,68,68,0.1); color:#ef4444; font-size:12px; cursor:pointer;"
										>
											{m.kb_import_delete_2()}
										</button>
									</div>
								</td>
							</tr>
							{#if editingStoresFor === record.id}
								<tr style="background:{surface2};">
									<td class="cell" colspan="12">
										<div class="flex flex-wrap items-center gap-3" style="padding:6px 0;">
											<span style="font-size:12px; color:{textMuted};">{m.kb_import_document_stores({ id: record.id })}</span>
											<ChipPicker
												options={storeChipOptions(editingStoreIds)}
												value={editingStoreIds}
												onChange={(next) => {
												const home = record.home_knowledge_store_id;
												editingStoreIds = home ? [home, ...next.filter((id) => Number(id) !== home)] : next;
											}}
												minItems={1}
												firstBadge={m.kb_import_home_store()}
												addLabel={m.kb_import_add_store()}
												{darkMode}
											/>
											<button
												onclick={() => saveRecordStores(record)}
												disabled={storesSaving}
												style="height:28px; padding:0 12px; border:1px solid {accent}40; border-radius:8px; background:{accentTint}; color:{accent}; font-size:12px; cursor:pointer;"
											>
												{storesSaving ? m.kb_import_saving_stores() : m.kb_import_save_stores()}
											</button>
											<button
												onclick={() => (editingStoresFor = null)}
												style="height:28px; padding:0 12px; border:1px solid {borderColor}; border-radius:8px; background:transparent; color:{textSecondary}; font-size:12px; cursor:pointer;"
											>
												{m.kb_import_cancel_stores()}
											</button>
										</div>
										<div style="font-size:11px; color:{textMuted};">{m.kb_import_document_stores_hint()}</div>
										{#if storesError}
											<div style="margin-top:4px; font-size:12px; color:#ef4444;">{storesError}</div>
										{/if}
									</td>
								</tr>
							{/if}
						{/each}
					{/if}
				</tbody>
			</table>
		</div>

		<div
			class="flex flex-wrap items-center justify-between gap-3 px-4 py-3"
			style="border-top:1px solid {borderColor}; background:{pageBg};"
		>
			<!-- Left: range + page size -->
			<div class="flex items-center gap-3" style="font-size:12px; color:{textMuted};">
				{#if total > 0}
					<span>
						{m.kb_import_of({ recordRangeStart, recordRangeEnd, total })}
					</span>
				{:else}
					<span>{m.kb_import_0_records()}</span>
				{/if}
				<label class="flex items-center gap-1">
					<span>{m.kb_import_per_page()}</span>
					<select
						value={pageSize}
						onchange={(e) => changePageSize(Number((e.currentTarget as HTMLSelectElement).value))}
						style="height:26px; border:1px solid {borderColor}; border-radius:6px; background:{surface2}; color:{textSecondary}; font-size:12px; padding:0 4px; cursor:pointer;"
					>
						{#each [20, 50, 100, 200, 500, 1000] as n}
							<option value={n}>{n}</option>
						{/each}
					</select>
				</label>
			</div>

			<!-- Center: page buttons -->
			<div class="flex items-center gap-1">
				<button
					onclick={prevPage}
					disabled={page <= 1 || loading}
					style="height:28px; min-width:28px; padding:0 8px; border:1px solid {borderColor}; border-radius:6px; background:{surface2}; color:{textSecondary}; font-size:12px; cursor:pointer; opacity:{page <= 1 || loading ? 0.4 : 1};"
				>‹</button>

				{#each visiblePageNumbers as p}
					{#if p === null}
						<span style="padding:0 4px; color:{textMuted}; font-size:12px;">…</span>
					{:else}
						<button
							onclick={() => goToPage(p)}
							disabled={loading}
							style="height:28px; min-width:28px; padding:0 6px; border:1px solid {p === page ? accent : borderColor}; border-radius:6px; background:{p === page ? accent + '22' : surface2}; color:{p === page ? accent : textSecondary}; font-size:12px; font-weight:{p === page ? 700 : 400}; cursor:pointer; opacity:{loading ? 0.6 : 1};"
						>{p}</button>
					{/if}
				{/each}

				<button
					onclick={nextPage}
					disabled={page >= totalPages || loading}
					style="height:28px; min-width:28px; padding:0 8px; border:1px solid {borderColor}; border-radius:6px; background:{surface2}; color:{textSecondary}; font-size:12px; cursor:pointer; opacity:{page >= totalPages || loading ? 0.4 : 1};"
				>›</button>
			</div>

			<!-- Right: jump to page -->
			<div class="flex items-center gap-1" style="font-size:12px; color:{textMuted};">
				<span>{m.kb_import_go_to()}</span>
				<input
					type="number"
					min="1"
					max={totalPages}
					bind:value={pageJumpInput}
					onkeydown={(e) => { if (e.key === 'Enter') jumpToPage(); }}
					style="width:52px; height:26px; border:1px solid {borderColor}; border-radius:6px; background:{surface2}; color:{textSecondary}; font-size:12px; padding:0 6px; text-align:center;"
				/>
				<button
					onclick={jumpToPage}
					disabled={loading}
					style="height:26px; padding:0 10px; border:1px solid {borderColor}; border-radius:6px; background:{surface2}; color:{textSecondary}; font-size:12px; cursor:pointer; opacity:{loading ? 0.5 : 1};"
				>{m.kb_import_go()}</button>
			</div>
		</div>
	</div>
</div>

<KbInputSearchDialog initialFilters={{ ...createDefaultRecordBrowserFilters(), searchDocOrigin: docOrigin }}
	scopeToActiveStore={true}
	bind:open={searchOpen}
	{darkMode}
	onSelect={applySearchFilters}
/>

{#if editRecord}
	<div
		class="fixed inset-0 z-50 flex items-center justify-center p-6"
		style="background:rgba(15,23,42,0.62);"
		onclick={closeEditDialog}
		onkeydown={(event) => { if (event.key === 'Escape') closeEditDialog(); }}
		role="button"
		tabindex="0"
	>
		<div
			class="w-full max-w-2xl rounded-xl overflow-hidden"
			style="background:{cardBg}; border:1px solid {borderColor};"
			onclick={(event) => event.stopPropagation()}
			onkeydown={(event) => event.stopPropagation()}
			role="dialog"
			aria-modal="true"
			aria-label={m.kb_import_edit_input()}
			tabindex="0"
		>
			<div class="flex items-center justify-between px-4 py-3" style="border-bottom:1px solid {borderColor};">
				<div>
					<h3 style="font-size:15px; font-weight:600; color:{textPrimary};">{m.kb_import_edit_input_2({ id: editRecord.id })}</h3>
					<div style="margin-top:4px; font-size:12px; color:{textMuted};">{m.kb_import_update_input_metadata()}</div>
				</div>
				<button
					type="button"
					onclick={closeEditDialog}
					disabled={editSubmitting}
					style="height:30px; padding:0 12px; border:1px solid {borderColor}; border-radius:8px; background:{surface2}; color:{textSecondary}; font-size:12px; cursor:pointer;"
				>{m.kb_import_close()}</button>
			</div>

			<div class="edit-input-form">
				<label>
					<span>{m.kb_import_title()}</span>
					<input bind:value={editTitle} />
				</label>
				<label>
					<span>{m.kb_import_doc_no()}</span>
					<input bind:value={editDocNo} />
				</label>
				<label>
					<span>{m.kb_import_authors()}</span>
					<textarea rows="3" bind:value={editAuthors} placeholder={m.kb_import_one_author_per_line()}></textarea>
				</label>
				<label>
					<span>{m.kb_import_owner()}</span>
					<input type="number" min="0" step="1" bind:value={editOwner} placeholder={m.kb_import_unassigned()} />
				</label>
				<label>
					<span>{m.kb_import_notes()}</span>
					<textarea rows="3" bind:value={editNotes}></textarea>
				</label>
				<label>
					<span>{m.kb_import_error_message()}</span>
					<textarea rows="3" bind:value={editErrorMsg}></textarea>
				</label>
				{#if editError}
					<div style="font-size:12px; color:#ef4444;">{editError}</div>
				{/if}
				<div class="flex justify-end gap-2">
					<button
						type="button"
						onclick={closeEditDialog}
						disabled={editSubmitting}
						style="height:34px; padding:0 14px; border:1px solid {borderColor}; border-radius:8px; background:{surface2}; color:{textSecondary}; font-size:12px; cursor:pointer;"
					>{m.kb_import_cancel()}</button>
					<button
						type="button"
						onclick={saveEditDialog}
						disabled={editSubmitting}
						style="height:34px; padding:0 14px; border:none; border-radius:8px; background:{accent}; color:white; font-size:12px; font-weight:600; cursor:pointer; opacity:{editSubmitting ? 0.6 : 1};"
					>{editSubmitting ? m.kb_import_saving() : m.kb_import_save_changes()}</button>
				</div>
			</div>
		</div>
	</div>
{/if}

{#if pendingFilesEmptyDialogOpen}
	<div
		class="fixed inset-0 z-50 flex items-center justify-center p-6"
		style="background:rgba(15,23,42,0.72); backdrop-filter:blur(3px);"
		onclick={() => (pendingFilesEmptyDialogOpen = false)}
		onkeydown={(e) => {
			if (e.key === 'Escape' || e.key === 'Enter' || e.key === ' ') pendingFilesEmptyDialogOpen = false;
		}}
		role="button"
		tabindex="0"
	>
		<div
			class="w-full max-w-sm rounded-xl p-5"
			style="background:{cardBg}; border:1px solid {borderColor};"
			onclick={(e) => e.stopPropagation()}
			onkeydown={(e) => e.stopPropagation()}
			role="dialog"
			aria-modal="true"
			aria-label={m.kb_import_pending_files_2()}
			tabindex="0"
		>
			<p style="margin:0; color:{textPrimary}; font-size:14px;">{m.kb_import_no_pending_files_found()}</p>
			<div class="mt-5 flex justify-end">
				<button
					onclick={() => (pendingFilesEmptyDialogOpen = false)}
					style="height:34px; padding:0 14px; border:1px solid {borderColor}; border-radius:8px; background:{surface2}; color:{textPrimary}; font-size:12px; cursor:pointer;"
				>
					{m.kb_import_ok()}
				</button>
			</div>
		</div>
	</div>
{/if}

{#if uploadDialogOpen}
	<div
		class="fixed inset-0 z-50 flex items-center justify-center p-6"
		style="background:rgba(15,23,42,0.62);"
		onclick={closeUploadDialog}
		onkeydown={(e) => {
			if (e.key === 'Escape' || e.key === 'Enter' || e.key === ' ') closeUploadDialog();
		}}
		role="button"
		tabindex="0"
	>
		<div
			class="w-full max-w-4xl rounded-xl overflow-hidden"
			style="background:{cardBg}; border:1px solid {borderColor};"
			onclick={(e) => e.stopPropagation()}
			onkeydown={(e) => e.stopPropagation()}
			role="dialog"
			aria-modal="true"
			aria-label={m.kb_import_upload_files_dialog()}
			tabindex="0"
		>
			<div class="flex items-center justify-between px-4 py-3" style="border-bottom:1px solid {borderColor};">
				<div>
					<h3 style="font-size:15px; font-weight:600; color:{textPrimary};">{m.kb_import_upload_file_dialog()}</h3>
				</div>
				<button
					onclick={closeUploadDialog}
					style="height:30px; padding:0 12px; border:1px solid {borderColor}; border-radius:8px; background:{surface2}; color:{textSecondary}; font-size:12px; cursor:pointer;"
				>
					{m.kb_import_close()}
				</button>
			</div>

			<div class="p-4">
				<div class="grid gap-3" style="grid-template-columns: repeat(2, minmax(0, 1fr));">
					<div class="flex flex-col gap-1.5">
						<span style="font-size:12px; color:{textMuted};">{m.kb_import_knowledge_stores()}</span>
						<div class="flex items-center" style="min-height:36px; border:1px solid {borderColor}; background:{surface2}; border-radius:8px; padding:3px 10px;">
							<ChipPicker
								options={storeChipOptions(uploadStoreIds)}
								value={uploadStoreIds}
								onChange={(next) => (uploadStoreIds = next)}
								minItems={1}
								firstBadge={m.kb_import_home_store()}
								addLabel={m.kb_import_add_store()}
								{darkMode}
							/>
						</div>
						<span style="font-size:11px; color:{textMuted};">{m.kb_import_stores_hint()}</span>
					</div>

					<label class="flex flex-col gap-1.5">
						<span style="font-size:12px; color:{textMuted};">{m.kb_import_type()}</span>
						<select
							bind:value={uploadType}
							disabled={selectedFiles.length > 1}
							style="height:36px; border:1px solid {uploadType === '' && selectedFiles.length === 1 ? '#ef4444' : borderColor}; background:{surface2}; color:{uploadType ? textPrimary : textMuted}; border-radius:8px; padding:0 10px; opacity:{selectedFiles.length > 1 ? 0.5 : 1};"
						>
							<option value="" disabled>{m.kb_import_select_type()}</option>
							{#each docTypeOptions.filter((option) => option !== 'all') as option}
								<option value={option}>{option}</option>
							{/each}
						</select>
						{#if selectedFiles.length > 1}
							<span style="font-size:11px; color:{textMuted};">{m.kb_import_determined_by_each_file_s()}</span>
						{/if}
					</label>

					<label class="flex flex-col gap-1.5">
						<span style="font-size:12px; color:{textMuted};">{m.kb_import_title()}</span>
						<input bind:value={uploadTitle} type="text" style="height:36px; border:1px solid {borderColor}; background:{surface2}; color:{textPrimary}; border-radius:8px; padding:0 10px;" />
					</label>

					<label class="flex flex-col gap-1.5">
						<span style="font-size:12px; color:{textMuted};">{m.kb_import_doc_no()}</span>
						<input bind:value={uploadDocNo} type="text" style="height:36px; border:1px solid {borderColor}; background:{surface2}; color:{textPrimary}; border-radius:8px; padding:0 10px;" />
					</label>

					<label class="flex flex-col gap-1.5">
						<span style="font-size:12px; color:{textMuted};">{m.kb_import_authors()}</span>
						<input bind:value={uploadAuthors} type="text" style="height:36px; border:1px solid {borderColor}; background:{surface2}; color:{textPrimary}; border-radius:8px; padding:0 10px;" />
					</label>

					<label class="flex flex-col gap-1.5">
						<span style="font-size:12px; color:{textMuted};">{m.kb_import_public_info()}</span>
						<input bind:value={uploadPublicInfo} type="text" style="height:36px; border:1px solid {borderColor}; background:{surface2}; color:{textPrimary}; border-radius:8px; padding:0 10px;" />
					</label>

					<label class="flex flex-col gap-1.5">
						<span style="font-size:12px; color:{textMuted};">{m.kb_import_private_info()}</span>
						<input bind:value={uploadPrivateInfo} type="text" style="height:36px; border:1px solid {borderColor}; background:{surface2}; color:{textPrimary}; border-radius:8px; padding:0 10px;" />
					</label>

					<div class="rounded-lg p-3" style="border:1px solid {borderColor}; background:{surface2};">
						<div class="flex items-center justify-between" style="margin-bottom:6px;">
							<span style="font-size:12px; color:{textMuted};">{m.kb_import_selected_files()}</span>
							{#if uploadSkippedCount > 0}
								<span style="font-size:11px; color:#f59e0b;">{m.kb_import_skipped_duplicate_md5({ uploadSkippedCount })}</span>
							{/if}
						</div>
						{#if uploadDirProcessing}
							<div style="font-size:12px; color:{textSecondary};">{m.kb_import_checking_for_duplicates()}</div>
						{:else if selectedFiles.length === 0}
							<div style="font-size:12px; color:{textSecondary};">{m.kb_import_no_files_selected_yet()}</div>
						{:else}
							<div class="space-y-1" style="max-height:90px; overflow:auto;">
								{#each selectedFiles as file}
									<div style="font-size:12px; color:{textPrimary};">{file.name}</div>
								{/each}
							</div>
						{/if}
					</div>

					<label class="flex flex-col gap-1.5" style="grid-column: 1 / -1;">
						<span style="font-size:12px; color:{textMuted};">{m.kb_import_notes()}</span>
						<textarea bind:value={uploadNotes} rows="3" style="border:1px solid {borderColor}; background:{surface2}; color:{textPrimary}; border-radius:8px; padding:10px;"></textarea>
					</label>

				</div>

				<input bind:this={filePicker} type="file" multiple class="hidden" onchange={onFileSelection} />
				<input bind:this={dirPicker} type="file" class="hidden" onchange={onDirSelection} webkitdirectory />

				<div class="mt-4 flex flex-wrap items-center gap-2">
					<button
						onclick={triggerFilePicker}
						type="button"
						style="height:36px; padding:0 14px; border:1px solid {borderColor}; border-radius:8px; background:{surface2}; color:{textPrimary}; font-size:13px; cursor:pointer;"
					>
						{m.kb_import_browse_and_pick_files()}
					</button>
					<button
						onclick={triggerDirPicker}
						type="button"
						disabled={uploadDirProcessing}
						style="height:36px; padding:0 14px; border:1px solid {borderColor}; border-radius:8px; background:{surface2}; color:{textPrimary}; font-size:13px; cursor:pointer; opacity:{uploadDirProcessing ? 0.6 : 1};"
					>
						{m.kb_import_browse_directory()}
					</button>
					<label class="flex items-center gap-1.5" style="font-size:13px; color:{textSecondary}; cursor:pointer; user-select:none;">
						<input type="checkbox" bind:checked={uploadRecursive} style="width:14px; height:14px; accent-color:{accent}; cursor:pointer;" />
						{m.kb_import_recursive()}
					</label>
					<button
						onclick={submitUpload}
						disabled={uploadSubmitting}
						type="button"
						style="height:36px; padding:0 14px; border:none; border-radius:8px; background:{accent}; color:white; font-size:13px; font-weight:600; cursor:pointer; opacity:{uploadSubmitting ? 0.65 : 1};"
					>
						{uploadSubmitting ? m.kb_import_uploading() : m.kb_import_upload_files()}
					</button>
					{#if uploadError}
						<span style="font-size:12px; color:#ef4444;">{uploadError}</span>
					{/if}
				</div>
			</div>
		</div>
	</div>
{/if}

{#if pendingFilesDialogOpen}
	<div
		class="fixed inset-0 z-50 flex items-center justify-center p-6"
		style="background:rgba(15,23,42,0.72); backdrop-filter:blur(3px);"
		onclick={closePendingFilesDialog}
		onkeydown={(e) => {
			if (e.key === 'Escape' || e.key === 'Enter' || e.key === ' ') closePendingFilesDialog();
		}}
		role="button"
		tabindex="0"
	>
		<div
			class="w-full max-w-2xl rounded-xl overflow-hidden"
			style="background:{cardBg}; border:1px solid {borderColor};"
			onclick={(e) => e.stopPropagation()}
			onkeydown={(e) => e.stopPropagation()}
			role="dialog"
			aria-modal="true"
			aria-label={m.kb_import_pending_files_dialog()}
			tabindex="0"
		>
			<div class="flex items-center justify-between px-4 py-3" style="border-bottom:1px solid {borderColor};">
				<div>
					<h3 style="font-size:15px; font-weight:600; color:{textPrimary};">{m.kb_import_pending_files()}</h3>
					<div style="margin-top:4px; font-size:12px; color:{textMuted};">
						{m.kb_import_knowledge_stores()}
					</div>
					<div style="margin-top:6px;">
						<ChipPicker
							options={storeChipOptions(pendingStoreIds)}
							value={pendingStoreIds}
							onChange={(next) => (pendingStoreIds = next)}
							minItems={1}
							firstBadge={m.kb_import_home_store()}
							addLabel={m.kb_import_add_store()}
							{darkMode}
						/>
					</div>
					<div style="margin-top:4px; font-size:11px; color:{textMuted};">{m.kb_import_stores_hint()}</div>
				</div>
				<button
					onclick={closePendingFilesDialog}
					style="height:30px; padding:0 12px; border:1px solid {borderColor}; border-radius:8px; background:{surface2}; color:{textSecondary}; font-size:12px; cursor:pointer;"
				>
					{m.kb_import_close()}
				</button>
			</div>

			<div class="p-4">
				<div class="grid gap-3" style="grid-template-columns: repeat(2, minmax(0, 1fr));">
					<label class="flex flex-col gap-1.5">
						<span style="font-size:12px; color:{textMuted};">{m.kb_import_auto_process()}</span>
						<select
							bind:value={pendingFilesProcessingMode}
							style="height:36px; border:1px solid {borderColor}; background:{surface2}; color:{textPrimary}; border-radius:8px; padding:0 10px;"
						>
							<option value="auto_offpeak">{m.kb_import_auto_off_peak_only()}</option>
							<option value="auto">{m.kb_import_auto()}</option>
							<option value="upload_only">{m.kb_import_upload_files_only()}</option>
							<option value="pdf_parsing">{m.kb_import_pdf_parsing()}</option>
						</select>
					</label>
					<label class="flex flex-col gap-1.5">
						<span style="font-size:12px; color:{textMuted};">{m.kb_import_pdf_parser()}</span>
						<select
							bind:value={pendingFilesParserName}
							style="height:36px; border:1px solid {borderColor}; background:{surface2}; color:{textPrimary}; border-radius:8px; padding:0 10px;"
						>
							{#each uploadParserOptions as option}
								<option value={option}>{option}</option>
							{/each}
						</select>
					</label>
				</div>

				<div class="mt-3 rounded-lg p-2" style="border:1px solid {borderColor}; background:{surface2}; max-height:280px; overflow:auto;">
					{#each pendingFilesList as file (file.pending_name)}
						<label
							class="flex items-center gap-2 px-2 py-1.5 rounded-md"
							style="cursor:pointer; font-size:13px; color:{textPrimary};"
						>
							<input
								type="checkbox"
								checked={pendingFilesSelected.has(file.pending_name)}
								onchange={() => togglePendingFileSelection(file.pending_name)}
								style="width:14px; height:14px; accent-color:{accent}; cursor:pointer;"
							/>
							<span style="flex:1;">{file.name}</span>
							<span style="font-size:11px; color:{textMuted};">{new Date(file.mod_time).toLocaleString()}</span>
						</label>
					{/each}
				</div>

				{#if pendingFilesResults.length > 0}
					<div class="mt-3 space-y-1" style="font-size:12px;">
						{#each pendingFilesResults as result (result.filename)}
							<div style="color:{result.status ? '#22c55e' : '#ef4444'};">
								{result.filename}: {result.status ? 'claimed' : result.error_msg}
							</div>
						{/each}
					</div>
				{/if}

				<div class="mt-4 flex flex-wrap items-center gap-2">
					<button
						onclick={submitClaimPendingFiles}
						disabled={pendingFilesSubmitting}
						type="button"
						style="height:36px; padding:0 14px; border:none; border-radius:8px; background:{accent}; color:white; font-size:13px; font-weight:600; cursor:pointer; opacity:{pendingFilesSubmitting ? 0.65 : 1};"
					>
						{pendingFilesSubmitting ? m.kb_import_uploading() : m.kb_import_upload_files()}
					</button>
					{#if pendingFilesError}
						<span style="font-size:12px; color:#ef4444;">{pendingFilesError}</span>
					{/if}
				</div>
			</div>
		</div>
	</div>
{/if}

{#if typstViewerRecord}
	<div
		class="fixed inset-0 z-50 flex items-center justify-center p-4"
		style="background:rgba(15,23,42,0.72); backdrop-filter:blur(3px);"
		onpointerdown={(e) => (typstViewerPressedBackdrop = e.target === e.currentTarget)}
		onclick={() => { if (typstViewerPressedBackdrop) typstViewerRecord = null; }}
		onkeydown={(e) => { if (e.key === 'Escape') typstViewerRecord = null; }}
		role="button"
		tabindex="0"
	>
		<div
			class="rounded-xl overflow-hidden flex flex-col"
			style="background:{cardBg}; border:1px solid {borderColor}; resize:both; width:min(1400px, calc(100vw - 32px)); height:88vh; min-width:min(480px, calc(100vw - 32px)); min-height:min(320px, calc(100vh - 32px)); max-width:calc(100vw - 32px); max-height:calc(100vh - 32px);"
			onclick={(e) => e.stopPropagation()}
			onkeydown={(e) => e.stopPropagation()}
			role="dialog"
			aria-modal="true"
			aria-label={typstViewerRecord.file_name ?? ''}
			tabindex="0"
		>
			<div class="flex-1 min-h-0">
				<TypstViewer
					sourceUrl={`/api/v1/kb/inputs/${typstViewerRecord.id}/file`}
					previewUrl={`/api/v1/kb/inputs/${typstViewerRecord.id}/typst-preview`}
					fileName={typstViewerRecord.file_name ?? 'input.typ'}
					{darkMode}
				/>
			</div>
			<div class="flex justify-end px-4 py-2 pr-6" style="border-top:1px solid {borderColor};">
				<button
					type="button"
					onclick={() => (typstViewerRecord = null)}
					style="height:28px; padding:0 12px; border:1px solid {borderColor}; border-radius:8px; background:{surface2}; color:{textSecondary}; font-size:12px; cursor:pointer;"
				>{m.typst_viewer_close()}</button>
			</div>
		</div>
	</div>
{/if}

{#if deleteConfirmRecord}
	<div
		class="fixed inset-0 z-50 flex items-center justify-center p-6"
		style="background:rgba(15,23,42,0.72); backdrop-filter:blur(3px);"
		onclick={closeDeleteConfirm}
		onkeydown={(e) => { if (e.key === 'Escape') closeDeleteConfirm(); }}
		role="button"
		tabindex="0"
	>
		<div
			class="w-full max-w-md rounded-xl overflow-hidden"
			style="background:{cardBg}; border:1px solid {borderColor};"
			onclick={(e) => e.stopPropagation()}
			onkeydown={(e) => e.stopPropagation()}
			role="dialog"
			aria-modal="true"
			aria-label={m.kb_import_delete_confirmation()}
			tabindex="0"
		>
			<div class="px-5 py-4" style="border-bottom:1px solid {borderColor};">
				<h3 style="font-size:15px; font-weight:600; color:{textPrimary};">{m.kb_import_delete_record()}</h3>
			</div>
			<div class="px-5 py-4">
				{#if deleteConfirmRecords.length === 1}
					<p style="font-size:14px; color:{textSecondary}; margin-bottom:8px;">
						{m.kb_import_are_you_sure_you_want()} <span style="color:{textPrimary}; font-weight:600;">#{deleteConfirmRecord.id}</span>
						{#if deleteConfirmRecord.file_name}— <span style="color:{textPrimary};">{deleteConfirmRecord.file_name}</span>{/if}?
					</p>
				{:else}
					<p style="font-size:14px; color:{textSecondary}; margin-bottom:8px;">
						{m.kb_import_are_you_sure_you_want_2()} <span style="color:{textPrimary}; font-weight:600;">{m.kb_import_records({ deleteConfirmRecordsCount: deleteConfirmRecords.length })}</span>?
					</p>
				{/if}
				<p style="font-size:12px; color:#ef4444;">{m.kb_import_this_action_cannot_be_undone()}</p>
				<label style="display:flex; align-items:center; gap:8px; margin-top:14px; font-size:13px; color:{textSecondary}; cursor:pointer;">
					<input type="checkbox" bind:checked={deleteFileToo} style="width:14px; height:14px; accent-color:#ef4444; cursor:pointer;" />
					{m.kb_import_also_delete_the_physical_file()}
				</label>
				{#if deleteError}
					<div style="margin-top:10px; font-size:12px; color:#ef4444;">{deleteError}</div>
				{/if}
			</div>
			<div class="flex items-center justify-end gap-2 px-5 py-3" style="border-top:1px solid {borderColor};">
				<button
					onclick={closeDeleteConfirm}
					style="height:34px; padding:0 14px; border:1px solid {borderColor}; border-radius:8px; background:{surface2}; color:{textSecondary}; font-size:13px; cursor:pointer;"
				>{m.kb_import_cancel()}</button>
				<button
					onclick={confirmDelete}
					disabled={deleteSubmitting}
					style="height:34px; padding:0 16px; border:none; border-radius:8px; background:#ef4444; color:white; font-size:13px; font-weight:600; cursor:pointer; opacity:{deleteSubmitting ? 0.6 : 1};"
				>{deleteSubmitting ? m.kb_import_deleting() : m.kb_import_delete_2()}</button>
			</div>
		</div>
	</div>
{/if}

{#if restartToast}
	<div
		class="fixed right-6 top-6 z-50 flex items-center gap-2 rounded-xl px-4 py-3"
		style="background:{restartToast.kind === 'success' ? colorSuccess : colorError}; color:white; font-size:13px; font-weight:600; box-shadow:0 16px 40px rgba(0,0,0,0.35);"
	>
		{restartToast.msg}
	</div>
{/if}

{#if processParsedMessage}
	<!-- svelte-ignore a11y_no_static_element_interactions -->
	<div
		class="fixed inset-0 z-50 flex items-center justify-center p-6"
		style="background:rgba(15,23,42,0.72); backdrop-filter:blur(3px);"
		onmousedown={(e) => { if (e.target === e.currentTarget) processParsedMessage = null; }}
	>
		<div
			class="w-full max-w-md rounded-xl p-5"
			style="background:{cardBg}; border:1px solid {borderColor}; box-shadow:0 24px 64px rgba(0,0,0,0.4);"
			role="dialog"
			aria-modal="true"
			aria-labelledby="process-parsed-error-title"
		>
			<h3 id="process-parsed-error-title" style="font-size:16px; font-weight:600; color:{processParsedMessage.kind === 'error' ? colorError : textPrimary}; margin:0 0 10px;">{m.kb_import_process_parsed()}</h3>
			<p style="font-size:13px; color:{textSecondary}; margin:0 0 18px;">{processParsedMessage.text}</p>
			<div style="display:flex; justify-content:flex-end;">
				<button
					type="button"
					onclick={() => { processParsedMessage = null; }}
					style="height:36px; padding:0 14px; border:0; border-radius:8px; background:{accent}; color:white; font-size:13px; font-weight:600; cursor:pointer;"
				>{m.kb_import_ok()}</button>
			</div>
		</div>
	</div>
{/if}

<RemoteDocumentConfirmation bind:this={remoteConfirmation} {darkMode} />

{#if showRestartDialog && restartTarget}
	<!-- svelte-ignore a11y_no_static_element_interactions -->
	<div
		class="fixed inset-0 z-40 flex items-center justify-center"
		style="background:rgba(0,0,0,0.6); backdrop-filter:blur(4px);"
		onmousedown={(e) => { if (e.target === e.currentTarget) { showRestartDialog = false; restartError = ''; } }}
	>
		<div
			class="mx-4 w-full max-w-md rounded-2xl p-6"
			style="background:{cardBg}; border:1px solid {borderColor}; box-shadow:0 24px 64px rgba(0,0,0,0.4);"
		>
			<h3 style="font-size:16px; font-weight:600; color:{textPrimary}; margin:0 0 4px;">{m.kb_import_restart_pipeline()}</h3>
			<p style="font-size:13px; color:{textSecondary}; margin:0 0 16px;">
				{m.kb_import_record()} <span style="color:{accent}; font-family:monospace; font-weight:600;">#{restartTarget.id}</span>
				{m.kb_import_select_processors_to_re_run()}
			</p>

			<div class="mb-4 space-y-1.5">
				<!-- Optional pre-processor: Parse File -->
				{#if restartTarget.doc_origin === 'remote'}
					<p style="font-size:13px; color:{textSecondary};">{m.doc_origin_imported_line_file()}</p>
				{/if}
				<label
					class="flex cursor-pointer items-center gap-2.5 rounded-lg px-3 py-2"
					style="background:{restartParseFile ? accentTint : surface2}; border:1px solid {restartParseFile ? accent + '40' : borderColor};"
					onmouseenter={(e) => { if (!restartParseFile) (e.currentTarget as HTMLElement).style.background = surface3; }}
					onmouseleave={(e) => { (e.currentTarget as HTMLElement).style.background = restartParseFile ? accentTint : surface2; }}
				>
					<input type="checkbox" bind:checked={restartParseFile} disabled={restartTarget.doc_origin === 'remote'} class="sr-only" />
					{#if restartParseFile}
						<CheckSquareIcon class="size-4 shrink-0" style="color:{accent};" />
					{:else}
						<SquareIcon class="size-4 shrink-0" style="color:{textMuted};" />
					{/if}
					<span style="font-size:13px; color:{restartParseFile ? textPrimary : textSecondary}; font-family:monospace;">{m.kb_import_parse_file()}</span>
					<span style="font-size:12px; color:{textMuted}; margin-left:6px;">{m.kb_import_parse_file_2()}</span>
				</label>

				<!-- Optional pre-processor: Convert Parse Result -->
				<label
					class="flex cursor-pointer items-center gap-2.5 rounded-lg px-3 py-2"
					style="background:{restartConvert ? accentTint : surface2}; border:1px solid {restartConvert ? accent + '40' : borderColor};"
					onmouseenter={(e) => { if (!restartConvert) (e.currentTarget as HTMLElement).style.background = surface3; }}
					onmouseleave={(e) => { (e.currentTarget as HTMLElement).style.background = restartConvert ? accentTint : surface2; }}
				>
					<input type="checkbox" bind:checked={restartConvert} disabled={restartTarget.doc_origin === 'remote'} class="sr-only" />
					{#if restartConvert}
						<CheckSquareIcon class="size-4 shrink-0" style="color:{accent};" />
					{:else}
						<SquareIcon class="size-4 shrink-0" style="color:{textMuted};" />
					{/if}
					<span style="font-size:13px; color:{restartConvert ? textPrimary : textSecondary}; font-family:monospace;">{m.kb_import_convert_parse_result()}</span>
					<span style="font-size:12px; color:{textMuted}; margin-left:6px;">{m.kb_import_convert_parse_result_2()}</span>
				</label>

				<!-- Mandatory (always-on) processors -->
				{#each MANDATORY_DISPLAY_STAGES as proc}
					<label class="flex cursor-not-allowed items-center gap-2.5 rounded-lg px-3 py-2" style="background:{surface2}; border:1px solid {borderColor}; opacity:0.6;">
						<CheckSquareIcon class="size-4 shrink-0" style="color:{colorSuccess};" />
						<span style="font-size:13px; color:{textSecondary}; font-family:monospace;">{proc.id}</span>
						<span style="font-size:12px; color:{textMuted}; margin-left:6px;">{proc.label}</span>
						<span style="font-size:10px; color:{textMuted}; margin-left:auto; font-family:monospace;">{m.kb_import_mandatory()}</span>
					</label>
				{/each}

				<!-- Configurable processors -->
				{#each CONFIGURABLE_PROCESSORS as proc}
					<label
						class="flex cursor-pointer items-center gap-2.5 rounded-lg px-3 py-2"
						style="background:{restartProcessors[proc.id] ? accentTint : surface2}; border:1px solid {restartProcessors[proc.id] ? accent + '40' : borderColor};"
						onmouseenter={(e) => { if (!restartProcessors[proc.id]) (e.currentTarget as HTMLElement).style.background = surface3; }}
						onmouseleave={(e) => { (e.currentTarget as HTMLElement).style.background = restartProcessors[proc.id] ? accentTint : surface2; }}
					>
						<input type="checkbox" bind:checked={restartProcessors[proc.id]} class="sr-only" />
						{#if restartProcessors[proc.id]}
							<CheckSquareIcon class="size-4 shrink-0" style="color:{accent};" />
						{:else}
							<SquareIcon class="size-4 shrink-0" style="color:{textMuted};" />
						{/if}
						<span style="font-size:13px; color:{restartProcessors[proc.id] ? textPrimary : textSecondary}; font-family:monospace;">{proc.id}</span>
						<span style="font-size:12px; color:{textMuted}; margin-left:6px;">{proc.label}</span>
					</label>
				{/each}
			</div>

			<div class="mb-4 flex">
				<button
					onclick={toggleAllRestart}
					class="rounded-lg px-3 py-1.5"
					style="background:{surface2}; border:1px solid {borderColor}; color:{textSecondary}; font-size:12px; cursor:pointer;"
					onmouseenter={(e) => { (e.currentTarget as HTMLElement).style.color = textPrimary; }}
					onmouseleave={(e) => { (e.currentTarget as HTMLElement).style.color = textSecondary; }}
				>{allRestartSelected() ? m.kb_import_deselect_all() : m.kb_import_select_all()}</button>
			</div>

			{#if restartError}
				<div style="font-size:12px; color:{colorError}; margin-bottom:12px;">{restartError}</div>
			{/if}

			<div class="flex justify-end gap-2">
				<button
					onclick={() => { showRestartDialog = false; restartError = ''; }}
					class="rounded-lg px-4 py-2"
					style="background:{surface2}; border:1px solid {borderColor}; color:{textSecondary}; font-size:13px; cursor:pointer;"
					onmouseenter={(e) => { (e.currentTarget as HTMLElement).style.color = textPrimary; }}
					onmouseleave={(e) => { (e.currentTarget as HTMLElement).style.color = textSecondary; }}
				>{m.kb_import_cancel()}</button>
				<button
					onclick={confirmRestart}
					disabled={restarting || !(restartParseFile || restartConvert || selectableProcessorIds.some(p => restartProcessors[p]))}
					class="flex items-center gap-2 rounded-lg px-4 py-2"
					style="background:{accent}; color:white; font-size:13px; font-weight:600; border:none;
					       cursor:{restarting ? 'not-allowed' : 'pointer'};
					       opacity:{restarting || !(restartParseFile || restartConvert || selectableProcessorIds.some(p => restartProcessors[p])) ? '0.6' : '1'};"
					onmouseenter={(e) => {
						if (!restarting) (e.currentTarget as HTMLElement).style.opacity = '0.88';
					}}
					onmouseleave={(e) => {
						(e.currentTarget as HTMLElement).style.opacity = restarting ? '0.6' : '1';
					}}
				>
					<RefreshCwIcon class="size-4" />
					{restarting ? m.kb_import_restarting() : m.kb_import_restart()}
				</button>
			</div>
		</div>
	</div>
{/if}

{#if statusDialogOpen}
	<div
		class="fixed inset-0 z-50 flex items-center justify-center p-6"
		style="background:rgba(15,23,42,0.62);"
		onmousedown={(e) => { if (e.target === e.currentTarget) closeStatusDialog(); }}
		onkeydown={(e) => {
			if (e.key === 'Escape') closeStatusDialog();
		}}
		role="button"
		tabindex="0"
	>
		<div
			class="rounded-xl"
			style="background:{cardBg}; border:1px solid {borderColor}; display:flex; flex-direction:column; width:min(1046px, calc(100vw - 48px)); max-height:calc(100vh - 48px); overflow:hidden; resize:both; min-width:480px; min-height:200px;"
			onmousedown={(e) => e.stopPropagation()}
			onkeydown={(e) => e.stopPropagation()}
			role="dialog"
			aria-modal="true"
			aria-label={m.kb_import_status_details_dialog()}
			tabindex="0"
		>
			<div
				class="flex items-center justify-between px-4 py-3"
				style="border-bottom:1px solid {borderColor}; flex-shrink:0;"
			>
				<h3 style="font-size:15px; font-weight:600; color:{textPrimary};">{statusDialogTitle}</h3>
				<button
					onclick={closeStatusDialog}
					style="height:30px; padding:0 12px; border:1px solid {borderColor}; border-radius:8px; background:{surface2}; color:{textSecondary}; font-size:12px; cursor:pointer;"
				>
					{m.kb_import_close()}
				</button>
			</div>

			<div class="p-4 space-y-4" style="flex:1; overflow-y:auto; min-height:0;">
				{#if statusDialogRecord}
					<!-- Record Fields -->
					<div>
						<div style="font-size:12px; font-weight:600; color:{textSecondary}; margin-bottom:6px;">{m.kb_import_record_fields()}</div>
						<div class="rounded-lg p-2" style="border:1px solid {borderColor}; background:{surface2};">
							{#each statusDialogRecordRows as row}
								<div style="display:flex; align-items:baseline; padding-left:{row.depth * 16}px; min-height:20px; gap:8px; padding-top:2px; padding-bottom:2px;">
									<span style="font-size:12px; width:140px; flex-shrink:0; word-break:break-all; color:{row.value === null ? textSecondary : textMuted}; font-weight:{row.value === null ? '600' : '400'};">{row.key}</span>
									{#if row.value !== null}
										<span style="font-size:12px; color:{textPrimary}; word-break:break-word; flex:1; min-width:0;">{row.value}</span>
									{/if}
								</div>
							{/each}
						</div>
					</div>

					<!-- Doc Metadata -->
					<div>
						<div style="font-size:12px; font-weight:600; color:{textSecondary}; margin-bottom:6px;">
							{m.kb_import_doc_metadata({ count: statusDialogDocMeta.filter(r => r.depth === 0).length, plural: statusDialogDocMeta.filter(r => r.depth === 0).length === 1 ? '' : 's' })}
						</div>
						{#if statusDialogDocMeta.length === 0}
							<div style="font-size:12px; color:{textMuted};">{m.kb_import_no_doc_metadata_available()}</div>
						{:else}
							<div class="rounded-lg p-2" style="border:1px solid {borderColor}; background:{surface2};">
								{#each statusDialogDocMeta as row}
									<div style="display:flex; align-items:baseline; padding-left:{row.depth * 16}px; min-height:20px; gap:8px; padding-top:2px; padding-bottom:2px;">
										<span style="font-size:12px; width:140px; flex-shrink:0; word-break:break-all; color:{row.value === null ? textSecondary : textMuted}; font-weight:{row.value === null ? '600' : '400'};">{row.key}</span>
										{#if row.value !== null}
											<span style="font-size:12px; color:{textPrimary}; word-break:break-word; flex:1; min-width:0;">{row.value}</span>
										{/if}
									</div>
								{/each}
							</div>
						{/if}
					</div>

					<!-- Status entries -->
					<div>
						<div style="font-size:12px; font-weight:600; color:{textSecondary}; margin-bottom:6px;">
							{(statusDialogItems.length === 1 ? m.kb_import_status_one : m.kb_import_status_many)({ count: statusDialogItems.length })}
						</div>
						{#if statusDialogItems.length === 0}
							<div style="font-size:12px; color:{textMuted};">{m.kb_import_no_status_entries()}</div>
						{:else}
							<div class="space-y-2">
								{#each statusDialogItems as item, idx}
									<div class="rounded-lg p-2" style="border:1px solid {borderColor}; background:{surface2};">
										<div style="font-size:12px; font-weight:600; color:{textPrimary}; margin-bottom:6px;">
											{m.kb_import_entry({ value: idx + 1 })}
										</div>
										<div class="grid gap-1" style="grid-template-columns: 160px 1fr;">
											{#each Object.entries(item as Record<string, unknown>) as [key, val]}
												<span style="font-size:12px; color:{textMuted}; word-break:break-all;">{key}</span>
												{#if key === 'phases' && Array.isArray(tryParseJsonLike(val)) && (tryParseJsonLike(val) as unknown[]).length > 0}
													<div style="min-width:0;">
														{#each flattenNestedForDisplay(tryParseJsonLike(val)) as row}
															<div style="display:flex; align-items:baseline; padding-left:{row.depth * 16}px; gap:8px; padding-bottom:2px;">
																<span style="font-size:12px; width:120px; flex-shrink:0; word-break:break-all; color:{row.value === null ? textSecondary : textMuted}; font-weight:{row.value === null ? '600' : '400'};">{row.key}</span>
																{#if row.value !== null}<span style="font-size:12px; color:{textPrimary}; word-break:break-word; min-width:0;">{row.value}</span>{/if}
															</div>
														{/each}
													</div>
												{:else}
													<span style="font-size:12px; color:{textPrimary}; word-break:break-word;">
														{val === null || val === undefined ? '—' : typeof val === 'object' ? JSON.stringify(val) : String(val)}
													</span>
												{/if}
											{/each}
										</div>
									</div>
								{/each}
							</div>
						{/if}
					</div>
				{/if}
			</div>
		</div>
	</div>
{/if}

<style>
	.remote-tag {
		display: inline-block;
		margin-top: 3px;
		padding: 1px 5px;
		border: 1px solid currentColor;
		border-radius: 4px;
		font-size: 11px;
	}

	.cell {
		padding: 10px 12px;
		font-size: 13px;
		vertical-align: middle;
		text-align: left;
		box-sizing: border-box;
		max-width: none;
		overflow: hidden;
	}

	.ellipsis-cell {
		display: block;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.edit-input-form {
		display: grid;
		gap: 12px;
		padding: 16px;
	}

	.edit-input-form label {
		display: grid;
		gap: 6px;
		font-size: 12px;
		color: var(--text-secondary, #94a3b8);
	}

	.edit-input-form input,
	.edit-input-form textarea {
		width: 100%;
		box-sizing: border-box;
		border: 1px solid var(--border, #2d3348);
		border-radius: 8px;
		background: var(--surface, #252a3a);
		color: var(--text-primary, #e2e8f0);
		font: inherit;
		padding: 8px 10px;
	}

	.edit-input-form textarea {
		resize: vertical;
	}

	.head {
		font-size: 12px;
		font-weight: 600;
		letter-spacing: 0.02em;
		white-space: nowrap;
		overflow: hidden;
	}

	.head > button:not(.column-resizer) {
		width: 100%;
		min-width: 0;
		overflow: hidden;
	}

	.sort-label {
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.kb-import-root {
		display: flex;
		flex-direction: column;
		height: 100%;
		min-height: 0;
		padding: 24px;
		gap: 16px;
		overflow: hidden;
	}

	.kb-import-header {
		flex-shrink: 0;
	}

	.kb-import-filter-block {
		flex-shrink: 0;
	}

	.kb-import-filter-grid {
		display: grid;
		grid-template-columns: repeat(auto-fill, minmax(160px, 1fr));
		gap: 10px 12px;
		align-items: end;
	}

	.kb-import-filter-field {
		display: flex;
		flex-direction: column;
		gap: 4px;
		min-width: 0;
	}

	.kb-import-filter-field-wide {
		grid-column: span 2;
	}

	.kb-import-filter-label {
		font-size: 11px;
		font-weight: 600;
		letter-spacing: 0.02em;
	}

	.kb-import-filter-range {
		display: grid;
		grid-template-columns: 1fr 1fr;
		gap: 6px;
	}

	@media (max-width: 640px) {
		.kb-import-filter-field-wide {
			grid-column: span 1;
		}
		.kb-import-filter-range {
			grid-template-columns: 1fr;
		}
	}

	.kb-import-table-card {
		flex: 1;
		min-height: 0;
		display: flex;
		flex-direction: column;
	}

	.kb-import-table-scroll {
		flex: 1;
		min-height: 0;
		overflow: auto;
	}

	.resizable-head { position: relative; }
	.column-resizer {
		position: absolute;
		top: 0;
		right: 0;
		bottom: 0;
		z-index: 1;
		width: 10px;
		padding: 0;
		border: 0;
		background: transparent;
		cursor: col-resize;
		touch-action: none;
		user-select: none;
	}
	.column-resizer::after {
		content: '';
		position: absolute;
		top: 20%;
		bottom: 20%;
		left: 4px;
		width: 1px;
		background: currentColor;
		opacity: 0.45;
	}
	.column-resizer:hover::after,
	.column-resizer:focus-visible::after { width: 2px; opacity: 1; }
</style>
