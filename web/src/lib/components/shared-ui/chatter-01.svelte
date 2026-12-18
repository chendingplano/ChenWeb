<script lang="ts">
	import { m } from '$lib/paraglide/messages.js';
	import { onDestroy, onMount, tick, untrack } from 'svelte';
	import { appAuthStore } from '@chendingplano/shared';
	import {
		CHAT_HARNESSES,
		DEFAULT_CHAT_AGENTS,
		GEMINI_AGENT,
		chatAgentForHarness,
		chatterService,
		mergeChatAgents,
		type ChatterDialogItem,
		type ChatterSettings
	} from '$lib/services/chatterService';
	import * as DropdownMenu from '$lib/components/ui/dropdown-menu/index.js';
	import { chatOpen } from '$lib/stores/chat-open.svelte';
	import {
		HARNESS_MODES,
		type HarnessPermissionMode,
		providerOfModel,
		decideHarnessPermission,
		getHarnessMessages,
		interruptHarnessTurn,
		listHarnessModels,
		listHarnessSkills,
		skillPrefix,
		toHarnessSkillSyntax,
		listHarnessSessions,
		streamHarnessTurn,
		followHarnessTurn,
		HarnessRequestError,
		HARNESS_TAKES_PICTURES,
		getHarnessCapabilities,
		type HarnessDecision,
		type HarnessEvent,
		type HarnessSession
	} from '$lib/services/harnessFrontendService';
	import { capturePageForMessage, type CapturedPage } from '$lib/page-chat/capture-page-message';
	import { buildPageContext } from '$lib/page-tabs/component-ids';
	import ChatComposer, { type ModelChoice } from './ChatComposer.svelte';
	import HarnessDialog from './harness-dialog.svelte';
	import AccountsPanel from './assistant-accounts/accounts-panel.svelte';
	import UsageMeter from './assistant-accounts/usage-meter.svelte';
	import ExplorerTab, { EXPLORER_DRAG_TYPE, type ExplorerSaved } from './file-explorer/explorer-tab.svelte';
	import ExplorerAsk from './file-explorer/explorer-ask.svelte';
	import { filesApi, type Workspace } from './file-explorer/explorer-api';
	import { appendDocLines, docLinePaths, docLines } from './file-explorer/doc-lines';
	import { codeText, fileErrorText } from './file-explorer/explorer-messages';
	import FolderOpenIcon from '@lucide/svelte/icons/folder-open';
	import {
		applyEvent,
		itemsFromHistory,
		withDecision,
		type HarnessItem
	} from './harness-conversation';
	import PageTab, { type PageChange, type PageTabApi } from '$lib/page-tabs/PageTab.svelte';
	import { OPEN_PAGE_COMMAND, parseOpenPage, type OpenPageCommand } from '$lib/page-tabs/open-page-command';
	import { withPageContext } from '$lib/page-tabs/component-ids';
	import { afterTurn } from '$lib/page-tabs/edit-tools';
	import { loadPageTabs, savePageTabs, type SavedPageTab, loadChatState, saveChatState, type SavedChatState } from '$lib/page-tabs/page-tab-store';
	import AppWindowIcon from '@lucide/svelte/icons/app-window';

	import SparklesIcon from '@lucide/svelte/icons/sparkles';
	import XIcon from '@lucide/svelte/icons/x';
	import HistoryIcon from '@lucide/svelte/icons/history';
	import SettingsIcon from '@lucide/svelte/icons/settings';
	import {
		DEFAULT_PREFS,
		CARD_HEIGHT_RANGE,
		CARD_WIDTH_RANGE,
		clampCardHeight,
		clampCardWidth,
		loadDisplayPrefs,
		saveDisplayPrefs,
		type ChatDisplayPrefs
	} from './chat-display-prefs';

	type ChatSession = {
		id: string;
		title: string;
		dialogs: ChatterDialogItem[];
		// Set for a tab whose conversation lives in a harness (Claude Code):
		// the harness keeps the history; the tab only shows it.
		harness?: string;
		harnessSessionId?: string;
		// The provider the session runs on ('' for Anthropic); known once a turn has run here.
		provider?: string;
		items?: HarnessItem[];
		running?: boolean;
		// Set for a page tab (/open-page): a harness tab that also shows a page.
		page?: PageState;
		// The workspace the session works in (openspec chat-workspaces).
		workspaceId?: number;
	};

	type PageState = {
		/** The frame's first address; navigation inside it does not change this. */
		startAddress: string;
		/** The address the frame shows now. */
		address: string;
		showIds: boolean;
		/** The last turn ran tools that may have changed the page. */
		reloadHint: boolean;
	};

	const defaultSettings: ChatterSettings = {
		agents: [...DEFAULT_CHAT_AGENTS],
		models: ['ChatGPT 5.4', 'Claude Sonnet 4.6', 'GPT-4o', 'Gemini Pro 2.5', 'Qwen3-Coder'],
		attachments: [
			m.chatter_01_photos_and_files(),
			m.chatter_01_recent_files(),
			'---',
			m.chatter_01_create_an_image(),
			m.chatter_01_deep_research()
		],
		skills: [m.chatter_01_create_skill(), 'superpowers', 'docx', 'pptx', 'pdf'],
		resultOptions: [m.chatter_01_text(), 'Markdown', 'JSON', m.chatter_01_web_page()],
		slashCommands: ['/help', '/summarize', '/translate', '/rewrite', '/table', '/extract']
	};

	let {
		darkMode = true,
		activeMenu = null,
		infoOpen = $bindable(true)
	}: { darkMode?: boolean; activeMenu?: { itemTitle?: string } | null; infoOpen?: boolean } = $props();

	let settings = $state<ChatterSettings>(defaultSettings);
	let prompts = $state<{ id: string; title: string; content: string; updatedAt: string }[]>([]);

	let selectedAgent = $state(defaultSettings.agents[0]);
	let selectedModel = $state(defaultSettings.models[0]);
	let savedAgent = '';
	let savedModels: Record<string, string> = {};
	let selectionStorageKey = '';
	let selectedResult = $state(defaultSettings.resultOptions[0]);
	let selectedSkill = $state(defaultSettings.skills[1]);

	// Each harness decides which models it offers, so a harness-backed agent
	// lists the harness's own models (Claude Code: the Anthropic models of the
	// signed-in account). Other agents keep the configured list.
	let harnessModels = $state<Record<string, ModelChoice[]>>({});
	let modelsStatus = $state<'ready' | 'loading' | 'error'>('ready');
	let modelsRequest = 0;
	const selectedHarness = $derived(CHAT_HARNESSES[selectedAgent]);
	// Only harnesses whose gateway accepts permission modes offer the menu.
	let chosenMode = $state<HarnessPermissionMode>('auto');
	const modeChoices = $derived(HARNESS_MODES[selectedHarness] ?? []);
	const selectedMode = $derived(modeChoices.includes(chosenMode) ? chosenMode : 'default');
	const modelChoices = $derived<ModelChoice[]>(
		selectedHarness
			? (harnessModels[selectedHarness] ?? [])
			: settings.models.map((model) => ({ value: model, label: model }))
	);

	const geminiUnavailable = $derived(
		selectedAgent === GEMINI_AGENT &&
			(modelsStatus !== 'ready' || !modelChoices.some((choice) => choice.value === selectedModel))
	);

	let infoWidth = $state(410);
	const infoMin = 280;
	const infoMax = 560;
	// Detached mode: the panel floats over the page; null means docked on the right.
	const floatMinW = 280;
	const floatMinH = 200;
	let infoFloat = $state<{ x: number; y: number; w: number; h: number } | null>(null);

	function clampFloat(f: { x: number; y: number; w: number; h: number }) {
		const w = Math.max(floatMinW, Math.min(f.w, window.innerWidth));
		const h = Math.max(floatMinH, Math.min(f.h, window.innerHeight));
		return {
			w, h,
			x: Math.max(0, Math.min(f.x, window.innerWidth - w)),
			y: Math.max(0, Math.min(f.y, window.innerHeight - h))
		};
	}

	function detachInfo(e: MouseEvent) {
		const r = (e.currentTarget as HTMLElement).closest('[data-info-panel]')?.getBoundingClientRect();
		infoFloat = clampFloat({
			x: (r?.left ?? window.innerWidth - infoWidth - 40) - 24,
			y: (r?.top ?? 80) + 24,
			w: infoWidth,
			h: Math.min(r?.height ?? 600, window.innerHeight - 120)
		});
	}

	function startFloatDrag(e: PointerEvent) {
		if (!infoFloat || (e.target as HTMLElement).closest('button')) return;
		const start = { ...infoFloat };
		const sx = e.clientX, sy = e.clientY;
		const move = (ev: PointerEvent) => {
			infoFloat = clampFloat({ ...start, x: start.x + ev.clientX - sx, y: start.y + ev.clientY - sy });
		};
		const up = () => {
			window.removeEventListener('pointermove', move);
			window.removeEventListener('pointerup', up);
		};
		window.addEventListener('pointermove', move);
		window.addEventListener('pointerup', up);
		e.preventDefault();
	}

	function startFloatResize(e: PointerEvent, edge: string) {
		if (!infoFloat) return;
		const start = { ...infoFloat };
		const sx = e.clientX, sy = e.clientY;
		const move = (ev: PointerEvent) => {
			const dx = ev.clientX - sx, dy = ev.clientY - sy;
			let { x, y, w, h } = start;
			if (edge.includes('e')) w = start.w + dx;
			if (edge.includes('s')) h = start.h + dy;
			if (edge.includes('w')) { w = Math.max(floatMinW, start.w - dx); x = start.x + start.w - w; }
			if (edge.includes('n')) { h = Math.max(floatMinH, start.h - dy); y = start.y + start.h - h; }
			infoFloat = clampFloat({ x, y, w, h });
		};
		const up = () => {
			window.removeEventListener('pointermove', move);
			window.removeEventListener('pointerup', up);
		};
		window.addEventListener('pointermove', move);
		window.addEventListener('pointerup', up);
		e.preventDefault();
		e.stopPropagation();
	}

	const resizeEdges: Record<string, string> = {
		n: 'inset-x-2 top-0 h-1.5 cursor-ns-resize', s: 'inset-x-2 bottom-0 h-1.5 cursor-ns-resize',
		e: 'inset-y-2 right-0 w-1.5 cursor-ew-resize', w: 'inset-y-2 left-0 w-1.5 cursor-ew-resize',
		ne: 'right-0 top-0 h-3 w-3 cursor-nesw-resize', nw: 'left-0 top-0 h-3 w-3 cursor-nwse-resize',
		se: 'bottom-0 right-0 h-3 w-3 cursor-nwse-resize', sw: 'bottom-0 left-0 h-3 w-3 cursor-nesw-resize'
	};

	let isDraggingInfo = false;
	let dragStartX = 0;
	let dragStartWidth = 0;

	let sessions = $state<ChatSession[]>([
		{ id: 'local-1', title: m.chatter_01_new_session(), dialogs: [] }
	]);
	let activeSessionId = $state('local-1');
	let draft = $state('');
	let composerRef = $state<ChatComposer>();
	let skillNames = $state<string[]>([]);
	let skillNamesHarness = '';
	let skillStatus = $state<'idle' | 'loading' | 'ready' | 'error'>('idle');
	let skillQuery = $state<string | null>(null);
	let skillStart = 0;
	let skillEnd = 0;
	let skillIndex = $state(0);
	const skillMatches = $derived(skillQuery === null ? [] : skillNames.filter((name) => name.toLowerCase().includes(skillQuery!.toLowerCase())));

	async function updateSkillPicker(el?: HTMLTextAreaElement) {
		const target = el ?? composerRef?.getTextarea();
		if (!target) { skillQuery = null; return; }
		const end = target.selectionStart;
		const match = target.value.slice(0, end).match(/(?:^|\s)\$([a-zA-Z0-9_-]*)$/);
		if (!match) { skillQuery = null; return; }
		skillStart = end - match[1].length - 1;
		skillEnd = end;
		skillQuery = match[1];
		skillIndex = 0;
		const harness = selectedHarness ?? 'codex';
		if (skillStatus === 'idle' || skillStatus === 'error' || skillNamesHarness !== harness) {
			skillStatus = 'loading';
			skillNamesHarness = harness;
			try { skillNames = await listHarnessSkills(harness); skillStatus = 'ready'; }
			catch { skillStatus = 'error'; }
		}
	}

	function insertSkill(name: string) {
		const inserted = `${skillPrefix(selectedHarness ?? 'codex')}${name} `;
		draft = draft.slice(0, skillStart) + inserted + draft.slice(skillEnd);
		skillQuery = null;
		composerRef?.focusAt(skillStart + inserted.length);
	}

	function skillKeydown(event: KeyboardEvent) {
		if (skillQuery === null) return;
		if (event.key === 'Escape') { event.preventDefault(); skillQuery = null; }
		else if (skillMatches.length && (event.key === 'ArrowDown' || event.key === 'ArrowUp')) {
			event.preventDefault();
			skillIndex = (skillIndex + (event.key === 'ArrowDown' ? 1 : -1) + skillMatches.length) % skillMatches.length;
		} else if (skillMatches.length && (event.key === 'Enter' || event.key === 'Tab')) {
			event.preventDefault(); insertSkill(skillMatches[skillIndex] ?? skillMatches[0]);
		}
	}

	let infoTab = $state<'dialog' | 'context' | 'settings' | 'explorer'>('dialog');
	// The Explorer tab (openspec chat-file-explorer): its remembered place, and a counter that
	// tells it to list its folder again when an assistant turn ends.
	let explorerState = $state<ExplorerSaved | null>(null);
	let explorerReload = $state(0);
	let chatAsk = $state<ExplorerAsk | undefined>();
	// Workspaces: the folder new harness sessions work in (openspec chat-workspaces).
	let workspaces = $state<Workspace[]>([]);
	let selectedWorkspaceId = $state<number | null>(null);

	async function loadWorkspaces() {
		const list = await filesApi.workspaces().catch(() => null);
		workspaces = list?.workspaces ?? [];
		pickWorkspace();
	}
	// Keeps the chosen workspace if it still exists, else the one used last. Runs after the list loads
	// and after saved tab state is restored, whichever finishes last.
	function pickWorkspace() {
		if (!workspaces.length || workspaces.some((ws) => ws.id === selectedWorkspaceId)) return;
		const used = [...workspaces].sort((a, b) => String(b.last_used_at ?? '').localeCompare(String(a.last_used_at ?? '')));
		selectedWorkspaceId = used[0]?.id ?? null;
	}
	let sessionView = $state<'tabs' | 'grid'>('tabs');
	// Display settings kept per user in the browser (default view, card size, remembered card sizes).
	let displayPrefs = $state<ChatDisplayPrefs>({ ...DEFAULT_PREFS, cardSizes: {} });
	let displaySettingsOpen = $state(false);
	let draggedSessionId = $state<string | null>(null);

	const chatBg = $derived(darkMode ? '#171B26' : '#F2F4F7');
	const cardBg = $derived(darkMode ? '#1F2333' : '#FFFFFF');
	const surface2 = $derived(darkMode ? '#252A3A' : '#ECEEF2');
	const borderColor = $derived(darkMode ? '#2D3348' : '#E4E6EB');
	const accent = $derived(darkMode ? '#818CF8' : '#6366F1');
	const accentTint = $derived(darkMode ? 'rgba(129,140,248,0.15)' : 'rgba(99,102,241,0.10)');
	const textPrimary = $derived(darkMode ? '#E2E8F0' : '#111827');
	const textSecondary = $derived(darkMode ? '#94A3B8' : '#6B7280');
	const textMuted = $derived(darkMode ? '#64748B' : '#9CA3AF');

	// Tabs of the selected agent: harness tabs for a harness-backed agent,
	// the configured chat sessions otherwise.
	const visibleSessions = $derived(
		sessions.filter((session) => (session.harness ?? '') === (selectedHarness ?? ''))
	);
	const activeSession = $derived(
		visibleSessions.find((session) => session.id === activeSessionId) ?? visibleSessions[0]
	);
	let harnessSessionList = $state<HarnessSession[]>([]);

	// Commands the Chat page handles itself come first.
	const SEND_PAGE = '/send-page';
	const slashMatches = $derived(
		draft.startsWith('/')
			? [SEND_PAGE, OPEN_PAGE_COMMAND, ...settings.slashCommands.filter((c) => c !== OPEN_PAGE_COMMAND && c !== SEND_PAGE)].filter((command) =>
					command.toLowerCase().includes(draft.toLowerCase())
				)
			: []
	);

	const composerTheme = $derived({ cardBg, surface2, borderColor, textPrimary, textSecondary, accent, accentTint });

	const harnessColors = $derived({ cardBg, surface2, borderColor, accent, accentTint, textPrimary, textSecondary, textMuted });
	let commandNotice = $state<string | null>(null);
	// /send-page (openspec send-page-and-page-actions): the page captured for the next message.
	let attachedPage = $state<CapturedPage | null>(null);
	// Harnesses whose gateway accepts the picture: the server's list, else the client fallback.
	let harnessTakesPictures = $state<Set<string>>(new Set(HARNESS_TAKES_PICTURES));
	// The mounted page tabs' functions, by session ID.
	const pageTabs = new Map<string, PageTabApi>();
	let pageTabsRestored = false;
	let savedPageTabsJson = '';
	let stateUserId = '';
	let scrollPositions = $state<Record<string, number>>({});
	let conversationPane: HTMLDivElement;
	let restoringScroll = false;
	// The last event number of each running turn, by tab, saved with the view: when
	// the page is remounted mid-turn (a reload, or Vite reloading this file after the
	// agent edited it), the new page follows the turn again instead of losing the rest.
	let runningTurns = $state<Record<string, number>>({});
	// Stops this page's streams when it goes away; the turns keep running on the harness.
	const following = new AbortController();

	// Keeps page tabs across a browser reload (after the saved ones are restored).
	$effect(() => {
		const tabs: SavedPageTab[] = sessions.flatMap((session) =>
			session.page && session.harness
				? [
						{
							id: session.id,
							title: session.title,
							harness: session.harness,
							harnessSessionId: session.harnessSessionId,
							address: session.page.address,
							showIds: session.page.showIds
						}
					]
				: []
		);
		const json = JSON.stringify(tabs);
		if (!pageTabsRestored || json === savedPageTabsJson) return;
		savedPageTabsJson = json;
		savePageTabs(tabs);
	});

	// Persist the view independently of the API; never overwrite it with startup defaults.
	$effect(() => {
		if (!chatReady) return;
		saveChatState(stateUserId, {
			sessions: sessions.map((session) => ({
				id: session.id, title: session.title, harness: session.harness,
				harnessSessionId: session.harnessSessionId, provider: session.provider, workspaceId: session.workspaceId,
				page: session.page ? { address: session.page.address, showIds: session.page.showIds } : undefined
			})),
			activeSessionId, agent: selectedAgent, model: selectedModel, draft,
			result: selectedResult, skill: selectedSkill, infoOpen, infoTab, infoWidth, infoFloat, scrollPositions, sessionView, cardSizes,
			explorer: explorerState ?? undefined, workspaceId: selectedWorkspaceId ?? undefined,
			running: Object.keys(runningTurns).length ? { ...runningTurns } : undefined
		});
	});

	// Remembers each card's size by harness session, so it comes back when the session is reopened.
	$effect(() => {
		if (!chatReady) return;
		const sizes = { ...untrack(() => displayPrefs.cardSizes) };
		for (const session of sessions) {
			const size = cardSizes[session.id];
			if (size) sizes[session.harnessSessionId ?? session.id] = size;
		}
		if (JSON.stringify(sizes) === JSON.stringify(untrack(() => displayPrefs.cardSizes))) return;
		displayPrefs = { ...untrack(() => displayPrefs), cardSizes: sizes };
	});

	$effect(() => {
		if (!chatReady) return;
		saveDisplayPrefs(stateUserId, displayPrefs);
	});

	// Only the ID: the session object is replaced on every new item, and the
	// position must not be reset then (stickToBottom follows the output).
	const activeId = $derived(activeSession?.id);
	$effect(() => {
		const id = activeId;
		if (!chatReady || !id || !conversationPane) return;
		const top = untrack(() => scrollPositions[id] ?? 0);
		restoringScroll = true;
		void tick().then(() => {
			conversationPane.scrollTop = top;
			conversationPane.dispatchEvent(new Event(POSITION_RESTORED));
			requestAnimationFrame(() => { restoringScroll = false; });
		});
	});

	onMount(async () => {
		void loadWorkspaces();
		getHarnessCapabilities()
			.then((caps) => (harnessTakesPictures = new Set(caps.harnessTakesPictures)))
			.catch(() => {
				// Keep the client fallback when the capabilities endpoint is unavailable.
			});
		const userId = appAuthStore.getUser()?.id;
		stateUserId = String(userId ?? 'anonymous');
		const savedView = loadChatState(stateUserId);
		displayPrefs = loadDisplayPrefs(stateUserId);
		// A view saved for this browser tab wins; otherwise the user's default applies.
		sessionView = displayPrefs.defaultView;
		if (userId) {
			selectionStorageKey = `chenweb:chatter:${userId}:selection`;
			try {
				const saved = JSON.parse(localStorage.getItem(selectionStorageKey) ?? 'null');
				if (typeof saved?.agent === 'string') savedAgent = saved.agent;
				if (saved?.models && typeof saved.models === 'object' && !Array.isArray(saved.models)) {
					savedModels = Object.fromEntries(Object.entries(saved.models).filter(([, value]) => typeof value === 'string')) as Record<string, string>;
				}
			} catch { /* Ignore unavailable or invalid browser storage. */ }
		}
		if (savedView) {
			savedAgent = savedView.agent;
			selectedModel = savedView.model;
			savedModels[savedView.agent] = savedView.model;
		}
		await Promise.all([loadSettings(), loadPrompts(), loadSlashCommands(), loadSessions()]);
		if (savedView) await restoreChatView(savedView);
		else await restorePageTabs();
		chatReady = true;
	});

	// Another page (Harness Sessions) asked to open a session here: switch to
	// the harness's agent, then open the session as the Sessions menu does.
	let chatReady = $state(false);
	$effect(() => {
		if (!chatReady || !chatOpen.request) return;
		const request = chatOpen.take();
		const agent = request ? chatAgentForHarness(request.harness) : '';
		if (!request || !agent) return;
		selectedAgent = agent;
		saveSelection();
		void loadModels();
		void openHarnessSession(
			{ sessionId: request.sessionId, title: request.title, firstPrompt: '', lastModified: 0, live: false },
			request.harness
		);
	});

	function saveSelection() {
		if (!selectionStorageKey) return;
		try {
			localStorage.setItem(selectionStorageKey, JSON.stringify({ agent: selectedAgent, models: savedModels }));
		} catch { /* Chat remains usable when browser storage is unavailable. */ }
	}

	function startInfoDrag(e: MouseEvent) {
		isDraggingInfo = true;
		dragStartX = e.clientX;
		dragStartWidth = infoWidth;
		document.addEventListener('mousemove', onMouseMove);
		document.addEventListener('mouseup', onMouseUp);
		e.preventDefault();
	}

	function onMouseMove(e: MouseEvent) {
		if (!isDraggingInfo) return;
		const delta = dragStartX - e.clientX;
		infoWidth = Math.max(infoMin, Math.min(infoMax, dragStartWidth + delta));
	}

	function onMouseUp() {
		isDraggingInfo = false;
		document.removeEventListener('mousemove', onMouseMove);
		document.removeEventListener('mouseup', onMouseUp);
	}

	async function loadSettings() {
		try {
			const res = await chatterService.getSettings();
			settings = {
				...defaultSettings,
				...res.settings
			};
			// Gateway-served harnesses stay in the menu even if a saved list predates them.
			settings = { ...settings, agents: mergeChatAgents(settings.agents) };
			selectedResult = settings.resultOptions[0] ?? selectedResult;
			selectedSkill = settings.skills[0] ?? selectedSkill;
		} catch {
			settings = defaultSettings;
		}
		selectedAgent = settings.agents.includes(savedAgent) ? savedAgent : (settings.agents[0] ?? selectedAgent);
		ensureActiveTab();
		await loadModels();
	}

	function selectAgent(agent: string) {
		selectedAgent = agent;
		saveSelection();
		ensureActiveTab();
		void loadModels();
	}

	function updateSession(id: string, change: (session: ChatSession) => ChatSession) {
		sessions = sessions.map((session) => (session.id === id ? change(session) : session));
	}

	function addNotice(id: string, detail: string) {
		updateSession(id, (session) => ({
			...session,
			items: [
				...(session.items ?? []),
				{ kind: 'notice', id: `notice-${Date.now()}`, code: 'error', detail }
			]
		}));
	}

	function newHarnessTab(harness: string, existing?: { sessionId?: string; title?: string; workspaceId?: number }): string {
		const id = `harness-${Date.now()}-${Math.random().toString(36).slice(2, 7)}`;
		sessions = [
			...sessions,
			{
				id,
				title: existing?.title || m.chatter_01_new_session(),
				dialogs: [],
				harness,
				harnessSessionId: existing?.sessionId,
				workspaceId: existing?.workspaceId ?? selectedWorkspaceId ?? undefined,
				items: []
			}
		];
		activeSessionId = id;
		return id;
	}

	function newPageTab(harness: string, title: string, address: string, saved?: SavedPageTab): string {
		const id = saved?.id ?? `page-${Date.now()}-${Math.random().toString(36).slice(2, 7)}`;
		sessions = [
			...sessions,
			{
				id,
				title,
				dialogs: [],
				harness,
				harnessSessionId: saved?.harnessSessionId,
				workspaceId: selectedWorkspaceId ?? undefined,
				items: [],
				page: { startAddress: address, address, showIds: saved?.showIds ?? false, reloadHint: false }
			}
		];
		return id;
	}

	function updatePage(id: string, change: PageChange) {
		updateSession(id, (session) => (session.page ? { ...session, page: { ...session.page, ...change } } : session));
	}

	// `/open-page <path> [tab-name]`: handled here, never sent to the harness.
	function openPage(command: OpenPageCommand): boolean {
		if (command.kind === 'error') {
			commandNotice =
				command.error === 'other-site' ? m.chatter_01_open_page_other_site() : m.chatter_01_open_page_usage();
			return false;
		}
		if (!selectedHarness) {
			commandNotice = m.chatter_01_open_page_needs_harness();
			return false;
		}
		sessionView = 'tabs';
		activeSessionId = newPageTab(selectedHarness, command.title, command.address);
		return true;
	}

	// Brings back the page tabs saved before a browser reload, with their
	// conversations as the harness stored them.
	async function restorePageTabs() {
		const saved = loadPageTabs();
		pageTabsRestored = true;
		for (const tab of saved) {
			newPageTab(tab.harness, tab.title, tab.address, tab);
			if (tab.harness === selectedHarness) activeSessionId = tab.id;
		}
		await Promise.all(
			saved.map(async (tab) => {
				if (!tab.harnessSessionId) return;
				try {
					const workspaceId = sessions.find((session) => session.id === tab.id)?.workspaceId;
					const messages = await getHarnessMessages(tab.harness, tab.harnessSessionId, workspaceId);
					updateSession(tab.id, (session) => ({ ...session, items: itemsFromHistory(messages) }));
				} catch (error) {
					addNotice(tab.id, error instanceof Error ? error.message : String(error));
				}
			})
		);
	}

	async function restoreChatView(saved: SavedChatState) {
		// Replace startup tabs, keeping the saved order, even if the API is temporarily down.
		sessions = saved.sessions.map((tab) => ({
			id: tab.id, title: tab.title, harness: tab.harness, harnessSessionId: tab.harnessSessionId, provider: tab.provider, workspaceId: tab.workspaceId,
			dialogs: [], items: [], running: false,
			page: tab.page ? { startAddress: tab.page.address, ...tab.page, reloadHint: false } : undefined
		}));
		activeSessionId = saved.activeSessionId;
		draft = saved.draft;
		selectedResult = saved.result;
		selectedSkill = saved.skill;
		infoOpen = saved.infoOpen;
		infoTab = saved.infoTab;
		explorerState = saved.explorer ?? null;
		selectedWorkspaceId = saved.workspaceId ?? null;
		pickWorkspace();
		infoWidth = saved.infoWidth;
		infoFloat = saved.infoFloat ? clampFloat(saved.infoFloat) : null;
		sessionView = saved.sessionView === 'grid' ? 'grid' : 'tabs';
		cardSizes = saved.cardSizes ?? {};
		scrollPositions = saved.scrollPositions;
		pageTabsRestored = true;
		ensureActiveTab();
		await Promise.all(sessions.map(async (tab) => {
			if (tab.harness && tab.harnessSessionId) {
				try {
					const messages = await getHarnessMessages(tab.harness, tab.harnessSessionId, tab.workspaceId);
					updateSession(tab.id, (session) => ({ ...session, items: itemsFromHistory(messages) }));
				} catch (error) {
					addNotice(tab.id, error instanceof Error ? error.message : String(error));
				}
			} else if (!tab.harness && !tab.id.startsWith('local-')) await loadDialogs(tab.id);
		}));
		for (const [tabId, after] of Object.entries(saved.running ?? {})) void resumeTurn(tabId, after);
	}

	// Show IDs: a clicked badge's ID goes into the message box at the cursor.
	function insertAtCursor(text: string) {
		const el = composerRef?.getTextarea();
		const start = el?.selectionStart ?? draft.length;
		const end = el?.selectionEnd ?? start;
		const before = draft.slice(0, start);
		const inserted = `${before && !/\s$/.test(before) ? ' ' : ''}${text} `;
		draft = before + inserted + draft.slice(end);
		const caret = start + inserted.length;
		composerRef?.focusAt(caret);
	}

	// Keeps a tab of the selected agent active; a harness always has one.
	function ensureActiveTab() {
		if (visibleSessions.some((session) => session.id === activeSessionId)) return;
		if (visibleSessions.length) {
			activeSessionId = visibleSessions[0].id;
		} else if (selectedHarness) {
			newHarnessTab(selectedHarness);
		}
	}

	async function loadHarnessSessions() {
		if (!selectedHarness) return;
		try {
			harnessSessionList = await listHarnessSessions(selectedHarness, 30, selectedWorkspaceId ?? undefined);
		} catch {
			harnessSessionList = [];
		}
	}

	// Opens a session the harness keeps (from this page, a terminal or an IDE)
	// and shows its history as the harness stored it.
	async function openHarnessSession(entry: HarnessSession, harness = selectedHarness) {
		if (!harness) return;
		const open = sessions.find(
			(session) => session.harness === harness && session.harnessSessionId === entry.sessionId && (session.workspaceId ?? null) === selectedWorkspaceId
		);
		if (open) {
			activeSessionId = open.id;
			return;
		}
		const id = newHarnessTab(harness, {
			sessionId: entry.sessionId,
			title: entry.title || entry.firstPrompt || '',
			workspaceId: selectedWorkspaceId ?? undefined
		});
		try {
			const messages = await getHarnessMessages(harness, entry.sessionId, selectedWorkspaceId ?? undefined);
			updateSession(id, (session) => ({ ...session, items: itemsFromHistory(messages) }));
		} catch (error) {
			addNotice(id, error instanceof Error ? error.message : String(error));
		}
	}

	async function sendHarnessMessage(input: string, sessionId = activeSession?.id, page: CapturedPage | null = null) {
		const tab = sessions.find((session) => session.id === sessionId);
		if (!tab?.harness || tab.running || geminiUnavailable) return;
		// A session keeps the provider it started with: a model of another
		// provider goes to a new session.
		if (!tab.page && tab.harnessSessionId && tab.provider !== undefined && tab.provider !== providerOfModel(selectedModel)) {
			const fresh = newHarnessTab(tab.harness, { workspaceId: tab.workspaceId });
			addNotice(fresh, m.chatter_01_new_session_for_provider());
			return sendHarnessMessage(input, fresh, page);
		}
		const { id, harness } = tab;
		input = toHarnessSkillSyntax(harness, input);
		// A page tab adds the page and the source lines of the IDs mentioned.
		const pageTab = tab.page ? pageTabs.get(id) : undefined;
		const sendPicture = Boolean(page?.picture && harnessTakesPictures.has(harness));
		followOutput();
		let message = pageTab ? withPageContext(input, pageTab.pageContext(input)) : input;
		if (page) {
			message = withPageContext(
				input,
				buildPageContext({ ...page, text: input, page: { ...page.page, picture: sendPicture } })
			);
		}
		updateSession(id, (session) => ({
			...session,
			running: true,
			title: session.page || session.harnessSessionId || session.items?.length ? session.title : input.slice(0, 40),
			items: [
				...(session.items ?? []),
				{
					kind: 'user',
					id: `user-${Date.now()}`,
					text: message,
					picture: sendPicture ? `data:${page!.picture!.mediaType};base64,${page!.picture!.data}` : undefined,
					pictureNote: page?.picture && !sendPicture ? m.page_chat_picture_not_sent({ agent: selectedAgent }) : undefined
				}
			]
		}));
		// Send a model only when it comes from this harness's own list.
		const model = modelChoices.some((choice) => choice.value === selectedModel)
			? selectedModel
			: undefined;
		const toolNames: string[] = [];
		runningTurns = { ...runningTurns, [id]: -1 };
		try {
			await streamHarnessTurn(
				harness,
				{
					session_id: tab.harnessSessionId,
					message,
					model,
					permission_mode: modeChoices.length ? selectedMode : undefined,
					workspace_id: tab.workspaceId,
					image: sendPicture ? { media_type: page!.picture!.mediaType, data: page!.picture!.data } : undefined
				},
				(event, eventId) => onTurnEvent(id, harness, event, eventId, toolNames),
				following.signal
			);
		} catch (error) {
			if (following.signal.aborted) return;
			addNotice(id, error instanceof HarnessRequestError && error.code === 'assistant_not_available'
				? notAvailableText(error)
				: m.chatter_01_harness_unavailable({
					agent: selectedAgent,
					detail: error instanceof Error ? error.message : String(error),
					loc: 'MID-20261128-64'
				}));
		} finally {
			if (!following.signal.aborted) endTurn(id, toolNames);
		}
	}

	/** One streamed event of a turn in tab id; eventId is its number, for following the turn again after a remount. */
	function onTurnEvent(id: string, harness: string, event: HarnessEvent, eventId: number, toolNames: string[]) {
		if (event.type === 'tool_use') toolNames.push(event.name);
		runningTurns = { ...runningTurns, [id]: eventId };
		updateSession(id, (session) => ({
			...session,
			harnessSessionId: event.type === 'session' ? event.sessionId : session.harnessSessionId,
			provider: event.type === 'session'
				? (event.provider ?? (harness === 'pi' || harness === 'gemini' ? providerOfModel(event.model) : ''))
				: session.provider,
			items: applyEvent(session.items ?? [], event)
		}));
	}

	function forgetTurn(id: string) {
		runningTurns = Object.fromEntries(Object.entries(runningTurns).filter(([tabId]) => tabId !== id));
	}

	function endTurn(id: string, toolNames: string[]) {
		forgetTurn(id);
		updateSession(id, (session) => ({ ...session, running: false }));
		explorerReload += 1;
		if (sessions.find((session) => session.id === id)?.page) {
			const next = afterTurn(toolNames);
			if (next === 'reload') pageTabs.get(id)?.reload();
			else if (next === 'highlight') updatePage(id, { reloadHint: true });
		}
	}

	/** Follows a turn that was still running when the page was remounted, from event number after. */
	async function resumeTurn(tabId: string, after: number) {
		const tab = sessions.find((session) => session.id === tabId);
		if (!tab?.harness || !tab.harnessSessionId) return forgetTurn(tabId);
		const { harness, harnessSessionId, workspaceId } = tab;
		const toolNames: string[] = [];
		runningTurns = { ...runningTurns, [tabId]: after };
		updateSession(tabId, (session) => ({ ...session, running: true }));
		try {
			const followed = await followHarnessTurn(
				harness,
				harnessSessionId,
				after,
				(event, eventId) => onTurnEvent(tabId, harness, event, eventId, toolNames),
				workspaceId,
				following.signal
			);
			if (!followed) {
				// The turn ended before this page could follow it: show what it stored.
				const messages = await getHarnessMessages(harness, harnessSessionId, workspaceId);
				updateSession(tabId, (session) => ({ ...session, items: itemsFromHistory(messages) }));
			}
		} catch (error) {
			if (following.signal.aborted) return;
			addNotice(tabId, m.chatter_01_resume_failed({
				detail: error instanceof Error ? error.message : String(error),
				loc: 'MID-20261217-55'
			}));
		} finally {
			if (!following.signal.aborted) endTurn(tabId, toolNames);
		}
	}

	onDestroy(() => following.abort());

	async function stopHarnessTurn() {
		const tab = activeSession;
		if (!tab?.harness || !tab.harnessSessionId) return;
		try {
			await interruptHarnessTurn(tab.harness, tab.harnessSessionId, tab.workspaceId);
		} catch (error) {
			addNotice(tab.id, error instanceof Error ? error.message : String(error));
		}
	}

	async function decideHarness(requestId: string, decision: HarnessDecision) {
		const tab = activeSession;
		if (!tab?.harness || !tab.harnessSessionId) return;
		try {
			await decideHarnessPermission(tab.harness, tab.harnessSessionId, requestId, decision, tab.workspaceId);
			updateSession(tab.id, (session) => ({
				...session,
				items: withDecision(session.items ?? [], requestId, decision.behavior === 'allow')
			}));
		} catch (error) {
			addNotice(tab.id, error instanceof Error ? error.message : String(error));
		}
	}

	function geminiAccountChanged() {
		if (selectedAgent !== GEMINI_AGENT) return;
		if (activeSession?.harnessSessionId || activeSession?.running) newHarnessTab('gemini');
		void loadModels();
	}

	// Fills the model menu for the selected agent and keeps the selection valid.
	async function loadModels() {
		const harness = CHAT_HARNESSES[selectedAgent];
		const request = ++modelsRequest;
		if (harness === 'gemini' || (harness && !harnessModels[harness])) {
			modelsStatus = 'loading';
			try {
				const models = await listHarnessModels(harness);
				if (request !== modelsRequest) return;
				harnessModels = {
					...harnessModels,
					[harness]: models.map((model) => ({
						value: model.value,
						label: model.displayName,
						description: model.plan ? `${model.description} ${model.plan}`.trim() : model.description,
						provider: model.provider
					}))
				};
			} catch {
				if (request === modelsRequest) modelsStatus = 'error';
				return;
			}
		}
		if (request !== modelsRequest) return;
		modelsStatus = 'ready';
		const savedModel = savedModels[selectedAgent];
		selectedModel = modelChoices.some((choice) => choice.value === savedModel)
			? savedModel : (modelChoices[0]?.value ?? '');
	}

	async function loadPrompts() {
		try {
			const res = await chatterService.getPrompts();
			prompts = res.prompts;
		} catch {
			prompts = [
				{
					id: 'prompt-local-1',
					title: m.chatter_01_summarize_this_conversation(),
					content: m.chatter_01_summarize_this_conversation_in_bullet(),
					updatedAt: '2026-03-13T22:00:00Z'
				},
				{
					id: 'prompt-local-2',
					title: m.chatter_01_write_implementation_plan(),
					content: m.chatter_01_create_a_step_by_step(),
					updatedAt: '2026-03-13T20:00:00Z'
				}
			];
		}
	}

	async function loadSlashCommands() {
		try {
			const res = await chatterService.getSlashCommands();
			if (res.commands?.length) {
				settings = { ...settings, slashCommands: res.commands };
			}
		} catch {
			// use defaults
		}
	}

	async function loadSessions() {
		try {
			const res = await chatterService.listSessions();
			if (res.sessions?.length) {
				// Stored chats have no harness. Keep tabs created while settings
				// and this request were loading in parallel.
				sessions = [
					...sessions.filter((session) => session.harness),
					...res.sessions.map((session) => ({
						id: session.id,
						title: session.title,
						dialogs: []
					}))
				];
				if (!selectedHarness) activeSessionId = res.sessions[0].id;
				await loadDialogs(res.sessions[0].id);
			}
		} catch {
			// keep local fallback
		}
	}

	async function loadDialogs(sessionId: string) {
		try {
			const res = await chatterService.getDialogs(sessionId);
			sessions = sessions.map((session) =>
				session.id === sessionId ? { ...session, dialogs: res.dialogs } : session
			);
		} catch {
			// keep local fallback
		}
	}

	async function newSession() {
		if (selectedHarness) {
			newHarnessTab(selectedHarness);
			return;
		}
		try {
			const res = await chatterService.createSession();
			const next = {
				id: res.session.id,
				title: res.session.title,
				dialogs: [] as ChatterDialogItem[]
			};
			sessions = [...sessions, next];
			activeSessionId = next.id;
		} catch {
			const id = `local-${Date.now()}`;
			const next = {
				id,
				title: m.chatter_01_session({ value: sessions.length + 1 }),
				dialogs: [] as ChatterDialogItem[]
			};
			sessions = [...sessions, next];
			activeSessionId = id;
		}
	}

	function closeSession(sessionId: string) {
		// A harness tab can always close (its session stays in the harness);
		// the configured chat keeps at least one tab.
		if (!selectedHarness && visibleSessions.length <= 1) return;
		sessions = sessions.filter((session) => session.id !== sessionId);
		ensureActiveTab();
	}

	// Card sizes in the grid. Cards in one row always share a height.
	const MIN_CARD_WIDTH = 280;
	const MIN_CARD_HEIGHT = 160;
	let sessionGrid = $state<HTMLDivElement>();

	// Shows the end of a conversation and keeps following it as it grows, until
	// the user scrolls up. Only the user's own scrolling (wheel, touch, scrollbar
	// drag, keys) stops the following: our own scrolls to the end fire scroll
	// events after the content has grown again, so their position says nothing.
	// A send dispatches FOLLOW_OUTPUT to ask for the end.
	const FOLLOW_OUTPUT = 'chat-follow-output';
	const POSITION_RESTORED = 'chat-position-restored';
	function stickToBottom(node: HTMLElement) {
		let stuck = true;
		let userUntil = 0; // wheel and key scrolls take effect for a short while
		let dragging = false; // a scrollbar or touch drag holds until released
		const atEnd = () => node.scrollHeight - node.scrollTop - node.clientHeight < 40;
		const toEnd = () => { node.scrollTop = node.scrollHeight; };
		const userScrolled = () => { userUntil = performance.now() + 400; };
		const onScroll = () => {
			if (atEnd()) stuck = true;
			else if (dragging || performance.now() < userUntil) stuck = false;
		};
		const onDown = () => { dragging = true; userScrolled(); };
		const onUp = () => { dragging = false; };
		const onFollow = () => { stuck = true; toEnd(); };
		const onLoad = () => { if (stuck) toEnd(); };
		// A restored position follows the output only if it was at the end.
		const onRestored = () => { stuck = atEnd(); };
		const observer = new MutationObserver(() => { if (stuck) toEnd(); });
		observer.observe(node, { childList: true, subtree: true, characterData: true });
		node.addEventListener('scroll', onScroll);
		node.addEventListener('wheel', userScrolled, { passive: true });
		node.addEventListener('keydown', userScrolled);
		node.addEventListener('pointerdown', onDown);
		node.addEventListener('touchstart', onDown, { passive: true });
		window.addEventListener('pointerup', onUp);
		window.addEventListener('touchend', onUp);
		window.addEventListener('pointercancel', onUp);
		// Pictures and other media change the height when they load, without a DOM change.
		node.addEventListener('load', onLoad, true);
		node.addEventListener(FOLLOW_OUTPUT, onFollow);
		node.addEventListener(POSITION_RESTORED, onRestored);
		requestAnimationFrame(toEnd);
		return {
			destroy() {
				observer.disconnect();
				node.removeEventListener('scroll', onScroll);
				node.removeEventListener('wheel', userScrolled);
				node.removeEventListener('keydown', userScrolled);
				node.removeEventListener('pointerdown', onDown);
				node.removeEventListener('touchstart', onDown);
				window.removeEventListener('pointerup', onUp);
				window.removeEventListener('touchend', onUp);
				window.removeEventListener('pointercancel', onUp);
				node.removeEventListener('load', onLoad, true);
				node.removeEventListener(FOLLOW_OUTPUT, onFollow);
				node.removeEventListener(POSITION_RESTORED, onRestored);
			}
		};
	}
	// Asks the conversation and the Dialog tab to show the end before new content is added.
	let dialogPane: HTMLDivElement | undefined;
	function followOutput() {
		conversationPane?.dispatchEvent(new Event(FOLLOW_OUTPUT));
		dialogPane?.dispatchEvent(new Event(FOLLOW_OUTPUT));
	}
	let cardSizes = $state<Record<string, { w?: number; h?: number }>>({});
	const cardSizeOf = (session: ChatSession) =>
		cardSizes[session.id] ?? displayPrefs.cardSizes[session.harnessSessionId ?? session.id] ?? {};

	function startCardResize(event: PointerEvent, id: string, edge: 'left' | 'right' | 'top' | 'bottom') {
		const card = event.currentTarget instanceof HTMLElement ? event.currentTarget.parentElement : null;
		if (!card || !sessionGrid) return;
		event.preventDefault();
		event.stopPropagation();
		const handle = event.currentTarget as HTMLElement;
		handle.setPointerCapture(event.pointerId);
		const startX = event.clientX;
		const startY = event.clientY;
		const startW = card.offsetWidth;
		const startH = card.offsetHeight;
		// The cards in the same row as this one, found before anything moves.
		const rowIds = [...sessionGrid.querySelectorAll<HTMLElement>('[data-session-card]')]
			.filter((el) => Math.abs(el.offsetTop - card.offsetTop) < 2)
			.map((el) => el.dataset.sessionCard!);
		const maxW = sessionGrid.clientWidth - 24;
		const move = (e: PointerEvent) => {
			if (edge === 'left' || edge === 'right') {
				const dx = e.clientX - startX;
				const w = Math.round(Math.min(maxW, Math.max(MIN_CARD_WIDTH, startW + (edge === 'right' ? dx : -dx))));
				cardSizes = { ...cardSizes, [id]: { ...cardSizes[id], w } };
			} else {
				const dy = e.clientY - startY;
				const h = Math.round(Math.max(MIN_CARD_HEIGHT, startH + (edge === 'bottom' ? dy : -dy)));
				const next = { ...cardSizes };
				for (const rowId of rowIds) next[rowId] = { ...next[rowId], h };
				cardSizes = next;
			}
		};
		const stop = () => {
			handle.removeEventListener('pointermove', move);
			handle.removeEventListener('pointerup', stop);
			handle.removeEventListener('pointercancel', stop);
		};
		handle.addEventListener('pointermove', move);
		handle.addEventListener('pointerup', stop);
		handle.addEventListener('pointercancel', stop);
	}

	// Moves a session to the place of another one (drag-to-reorder in the grid).
	function moveSession(fromId: string, toId: string) {
		if (fromId === toId) return;
		const from = sessions.findIndex((session) => session.id === fromId);
		const to = sessions.findIndex((session) => session.id === toId);
		if (from < 0 || to < 0) return;
		const next = [...sessions];
		const [moved] = next.splice(from, 1);
		next.splice(to, 0, moved);
		sessions = next;
	}

	function addDialogItem(dialog: ChatterDialogItem) {
		sessions = sessions.map((session) =>
			session.id === activeSessionId
				? { ...session, dialogs: [...session.dialogs, dialog] }
				: session
		);
	}

	async function sendMessage() {
		const input = draft.trim();
		if (!input) return;
		commandNotice = null;

		const command = parseOpenPage(input, location.origin);
		if (command) {
			// A failed command stays in the message box to be corrected.
			if (openPage(command)) draft = '';
			return;
		}

		// /send-page [text]: handled here, never sent to the harness. Alone, it attaches the page to the next message.
		const sendPage = /^\/send-page(?:\s+([\s\S]*))?$/.exec(input);
		if (sendPage) {
			if (!activeSession?.harness) {
				commandNotice = m.page_chat_send_page_needs_agent();
				return;
			}
			draft = '';
			const page = await capturePageForMessage();
			const text = sendPage[1]?.trim();
			if (!text) {
				attachedPage = page;
				return;
			}
			await sendHarnessMessage(text, activeSession.id, page);
			return;
		}

		if (!activeSession || geminiUnavailable) return;
		if (!(await checkAttachments(input, activeSession.harness ? activeSession.workspaceId : undefined))) return;
		if (activeSession.harness) {
			draft = '';
			const page = attachedPage;
			attachedPage = null;
			await sendHarnessMessage(input, activeSession.id, page);
			return;
		}

		followOutput();
		addDialogItem({
			id: `user-${Date.now()}`,
			role: 'user',
			content: input,
			createdAt: new Date().toISOString()
		});

		draft = '';

		try {
			const res = await chatterService.sendMessage(activeSession.id, {
				input,
				model: selectedModel,
				agent: selectedAgent,
				resultType: selectedResult
			});
			addDialogItem(res.dialog);
		} catch {
			addDialogItem({
				id: `assistant-${Date.now()}`,
				role: 'assistant',
				content: m.chatter_01_stub_response_from_with({ selectedAgent, selectedModel }),
				createdAt: new Date().toISOString()
			});
		}
	}

	// An assistant that is not walled off for this user (openspec walled-off-sessions), in the user's
	// language; the server's message ID is kept.
	function notAvailableText(error: HarnessRequestError): string {
		const loc = error.loc ?? 'MID-20261202-65';
		if (error.reason === 'workspace_needed') return m.chatter_01_walled_workspace_needed({ agent: selectedAgent, loc });
		if (error.reason === 'host_workspace') return m.chatter_01_walled_host_workspace({ agent: selectedAgent, loc });
		return m.chatter_01_walled_not_available({ agent: selectedAgent, loc });
	}

	// Checks the message's docN lines before sending: a missing file, or one the user may not see,
	// stops the send. In a walled session a file the assistant cannot reach is warned about. Attached
	// files with unsynced drafts are offered a sync first, since the assistant reads the synced file.
	async function checkAttachments(input: string, workspaceId?: number): Promise<boolean> {
		const paths = docLinePaths(input);
		if (!paths.length) return true;
		let result;
		try {
			result = await filesApi.checkPaths(paths, workspaceId);
		} catch (error) {
			commandNotice = fileErrorText(error);
			return false;
		}
		if (result.problems.length) {
			const numbers = new Map(docLines(input).map((line) => [line.path, `doc${line.n}`]));
			commandNotice = result.problems
				.map((p) => m.chatter_01_doc_line_problem({ line: numbers.get(p.path) ?? p.path, problem: codeText(p.code, p.error, p.loc) }))
				.join(' ');
			return false;
		}
		if (result.warnings?.length) {
			const numbers = new Map(docLines(input).map((line) => [line.path, `doc${line.n}`]));
			const lines = result.warnings.map((w) => numbers.get(w.path) ?? w.path).join(', ');
			const reply = await chatAsk?.ask({
				anchor: composerRef?.getTextarea()?.getBoundingClientRect(),
				title: m.chatter_01_unreachable_title(),
				message: m.chatter_01_unreachable_question({ lines, loc: result.warnings[0].loc }),
				choices: [
					{ value: 'cancel', label: m.fexp_cancel() },
					{ value: 'send', label: m.chatter_01_send_anyway(), primary: true }
				]
			});
			if (!reply || reply.choice !== 'send') return false;
		}
		if (!result.drafts.length) return true;
		const answer = await chatAsk?.ask({
			anchor: composerRef?.getTextarea()?.getBoundingClientRect(),
			title: m.chatter_01_drafts_title(),
			message: `${m.chatter_01_drafts_question({ files: result.drafts.map((d) => d.location.path).join(', ') })} (MID-20261130-09)`,
			choices: [
				{ value: 'cancel', label: m.fexp_cancel() },
				{ value: 'send', label: m.chatter_01_send_anyway() },
				{ value: 'sync', label: m.chatter_01_sync_and_send(), primary: true }
			]
		});
		if (!answer) return false;
		if (answer.choice === 'send') return true;
		for (const ref of result.drafts) {
			try {
				const { draft: saved } = await filesApi.getDraft(ref.location);
				if (saved) await filesApi.sync(ref.location, saved.body, saved.base_fingerprint);
			} catch (error) {
				commandNotice = m.chatter_01_doc_line_problem({ line: ref.location.path, problem: fileErrorText(error) });
				return false;
			}
		}
		explorerReload += 1;
		return true;
	}

	function attachPaths(paths: string[]) {
		draft = appendDocLines(draft, paths);
		void tick().then(() => {
			composerRef?.focusAt(draft.length);
		});
	}

	function openExplorer() {
		infoOpen = true;
		infoTab = 'explorer';
	}

	function insertSlashCommand(command: string) {
		draft = `${command} `;
		composerRef?.focusAt(draft.length);
	}

	async function saveSettings() {
		await chatterService.updateSettings(settings).catch(() => {});
	}
</script>

<div class="relative flex h-full min-h-0 select-text" style="background:{chatBg}; color:{textPrimary};" data-no-capture>
	<div class="flex min-w-0 flex-1 flex-col overflow-hidden">
		<div
			class="flex flex-wrap items-center gap-2 border-b px-4 py-3"
			style="border-color:{borderColor};"
		>
			{#if activeSession?.harness}
				<span
					data-session-harness={activeSession.harness}
					class="rounded-lg px-3 py-1.5 text-xs font-semibold"
					style="background:{accentTint}; color:{accent};"
				>
					{m.chatter_01_session_harness({ harness: chatAgentForHarness(activeSession.harness) || activeSession.harness })}
				</span>
				<UsageMeter harness={activeSession.harness} reload={explorerReload} color={accent} background={accentTint} />
			{/if}
			<DropdownMenu.Root>
				<DropdownMenu.Trigger
					class="cursor-pointer rounded-lg px-3 py-1.5 text-xs font-semibold"
					style="background:{cardBg}; color:{textPrimary}; border:1px solid {borderColor};"
				>
					<SparklesIcon class="mr-1 inline h-3.5 w-3.5" />
					{selectedSkill}
				</DropdownMenu.Trigger>
				<DropdownMenu.Content>
					{#each settings.skills as item}
						<DropdownMenu.Item onclick={() => (selectedSkill = item)}>{item}</DropdownMenu.Item>
					{/each}
				</DropdownMenu.Content>
			</DropdownMenu.Root>
			{#if selectedHarness}
				<DropdownMenu.Root onOpenChange={(open) => open && loadHarnessSessions()}>
					<DropdownMenu.Trigger
						class="cursor-pointer rounded-lg px-3 py-1.5 text-xs font-semibold"
						style="background:{cardBg}; color:{textPrimary}; border:1px solid {borderColor};"
					>
						<HistoryIcon class="mr-1 inline h-3.5 w-3.5" />
						{m.chatter_01_sessions()}
					</DropdownMenu.Trigger>
					<DropdownMenu.Content class="max-h-96 overflow-y-auto">
						{#each harnessSessionList as entry (entry.sessionId)}
							<DropdownMenu.Item onclick={() => openHarnessSession(entry)}>
								<div class="flex max-w-90 flex-col">
									<span class="truncate">{entry.title || entry.firstPrompt || entry.sessionId}</span>
									<span class="text-[10px] opacity-60">{new Date(entry.lastModified).toLocaleString()}</span>
								</div>
							</DropdownMenu.Item>
						{:else}
							<DropdownMenu.Item disabled>{m.chatter_01_no_sessions()}</DropdownMenu.Item>
						{/each}
					</DropdownMenu.Content>
				</DropdownMenu.Root>
			{/if}
			<label class="flex items-center gap-1.5 text-xs font-semibold" style="color:{textSecondary};">
				{m.chatter_01_show_sessions()}
				<select
					bind:value={sessionView}
					class="rounded-lg px-3 py-1.5 text-xs"
					style="background:{cardBg}; color:{textPrimary}; border:1px solid {borderColor};"
				>
					<option value="tabs">{m.chatter_01_show_by_tabs()}</option>
					<option value="grid">{m.chatter_01_show_in_grid()}</option>
				</select>
			</label>
			<div class="relative">
				<button
					type="button"
					class="cursor-pointer rounded-lg p-1.5"
					style="background:{cardBg}; color:{textPrimary}; border:1px solid {borderColor};"
					title={m.chatter_01_display_settings()}
					aria-label={m.chatter_01_display_settings()}
					aria-expanded={displaySettingsOpen}
					data-display-settings-button
					onclick={() => (displaySettingsOpen = !displaySettingsOpen)}
				>
					<SettingsIcon class="h-3.5 w-3.5" />
				</button>
				{#if displaySettingsOpen}
					<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
					<div class="fixed inset-0 z-20" onclick={() => (displaySettingsOpen = false)}></div>
					<div
						class="absolute left-0 top-full z-30 mt-1 w-64 space-y-3 rounded-xl p-3 text-xs shadow-lg"
						style="background:{cardBg}; border:1px solid {borderColor}; color:{textPrimary};"
						data-display-settings
						role="dialog"
						aria-label={m.chatter_01_display_settings()}
						tabindex="-1"
						onkeydown={(e) => e.key === 'Escape' && (displaySettingsOpen = false)}
					>
						<div class="font-semibold">{m.chatter_01_display_settings()}</div>
						<label class="flex items-center justify-between gap-2">
							{m.chatter_01_display_default_mode()}
							<select
								value={displayPrefs.defaultView}
								onchange={(e) => (displayPrefs = { ...displayPrefs, defaultView: e.currentTarget.value === 'grid' ? 'grid' : 'tabs' })}
								class="rounded-lg px-2 py-1"
								style="background:{cardBg}; border:1px solid {borderColor};"
							>
								<option value="tabs">{m.chatter_01_show_by_tabs()}</option>
								<option value="grid">{m.chatter_01_show_in_grid()}</option>
							</select>
						</label>
						<label class="flex items-center justify-between gap-2">
							{m.chatter_01_display_card_width()}
							<input
								type="number"
								min={CARD_WIDTH_RANGE.min}
								max={CARD_WIDTH_RANGE.max}
								value={displayPrefs.defaultCardWidth}
								onchange={(e) => (displayPrefs = { ...displayPrefs, defaultCardWidth: clampCardWidth(e.currentTarget.valueAsNumber) })}
								class="w-24 rounded-lg px-2 py-1"
								style="background:{cardBg}; border:1px solid {borderColor};"
							/>
						</label>
						<label class="flex items-center justify-between gap-2">
							{m.chatter_01_display_card_height()}
							<input
								type="number"
								min={CARD_HEIGHT_RANGE.min}
								max={CARD_HEIGHT_RANGE.max}
								value={displayPrefs.defaultCardHeight}
								onchange={(e) => (displayPrefs = { ...displayPrefs, defaultCardHeight: clampCardHeight(e.currentTarget.valueAsNumber) })}
								class="w-24 rounded-lg px-2 py-1"
								style="background:{cardBg}; border:1px solid {borderColor};"
							/>
						</label>
						<div style="color:{textMuted};">{m.chatter_01_display_hint()}</div>
					</div>
				{/if}
			</div>
		</div>

		{#if sessionView === 'tabs'}
		<div
			class="flex items-center gap-1 overflow-x-auto border-b px-3 py-2"
			style="border-color:{borderColor};"
		>
			{#each visibleSessions as session (session.id)}
				<button
					class="flex cursor-pointer items-center gap-2 rounded-lg px-3 py-1.5 text-xs"
					aria-pressed={session.id === activeSession?.id}
					style="background:{activeSessionId === session.id
						? accentTint
						: cardBg}; border:1px solid {borderColor}; color:{activeSessionId === session.id
						? accent
						: textSecondary};"
					onclick={() => {
						activeSessionId = session.id;
						if (!session.harness) loadDialogs(session.id);
					}}
				>
					{#if session.page}<AppWindowIcon class="h-3 w-3 shrink-0" />{/if}
					<span class="max-w-35 truncate">{session.title}</span>
					<XIcon
						class="h-3 w-3"
						onclick={(e) => {
							e.stopPropagation();
							closeSession(session.id);
						}}
					/>
				</button>
			{/each}
		</div>
		{:else}
		<div class="flex min-h-0 flex-1 flex-wrap content-start items-stretch gap-3 overflow-y-auto p-3" data-session-grid bind:this={sessionGrid}>
			{#each visibleSessions as session (session.id)}
				<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
				<div
					class="relative flex max-w-full flex-col overflow-hidden rounded-xl"
					data-session-card={session.id}
					style="width:{cardSizeOf(session).w ?? displayPrefs.defaultCardWidth}px; min-height:{cardSizeOf(session).h ?? displayPrefs.defaultCardHeight}px; background:{cardBg}; border:1px solid {session.id === activeSession?.id ? accent : borderColor}; opacity:{draggedSessionId === session.id ? 0.5 : 1};"
					onclick={() => {
						activeSessionId = session.id;
						if (!session.harness) loadDialogs(session.id);
					}}
					ondragover={(e) => { if (draggedSessionId) e.preventDefault(); }}
					ondrop={(e) => {
						e.preventDefault();
						if (draggedSessionId) moveSession(draggedSessionId, session.id);
						draggedSessionId = null;
					}}
				>
					<div
						class="flex cursor-grab items-center gap-2 border-b px-3 py-2 text-xs select-none"
						style="border-color:{borderColor}; background:{session.id === activeSession?.id ? accentTint : 'transparent'}; color:{session.id === activeSession?.id ? accent : textSecondary};"
						draggable="true"
						ondragstart={(e) => {
							draggedSessionId = session.id;
							e.dataTransfer?.setData('text/plain', session.id);
						}}
						ondragend={() => (draggedSessionId = null)}
					>
						{#if session.page}<AppWindowIcon class="h-3 w-3 shrink-0" />{/if}
						<span class="min-w-0 flex-1 truncate">{session.title}</span>
						<button
							type="button"
							class="cursor-pointer rounded p-0.5"
							title={m.chatter_01_close()}
							aria-label={m.chatter_01_close()}
							onclick={(e) => { e.stopPropagation(); closeSession(session.id); }}
						>
							<XIcon class="h-3 w-3" />
						</button>
					</div>
					<div class="relative min-h-0 flex-1">
					<div class="absolute inset-0 overflow-y-auto p-3" style="scrollbar-width:thin;" use:stickToBottom>
						{#if session.harness && (session.items?.length || session.running)}
							<HarnessDialog
								items={session.items ?? []}
								running={session.running}
								colors={harnessColors}
								onDecide={decideHarness}
							/>
						{:else if !session.harness && session.dialogs?.length}
							<div class="space-y-3">
								{#each session.dialogs as dialog (dialog.id)}
									<div class={dialog.role === 'user' ? 'flex justify-end' : 'flex justify-start'}>
										<div
											class="max-w-[85%] rounded-xl px-3 py-2 text-sm"
											style="background:{dialog.role === 'user' ? accent : cardBg}; color:{dialog.role === 'user' ? 'white' : textPrimary}; border:1px solid {dialog.role === 'user' ? accent : borderColor};"
										>
											{dialog.content}
										</div>
									</div>
								{/each}
							</div>
						{:else}
							<div class="flex h-full items-center justify-center text-sm" style="color:{textMuted};">
								{m.chatter_01_start_chatting_type_to_use()}
							</div>
						{/if}
					</div>
					</div>
					{#each ['left', 'right', 'top', 'bottom'] as const as edge (edge)}
						<!-- svelte-ignore a11y_no_static_element_interactions -->
						<div
							class="absolute z-10 select-none {edge === 'left' ? 'inset-y-0 left-0 w-1.5 cursor-ew-resize' : edge === 'right' ? 'inset-y-0 right-0 w-1.5 cursor-ew-resize' : edge === 'top' ? 'inset-x-0 top-0 h-1.5 cursor-ns-resize' : 'inset-x-0 bottom-0 h-1.5 cursor-ns-resize'}"
							style="touch-action:none;"
							data-resize-edge={edge}
							onpointerdown={(e) => startCardResize(e, session.id, edge)}
						></div>
					{/each}
				</div>
			{/each}
		</div>
		{/if}

		<!-- Every page tab stays mounted, so its page keeps its state while another tab is shown. -->
		{#each sessions as session (session.id)}
			{#if session.page}
				<div class="min-h-0 flex-1" style:display={sessionView === 'tabs' && session.id === activeSession?.id ? 'flex' : 'none'}>
					<PageTab
						startAddress={session.page.startAddress}
						title={session.title}
						items={session.items ?? []}
						running={session.running}
						active={session.id === activeSession?.id}
						colors={harnessColors}
						showIds={session.page.showIds}
						reloadHint={session.page.reloadHint}
						onDecide={decideHarness}
						onInsert={insertAtCursor}
						onAssignIds={(request) => sendHarnessMessage(request, session.id)}
						onPageChange={(change) => updatePage(session.id, change)}
						onRegister={(api) => (api ? pageTabs.set(session.id, api) : pageTabs.delete(session.id))}
					/>
				</div>
			{/if}
		{/each}

		<div class="flex-1 overflow-y-auto px-4 py-4" style="scrollbar-width:thin;" hidden={!!activeSession?.page || sessionView === 'grid'}
			bind:this={conversationPane} data-chat-conversation use:stickToBottom
			onscroll={() => {
				if (chatReady && activeSession && !restoringScroll) scrollPositions[activeSession.id] = conversationPane.scrollTop;
			}}
		>
			{#if activeSession?.harness && (activeSession.items?.length || activeSession.running)}
				<HarnessDialog
					items={activeSession.items ?? []}
					running={activeSession.running}
					colors={harnessColors}
					onDecide={decideHarness}
				/>
			{:else if !activeSession?.harness && activeSession?.dialogs?.length}
				<div class="space-y-3">
					{#each activeSession.dialogs as dialog (dialog.id)}
						<div class={dialog.role === 'user' ? 'flex justify-end' : 'flex justify-start'}>
							<div
								class="max-w-[78%] rounded-xl px-3 py-2 text-sm"
								style="background:{dialog.role === 'user' ? accent : cardBg}; color:{dialog.role ===
								'user'
									? 'white'
									: textPrimary}; border:1px solid {dialog.role === 'user' ? accent : borderColor};"
							>
								<div>{dialog.content}</div>
							</div>
						</div>
					{/each}
				</div>
			{:else}
				<div class="flex h-full items-center justify-center text-sm" style="color:{textMuted};">
					{m.chatter_01_start_chatting_type_to_use()}
				</div>
			{/if}
		</div>

		<div class="relative border-t px-4 py-3" style="border-color:{borderColor};">
			<ChatComposer
				bind:this={composerRef}
				bind:draft
				agents={settings.agents}
				{selectedAgent}
				{modelChoices}
				{selectedModel}
				{modelsStatus}
				{modeChoices}
				{selectedMode}
				attachments={settings.attachments}
				resultOptions={settings.resultOptions}
				{selectedResult}
				{prompts}
				{slashMatches}
				{skillQuery}
				{skillStatus}
				{skillMatches}
				{skillIndex}
				running={Boolean(activeSession?.running)}
				sendDisabled={geminiUnavailable && !draft.trim().startsWith(OPEN_PAGE_COMMAND)}
				{commandNotice}
				theme={composerTheme}
				onSelectAgent={selectAgent}
				onSelectModel={(model) => {
					selectedModel = model;
					savedModels[selectedAgent] = selectedModel;
					saveSelection();
				}}
				onSelectMode={(mode) => (chosenMode = mode)}
				onSelectResult={(result) => (selectedResult = result)}
				onSelectAttachment={(item) => {
					if (item === m.chatter_01_photos_and_files()) openExplorer();
				}}
				onNewSession={newSession}
				onSend={sendMessage}
				onStop={stopHarnessTurn}
				onDismissNotice={() => (commandNotice = null)}
				onInsertSlashCommand={insertSlashCommand}
				onUpdateSkillPicker={updateSkillPicker}
				onSkillQueryChange={(query) => {
					skillQuery = query;
					skillIndex = 0;
				}}
				onSkillKeydown={skillKeydown}
				onInsertSkill={insertSkill}
				onTextareaDragOver={(event) => {
					if (event.dataTransfer?.types.includes(EXPLORER_DRAG_TYPE)) event.preventDefault();
				}}
				onTextareaDrop={(event) => {
					const data = event.dataTransfer?.getData(EXPLORER_DRAG_TYPE);
					if (!data) return;
					event.preventDefault();
					attachPaths(JSON.parse(data) as string[]);
				}}
			>
				{#snippet beforeTextarea()}
					{#if attachedPage}
						<div class="mb-1.5 flex shrink-0" data-attached-page>
							<span class="inline-flex max-w-full items-center gap-1.5 rounded-full border border-indigo-200 bg-indigo-50 px-2.5 py-0.5 text-xs text-indigo-900">
								<span class="min-w-0 truncate">
									{attachedPage.picture
										? m.page_chat_page_attached({ title: attachedPage.page.title || attachedPage.address })
										: m.page_chat_page_attached_text_only({ title: attachedPage.page.title || attachedPage.address })}
								</span>
								<button
									type="button"
									class="cursor-pointer rounded-full p-0.5 text-indigo-700 hover:bg-indigo-100"
									title={m.page_chat_remove_page()}
									aria-label={m.page_chat_remove_page()}
									onclick={() => (attachedPage = null)}
								>
									<XIcon class="h-3 w-3" />
								</button>
							</span>
						</div>
					{/if}
				{/snippet}
			</ChatComposer>
		</div>
	</div>

	{#if infoOpen}
	{#if !infoFloat}
	<!-- svelte-ignore a11y_no_static_element_interactions -->
	<div
		class="group flex w-1 cursor-col-resize items-center justify-center"
		style="background:{borderColor};"
		onmousedown={startInfoDrag}
	>
		<div class="h-8 w-0.5 opacity-60 group-hover:opacity-100" style="background:{accent};"></div>
	</div>
	{/if}

	<div
		data-info-panel
		class="flex flex-col overflow-hidden"
		style={infoFloat
			? `position:fixed; z-index:60; left:${infoFloat.x}px; top:${infoFloat.y}px; width:${infoFloat.w}px; height:${infoFloat.h}px; background:${cardBg}; border:1px solid ${borderColor}; border-radius:12px; box-shadow:0 12px 40px rgba(0,0,0,0.28);`
			: `width:${infoWidth}px; background:${cardBg}; border-left:1px solid ${borderColor};`}
	>
		{#if infoFloat}
			{#each Object.entries(resizeEdges) as [edge, cls] (edge)}
				<!-- svelte-ignore a11y_no_static_element_interactions -->
				<div class="absolute z-10 select-none {cls}" onpointerdown={(e) => startFloatResize(e, edge)}></div>
			{/each}
		{/if}
		<div
			class="flex items-center border-b p-2"
			style="border-color:{borderColor};{infoFloat ? ' cursor:move; touch-action:none;' : ''}"
			role={infoFloat ? 'toolbar' : undefined}
			onpointerdown={startFloatDrag}
		>
			<!-- The tabs wrap when the panel is narrow, so none is cut off. -->
			<div class="flex min-w-0 flex-1 flex-wrap items-center gap-x-2 gap-y-1">
			<button
				class="shrink-0 cursor-pointer whitespace-nowrap rounded-lg px-3 py-1.5 text-xs font-semibold"
				style="background:{infoTab === 'dialog' ? accentTint : 'transparent'}; color:{infoTab ===
				'dialog'
					? accent
					: textSecondary};"
				onclick={() => (infoTab = 'dialog')}
			>
				{m.chatter_01_dialog()}
			</button>
			<button
				class="shrink-0 cursor-pointer whitespace-nowrap rounded-lg px-3 py-1.5 text-xs font-semibold"
				style="background:{infoTab === 'context' ? accentTint : 'transparent'}; color:{infoTab ===
				'context'
					? accent
					: textSecondary};"
				onclick={() => (infoTab = 'context')}
			>
				{m.chatter_01_context()}
			</button>
			<button
				class="shrink-0 cursor-pointer whitespace-nowrap rounded-lg px-3 py-1.5 text-xs font-semibold"
				style="background:{infoTab === 'settings' ? accentTint : 'transparent'}; color:{infoTab ===
				'settings'
					? accent
					: textSecondary};"
				onclick={() => (infoTab = 'settings')}
			>
				{m.chatter_01_settings()}
			</button>
			<button
				class="inline-flex shrink-0 cursor-pointer items-center gap-1 whitespace-nowrap rounded-lg px-3 py-1.5 text-xs font-semibold"
				style="background:{infoTab === 'explorer' ? accentTint : 'transparent'}; color:{infoTab === 'explorer' ? accent : textSecondary};"
				onclick={() => (infoTab = 'explorer')}
			>
				<FolderOpenIcon class="h-3.5 w-3.5" />
				{m.chatter_01_explorer()}
			</button>
			</div>
			{#if infoFloat}
				<button
					class="ml-1 shrink-0 cursor-pointer select-none self-start rounded-lg px-2 py-1 text-xs font-semibold"
					style="color:{textSecondary};"
					title={m.chatter_01_dock_panel()}
					aria-label={m.chatter_01_dock_panel()}
					onclick={() => (infoFloat = null)}
				>⇥</button>
			{:else}
				<button
					class="ml-1 shrink-0 cursor-pointer select-none self-start rounded-lg px-2 py-1 text-xs font-semibold"
					style="color:{textSecondary};"
					title={m.chatter_01_detach_panel()}
					aria-label={m.chatter_01_detach_panel()}
					onclick={detachInfo}
				>⧉</button>
			{/if}
		</div>

		{#if infoTab === 'dialog'}
			<div class="flex-1 overflow-y-auto p-3" style="scrollbar-width:thin;" bind:this={dialogPane} use:stickToBottom>
				{#if activeSession?.harness}
					<div class="space-y-2">
						{#each (activeSession.items ?? []).filter((item) => item.kind === 'user' || item.kind === 'assistant' || item.kind === 'tool') as item (item.id)}
							<div
								class="rounded-lg px-3 py-2 text-xs"
								style="background:{surface2}; border:1px solid {borderColor};"
							>
								<div class="mb-1 font-semibold tracking-wide uppercase" style="color:{textMuted};">
									{item.kind === 'tool' ? item.name : item.kind}
								</div>
								{#if item.kind !== 'tool'}
									<div class="line-clamp-3" style="color:{textSecondary};">{item.text}</div>
								{/if}
								{#if item.kind === 'user' && item.picture}
									<img src={item.picture} alt={m.harness_dialog_picture_alt()} class="mt-1 max-h-20 rounded border" style="border-color:{borderColor};" data-dialog-picture />
								{:else if item.kind === 'user' && item.pictureSent}
									<div class="mt-1 text-[11px]" style="color:{textMuted};" data-dialog-picture-sent>{m.harness_dialog_picture_sent()}</div>
								{/if}
							</div>
						{:else}
							<div class="text-xs" style="color:{textMuted};">{m.chatter_01_no_dialog_history_yet()}</div>
						{/each}
					</div>
				{:else if activeSession?.dialogs?.length}
					<div class="space-y-2">
						{#each activeSession.dialogs as dialog (dialog.id)}
							<div
								class="rounded-lg px-3 py-2 text-xs"
								style="background:{surface2}; border:1px solid {borderColor};"
							>
								<div class="mb-1 font-semibold tracking-wide uppercase" style="color:{textMuted};">
									{dialog.role}
								</div>
								<div style="color:{textSecondary};">{dialog.content}</div>
							</div>
						{/each}
					</div>
				{:else}
					<div class="text-xs" style="color:{textMuted};">
						{m.chatter_01_no_dialog_history_yet()}
					</div>
				{/if}
			</div>
		{:else if infoTab === 'explorer'}
			<div class="min-h-0 flex-1" style="color:{textPrimary};">
				<ExplorerTab
					{darkMode}
					saved={explorerState}
					reloadSignal={explorerReload}
					onsave={(state) => (explorerState = state)}
					onattach={attachPaths}
				/>
			</div>
		{:else if infoTab === 'context'}
			<div class="flex-1 overflow-y-auto p-3" style="scrollbar-width:thin;">
				<div class="rounded-xl p-4" style="background:{surface2}; border:1px solid {borderColor};">
					<div class="mb-2 text-sm font-semibold" style="color:{textPrimary};">
						{activeMenu?.itemTitle ?? m.context_shelf_information()}
					</div>
					<p class="text-sm" style="color:{textMuted};">
						{m.context_shelf_select_an_item_from_the()}
					</p>
				</div>
			</div>
		{:else}
			<div class="flex-1 space-y-3 overflow-y-auto p-3" style="scrollbar-width:thin;">
				<div class="rounded-xl p-3" style="background:{surface2}; border:1px solid {borderColor};">
					<label class="mb-2 block text-xs font-semibold" style="color:{textMuted};" for="chatter-work-in">
						{m.chatter_01_work_in()}
					</label>
					{#if workspaces.length}
						<select
							id="chatter-work-in"
							value={selectedWorkspaceId ?? ''}
							onchange={(event) => {
								selectedWorkspaceId = Number(event.currentTarget.value) || null;
								void loadHarnessSessions();
							}}
							class="w-full rounded-lg px-2 py-1.5 text-xs"
							style="background:{cardBg}; color:{textPrimary}; border:1px solid {borderColor};"
						>
							{#each workspaces as ws (ws.id)}
								<option value={ws.id} selected={ws.id === selectedWorkspaceId}>{ws.kind === 'host' ? m.chatter_01_host_workspace_option({ name: ws.name }) : ws.name}</option>
							{/each}
						</select>
						<p class="mt-1 text-xs" style="color:{textMuted};">{m.chatter_01_work_in_hint()}</p>
					{:else}
						<p class="text-xs" style="color:{textMuted};">{m.chatter_01_no_workspaces()}</p>
					{/if}
				</div>
				<AccountsPanel onGeminiChange={geminiAccountChanged} surface={surface2} card={cardBg} border={borderColor} muted={textMuted} text={textPrimary} {accent} reload={explorerReload} />
				<div class="rounded-xl p-3" style="background:{surface2}; border:1px solid {borderColor};">
					<div class="mb-2 text-xs font-semibold" style="color:{textMuted};">
						{m.chatter_01_agent_selector_list()}
					</div>
					<textarea
						value={settings.agents.join('\n')}
						rows={4}
						class="w-full rounded-lg p-2 text-xs"
						style="background:{cardBg}; color:{textPrimary}; border:1px solid {borderColor};"
						onchange={(e) =>
							(settings = {
								...settings,
								agents: (e.currentTarget as HTMLTextAreaElement).value
									.split('\n')
									.map((v) => v.trim())
									.filter(Boolean)
							})}
					></textarea>
				</div>

				<div class="rounded-xl p-3" style="background:{surface2}; border:1px solid {borderColor};">
					<div class="mb-2 text-xs font-semibold" style="color:{textMuted};">
						{m.chatter_01_model_selector_list()}
					</div>
					<textarea
						value={settings.models.join('\n')}
						rows={4}
						class="w-full rounded-lg p-2 text-xs"
						style="background:{cardBg}; color:{textPrimary}; border:1px solid {borderColor};"
						onchange={(e) =>
							(settings = {
								...settings,
								models: (e.currentTarget as HTMLTextAreaElement).value
									.split('\n')
									.map((v) => v.trim())
									.filter(Boolean)
							})}
					></textarea>
				</div>

				<div class="rounded-xl p-3" style="background:{surface2}; border:1px solid {borderColor};">
					<div class="mb-2 text-xs font-semibold" style="color:{textMuted};">
						{m.chatter_01_attachment_selector_list()}
					</div>
					<textarea
						value={settings.attachments.join('\n')}
						rows={5}
						class="w-full rounded-lg p-2 text-xs"
						style="background:{cardBg}; color:{textPrimary}; border:1px solid {borderColor};"
						onchange={(e) =>
							(settings = {
								...settings,
								attachments: (e.currentTarget as HTMLTextAreaElement).value
									.split('\n')
									.map((v) => v.trim())
									.filter(Boolean)
							})}
					></textarea>
				</div>

				<div class="rounded-xl p-3" style="background:{surface2}; border:1px solid {borderColor};">
					<div class="mb-2 text-xs font-semibold" style="color:{textMuted};">
						{m.chatter_01_plugin_skill_selector_list()}
					</div>
					<textarea
						value={settings.skills.join('\n')}
						rows={4}
						class="w-full rounded-lg p-2 text-xs"
						style="background:{cardBg}; color:{textPrimary}; border:1px solid {borderColor};"
						onchange={(e) =>
							(settings = {
								...settings,
								skills: (e.currentTarget as HTMLTextAreaElement).value
									.split('\n')
									.map((v) => v.trim())
									.filter(Boolean)
							})}
					></textarea>
				</div>

				<div class="rounded-xl p-3" style="background:{surface2}; border:1px solid {borderColor};">
					<div class="mb-2 text-xs font-semibold" style="color:{textMuted};">
						{m.chatter_01_result_options_list()}
					</div>
					<textarea
						value={settings.resultOptions.join('\n')}
						rows={3}
						class="w-full rounded-lg p-2 text-xs"
						style="background:{cardBg}; color:{textPrimary}; border:1px solid {borderColor};"
						onchange={(e) =>
							(settings = {
								...settings,
								resultOptions: (e.currentTarget as HTMLTextAreaElement).value
									.split('\n')
									.map((v) => v.trim())
									.filter(Boolean)
							})}
					></textarea>
				</div>

				<button
					class="cursor-pointer rounded-lg px-3 py-1.5 text-xs font-semibold"
					style="background:{accent}; color:white; border:1px solid {accent};"
					onclick={saveSettings}
				>
					{m.chatter_01_save_settings()}
				</button>
			</div>
		{/if}
	</div>
	{/if}
	<ExplorerAsk bind:this={chatAsk} {darkMode} />
</div>
