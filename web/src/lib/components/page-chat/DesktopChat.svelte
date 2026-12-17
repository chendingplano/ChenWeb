<script lang="ts">
	import { onDestroy, onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import { m } from '$lib/paraglide/messages.js';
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
	import {
		HARNESS_MODES,
		type HarnessPermissionMode,
		providerOfModel,
		decideHarnessPermission,
		getHarnessCapabilities,
		getHarnessMessages,
		interruptHarnessTurn,
		listHarnessModels,
		listHarnessSkills,
		skillPrefix,
		toHarnessSkillSyntax,
		listHarnessSessions,
		streamHarnessTurn,
		HarnessRequestError,
		HARNESS_TAKES_PICTURES,
		answerHarnessPageAction,
		followHarnessTurn,
		type HarnessDecision,
		type HarnessEvent,
		type HarnessSession
	} from '$lib/services/harnessFrontendService';
	import {
		applyEvent,
		itemsFromHistory,
		withDecision,
		withPageActionResult,
		type HarnessItem
	} from '$lib/components/shared-ui/harness-conversation';
	import {
		buildPageContext,
		withPageContext,
		type Occurrence,
		type SentPage
	} from '$lib/page-tabs/component-ids';
	import {
		collectOccurrences,
		frameAddress,
		mainContentSource,
		pageOutline,
		pageSelection,
		undrawnRegions,
		viewChildOf,
		NOT_PAGE
	} from '$lib/page-tabs/page-dom';
	import { afterTurn } from '$lib/page-tabs/edit-tools';
	import { capturePage, type PagePicture } from '$lib/page-chat/page-capture';
	import { highlightComponent, runPageAction } from '$lib/page-chat/page-actions';
	import { executeAppAction } from '$lib/page-chat/frontend-controller';
	import {
		evaluateCodeModifyAccess,
		type VibeCodingPolicy
	} from '$lib/page-chat/vibe-coding-policy';
	import {
		COMMIT_COMMAND,
		buildCommitPrompt,
		parseCommitCommand,
		sessionMayHaveCodeChanges
	} from '$lib/page-chat/commit-command';
	import {
		OPEN_PAGE_COMMAND,
		parseOpenPageCommand,
		resolveOpenPageUrl,
		type ResolvedOpenPage
	} from '$lib/page-chat/open-page-command';
	import { openedPageWindows } from '$lib/page-chat/opened-page-windows.svelte';
	import OpenedPageWindow from '$lib/page-chat/OpenedPageWindow.svelte';
	import { movableDialog } from '$lib/components/shared-ui/movable-dialog';
	import type { DesktopContext } from '$lib/page-tabs/component-ids';
	import { agentDocWindows } from '$lib/page-chat/agent-doc-windows.svelte';
	import AgentDocWindows from '$lib/page-chat/AgentDocWindows.svelte';
	import {
		loadChat,
		loadLast,
		saveChat,
		saveLast,
		type SavedTab
	} from '$lib/page-chat/page-chat-state';
	import { filesApi } from '$lib/components/shared-ui/file-explorer/explorer-api';
	import DesktopChatComposer, {
		type ModelChoice,
		type PromptItem
	} from './DesktopChatComposer.svelte';
	import DesktopChatHistoryWindow from './DesktopChatHistoryWindow.svelte';
	import type { DesktopChatState } from '$lib/services/desktopService';

	interface Props {
		alwaysShowDock: boolean;
		/** Hide the composer and history window but keep the conversation (the page chat button). */
		hidden?: boolean;
		initialChatState?: DesktopChatState;
		stateLoaded?: boolean;
		onPatchChatState?: (patch: Partial<DesktopChatState>) => void;
		historyZIndex?: number;
		onFocusHistory?: () => void;
		/** Supplies lightweight SemOS Desktop & active-app context on every Desktop message (openspec semos-browser-use). */
		getDesktopContext?: () => DesktopContext | null;
		/** Opens a page URL as a floating window on the desktop (/open-page). */
		onOpenPage?: (resolved: ResolvedOpenPage) => void;
		/** Returns the active opened-page iframe when one is focused on the desktop. */
		getActivePageFrame?: () => HTMLIFrameElement | null;
	}

	let {
		alwaysShowDock,
		hidden = false,
		initialChatState,
		stateLoaded = false,
		onPatchChatState,
		historyZIndex,
		onFocusHistory,
		getDesktopContext,
		onOpenPage,
		getActivePageFrame
	}: Props = $props();

	type ChatSession = {
		id: string;
		title: string;
		dialogs: ChatterDialogItem[];
		harness?: string;
		harnessSessionId?: string;
		provider?: string;
		items?: HarnessItem[];
		running?: boolean;
		workspaceId?: number;
	};

	const HISTORY_OPEN_KEY = 'semos_desktop_chat_history_open';
	const DRAFT_KEY = 'semos_desktop_chat_draft';

	const defaultSettings: ChatterSettings = {
		agents: [...DEFAULT_CHAT_AGENTS],
		models: [],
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

	let settings = $state<ChatterSettings>(defaultSettings);
	let prompts = $state<PromptItem[]>([]);

	let selectedAgent = $state(defaultSettings.agents[0]);
	let selectedModel = $state('');
	let savedAgent = '';
	let savedModels: Record<string, string> = {};
	let selectionStorageKey = '';
	let selectedResult = $state(defaultSettings.resultOptions[0]);

	let harnessModels = $state<Record<string, ModelChoice[]>>({});
	let modelsStatus = $state<'ready' | 'loading' | 'error'>('ready');
	let modelsRequest = 0;

	const selectedHarness = $derived(CHAT_HARNESSES[selectedAgent]);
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

	let sessions = $state<ChatSession[]>([
		{ id: 'desktop-local-1', title: m.chatter_01_new_session(), dialogs: [] }
	]);
	let activeSessionId = $state('desktop-local-1');
	let harnessSessionList = $state<HarnessSession[]>([]);
	let selectedWorkspaceId = $state<number | null>(null);

	let draft = $state('');
	let historyOpen = $state(true);

	// /send-page (openspec send-page-and-page-actions): the page captured for the next message.
	type CapturedPage = {
		address: string;
		view: string | null;
		child: string | null;
		occurrences: Occurrence[];
		page: Omit<SentPage, 'picture'>;
		picture: PagePicture | null;
	};
	let attachedPage = $state<CapturedPage | null>(null);
	let continueOffer = $state<SavedTab | null>(null);

	// Kept across pages and reloads (page-chat-state.ts).
	let chatUser = '';
	let runningTurn: { tabId: string; after: number } | null = null;
	const handledActions = new Set<string>();
	// Set when the page is being left: a turn cut off by that keeps running and is followed again.
	let leaving = false;
	const following = new AbortController();
	let commandNotice = $state<string | null>(null);
	let composerRef = $state<DesktopChatComposer>();
	let vibePolicy = $state<VibeCodingPolicy>({
		isProduction: !import.meta.env.DEV,
		isAdmin: false,
		canVibeCode: false
	});
	let harnessTakesPictures = $state<Set<string>>(new Set(HARNESS_TAKES_PICTURES));
	let vibePolicyPopup = $state<{ title: string; message: string } | null>(null);
	let vibePopupEl = $state<HTMLDialogElement>();

	$effect(() => {
		if (vibePolicyPopup) {
			if (vibePopupEl && !vibePopupEl.open) vibePopupEl.show();
		} else if (vibePopupEl?.open) {
			vibePopupEl.close();
		}
	});

	function showVibeBlockedPopup(reason: 'production' | 'unauthorized', detail?: string) {
		vibePolicyPopup = {
			title: m.page_chat_vibe_blocked_title(),
			message:
				detail ||
				(reason === 'production'
					? m.page_chat_vibe_production_rejected({ loc: 'MID-20261217-00' })
					: m.page_chat_vibe_unauthorized({ loc: 'MID-20261217-01' }))
		};
	}

	async function loadVibePolicy() {
		const fallbackAdmin = Boolean(appAuthStore.getUser()?.admin);
		const fallbackProd = !import.meta.env.DEV;
		vibePolicy = {
			isProduction: fallbackProd,
			isAdmin: fallbackAdmin,
			canVibeCode: fallbackAdmin && !fallbackProd
		};
		try {
			const caps = await getHarnessCapabilities();
			vibePolicy = {
				isProduction: caps.isProduction,
				isAdmin: caps.isAdmin,
				canVibeCode: caps.canVibeCode
			};
			harnessTakesPictures = new Set(caps.harnessTakesPictures);
		} catch {
			// Keep client fallback if capabilities endpoint is unavailable.
		}
	}

	// Skill autocomplete state
	let skillNames = $state<string[]>([]);
	let skillNamesHarness = '';
	let skillStatus = $state<'idle' | 'loading' | 'ready' | 'error'>('idle');
	let skillQuery = $state<string | null>(null);
	let skillStart = 0;
	let skillEnd = 0;
	let skillIndex = $state(0);

	const skillMatches = $derived(
		skillQuery === null
			? []
			: skillNames.filter((name) => name.toLowerCase().includes(skillQuery!.toLowerCase()))
	);

	const SEND_PAGE = '/send-page';
	const slashCommands = $derived([
		SEND_PAGE,
		OPEN_PAGE_COMMAND,
		COMMIT_COMMAND,
		...settings.slashCommands.filter(
			(command) =>
				command !== SEND_PAGE && command !== OPEN_PAGE_COMMAND && command !== COMMIT_COMMAND
		)
	]);
	const slashMatches = $derived(
		draft.startsWith('/')
			? slashCommands.filter((command) => command.toLowerCase().includes(draft.toLowerCase()))
			: []
	);

	const visibleSessions = $derived(
		sessions.filter((session) => (session.harness ?? '') === (selectedHarness ?? ''))
	);

	const activeSession = $derived(
		visibleSessions.find((session) => session.id === activeSessionId) ?? visibleSessions[0]
	);

	let appliedRemoteChatState = false;
	let mountDone = false;
	let draftSyncTimer: ReturnType<typeof setTimeout> | undefined;
	let lastReportedSessionKey = '';

	function applyRemoteChatState() {
		if (appliedRemoteChatState || !stateLoaded || !mountDone) return;
		appliedRemoteChatState = true;
		const st = initialChatState;
		if (!st) return;

		if (typeof st.history_open === 'boolean') {
			historyOpen = st.history_open;
		}
		if (typeof st.draft === 'string' && !draft) {
			draft = st.draft;
		}
		if (st.saved_models && typeof st.saved_models === 'object') {
			savedModels = { ...savedModels, ...st.saved_models };
		}
		if (typeof st.selected_agent === 'string' && settings.agents.includes(st.selected_agent)) {
			savedAgent = st.selected_agent;
			if (selectedAgent !== st.selected_agent) {
				selectedAgent = st.selected_agent;
				ensureActiveTab();
				void loadModels();
			}
		}
		if (typeof st.selected_mode === 'string') {
			chosenMode = st.selected_mode as HarnessPermissionMode;
		}
		if (typeof st.selected_result === 'string' && st.selected_result) {
			selectedResult = st.selected_result;
		}
		if (
			typeof st.active_harness_session_id === 'string' &&
			st.active_harness_session_id &&
			selectedHarness
		) {
			const existing = sessions.find(
				(s) => s.harness === selectedHarness && s.harnessSessionId === st.active_harness_session_id
			);
			if (existing) {
				activeSessionId = existing.id;
			} else {
				void openHarnessSession({
					sessionId: st.active_harness_session_id,
					title: st.active_harness_title || ''
				} as HarnessSession);
			}
		}
	}

	$effect(() => {
		void stateLoaded;
		void initialChatState;
		applyRemoteChatState();
	});

	$effect(() => {
		const currentDraft = draft;
		try {
			sessionStorage.setItem(DRAFT_KEY, currentDraft);
		} catch {
			// Ignore unavailable storage.
		}
		if (!appliedRemoteChatState || !onPatchChatState) return;
		clearTimeout(draftSyncTimer);
		draftSyncTimer = setTimeout(() => {
			onPatchChatState({ draft: currentDraft });
		}, 400);
	});

	function setHistoryOpen(next: boolean) {
		historyOpen = next;
		if (next) onFocusHistory?.();
		onPatchChatState?.({ history_open: next });
		try {
			sessionStorage.setItem(HISTORY_OPEN_KEY, next ? '1' : '0');
		} catch {
			// Ignore unavailable storage.
		}
	}

	function saveSelection() {
		if (appliedRemoteChatState) {
			onPatchChatState?.({
				selected_agent: selectedAgent,
				saved_models: { ...savedModels }
			});
		}
		if (!selectionStorageKey) return;
		try {
			localStorage.setItem(
				selectionStorageKey,
				JSON.stringify({ agent: selectedAgent, models: savedModels })
			);
		} catch {
			// Ignore unavailable storage.
		}
	}

	function updateSession(id: string, change: (session: ChatSession) => ChatSession) {
		sessions = sessions.map((session) => (session.id === id ? change(session) : session));
	}

	function savedTab(session: ChatSession): SavedTab {
		return {
			id: session.id,
			title: session.title,
			harness: session.harness!,
			harnessSessionId: session.harnessSessionId,
			provider: session.provider,
			workspaceId: session.workspaceId
		};
	}

	/** Saves this tab's conversations so the chat comes back on the next page or after a reload. */
	function persist() {
		if (!chatUser) return;
		const tabs = sessions.filter((session) => session.harness).map(savedTab);
		saveChat(chatUser, {
			tabs,
			activeSessionId,
			running: runningTurn,
			handled: [...handledActions]
		});
		const active = sessions.find((session) => session.id === activeSessionId);
		if (active?.harness && active.harnessSessionId) saveLast(chatUser, savedTab(active));
	}

	$effect(() => {
		void sessions;
		void activeSessionId;
		persist();
		if (appliedRemoteChatState && onPatchChatState) {
			const active = sessions.find((session) => session.id === activeSessionId);
			if (active?.harness) {
				const key = `${active.harness}:${active.harnessSessionId ?? ''}:${active.title ?? ''}`;
				if (key !== lastReportedSessionKey) {
					lastReportedSessionKey = key;
					onPatchChatState({
						active_harness: active.harness,
						active_harness_session_id: active.harnessSessionId ?? '',
						active_harness_title: active.title ?? ''
					});
				}
			}
		}
	});

	function addNotice(id: string, detail: string) {
		updateSession(id, (session) => ({
			...session,
			items: [
				...(session.items ?? []),
				{ kind: 'notice', id: `notice-${Date.now()}`, code: 'error', detail }
			]
		}));
	}

	function newHarnessTab(
		harness: string,
		existing?: { sessionId?: string; title?: string; workspaceId?: number }
	): string {
		const id = `desktop-harness-${Date.now()}-${Math.random().toString(36).slice(2, 7)}`;
		// On SemOS Desktop when vibe coding is enabled, default new tabs to the repo workspace (undefined)
		// rather than a user's SemOSFiles workspace so the agent can inspect and edit ChenWeb code.
		const defaultWorkspaceId =
			getDesktopContext && vibePolicy.canVibeCode ? undefined : (selectedWorkspaceId ?? undefined);
		sessions = [
			...sessions,
			{
				id,
				title: existing?.title || m.chatter_01_new_session(),
				dialogs: [],
				harness,
				harnessSessionId: existing?.sessionId,
				items: [],
				workspaceId:
					existing && 'workspaceId' in existing ? existing.workspaceId : defaultWorkspaceId
			}
		];
		activeSessionId = id;
		return id;
	}

	function ensureActiveTab() {
		const harness = CHAT_HARNESSES[selectedAgent];
		const matching = sessions.filter((s) => (s.harness ?? '') === (harness ?? ''));
		if (matching.length > 0) {
			if (!matching.some((s) => s.id === activeSessionId)) {
				activeSessionId = matching[0].id;
			}
			return;
		}
		if (harness) {
			newHarnessTab(harness);
		} else {
			const id = `desktop-local-${Date.now()}`;
			sessions = [...sessions, { id, title: m.chatter_01_new_session(), dialogs: [] }];
			activeSessionId = id;
		}
	}

	async function loadWorkspaces() {
		const list = await filesApi.workspaces().catch(() => null);
		const workspaces = list?.workspaces ?? [];
		if (workspaces.length > 0 && selectedWorkspaceId === null) {
			const used = [...workspaces].sort((a, b) =>
				String(b.last_used_at ?? '').localeCompare(String(a.last_used_at ?? ''))
			);
			selectedWorkspaceId = used[0]?.id ?? null;
		}
	}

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
						description: model.plan
							? `${model.description} ${model.plan}`.trim()
							: model.description,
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
			? savedModel
			: (modelChoices[0]?.value ?? '');
	}

	async function loadSettings() {
		try {
			const res = await chatterService.getSettings();
			settings = {
				...defaultSettings,
				...res.settings
			};
			settings = { ...settings, agents: mergeChatAgents(settings.agents) };
			selectedResult = settings.resultOptions[0] ?? selectedResult;
		} catch {
			settings = defaultSettings;
		}
		selectedAgent = settings.agents.includes(savedAgent)
			? savedAgent
			: (settings.agents[0] ?? selectedAgent);
		ensureActiveTab();
		await loadModels();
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
			// Keep defaults.
		}
	}

	async function loadSessions() {
		try {
			const res = await chatterService.listSessions();
			if (res.sessions?.length) {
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
			// Keep local fallback.
		}
	}

	async function loadDialogs(sessionId: string) {
		try {
			const res = await chatterService.getDialogs(sessionId);
			sessions = sessions.map((session) =>
				session.id === sessionId ? { ...session, dialogs: res.dialogs } : session
			);
		} catch {
			// Keep local fallback.
		}
	}

	async function loadHarnessSessions() {
		const harness = selectedHarness;
		if (!harness) return;
		try {
			harnessSessionList = await listHarnessSessions(harness, selectedWorkspaceId ?? undefined);
		} catch {
			harnessSessionList = [];
		}
	}

	async function openHarnessSession(
		entry: HarnessSession,
		workspaceId = selectedWorkspaceId ?? undefined
	) {
		const harness = selectedHarness;
		if (!harness) return;
		const open = sessions.find(
			(s) => s.harness === harness && s.harnessSessionId === entry.sessionId
		);
		if (open) {
			activeSessionId = open.id;
			return;
		}
		const id = newHarnessTab(harness, {
			sessionId: entry.sessionId,
			title: entry.title || entry.firstPrompt || '',
			workspaceId
		});
		try {
			const messages = await getHarnessMessages(harness, entry.sessionId, workspaceId);
			updateSession(id, (session) => ({ ...session, items: itemsFromHistory(messages) }));
		} catch (error) {
			addNotice(id, `${error instanceof Error ? error.message : String(error)} (MID-20261216-87)`);
		}
	}

	function selectAgent(agent: string) {
		selectedAgent = agent;
		saveSelection();
		ensureActiveTab();
		void loadModels();
	}

	function selectModel(model: string) {
		selectedModel = model;
		savedModels[selectedAgent] = model;
		saveSelection();
	}

	async function selectSession(sessionId: string) {
		activeSessionId = sessionId;
		const session = sessions.find((s) => s.id === sessionId);
		if (session && !session.harness && session.dialogs.length === 0) {
			await loadDialogs(sessionId);
		}
	}

	async function newSession() {
		setHistoryOpen(true);
		if (selectedHarness) {
			newHarnessTab(selectedHarness);
			return;
		}
		try {
			const res = await chatterService.createSession();
			const next: ChatSession = {
				id: res.session.id,
				title: res.session.title,
				dialogs: []
			};
			sessions = [...sessions, next];
			activeSessionId = next.id;
		} catch {
			const id = `desktop-local-${Date.now()}`;
			const next: ChatSession = {
				id,
				title: m.chatter_01_session({ value: sessions.length + 1 }),
				dialogs: []
			};
			sessions = [...sessions, next];
			activeSessionId = id;
		}
	}

	function notAvailableText(error: HarnessRequestError): string {
		const loc = error.loc ?? 'MID-20261216-41';
		if (error.reason === 'workspace_needed') {
			return m.chatter_01_walled_workspace_needed({ agent: selectedAgent, loc });
		}
		if (error.reason === 'host_workspace') {
			return m.chatter_01_walled_host_workspace({ agent: selectedAgent, loc });
		}
		return m.chatter_01_walled_not_available({ agent: selectedAgent, loc });
	}

	async function sendHarnessMessage(
		input: string,
		sessionId = activeSession?.id,
		page: CapturedPage | null = null
	) {
		const tab = sessions.find((session) => session.id === sessionId);
		if (!tab?.harness || tab.running || geminiUnavailable) return;
		if (
			tab.harnessSessionId &&
			tab.provider !== undefined &&
			tab.provider !== providerOfModel(selectedModel)
		) {
			const fresh = newHarnessTab(tab.harness, { workspaceId: tab.workspaceId });
			addNotice(fresh, m.chatter_01_new_session_for_provider());
			return sendHarnessMessage(input, fresh, page);
		}
		const { id, harness } = tab;
		const useVibeCoding = Boolean(getDesktopContext && vibePolicy.canVibeCode);
		// A restored session from a server workspace (e.g. SemOSFiles) cannot be resumed in the repo
		// workspace: start a fresh repo-workspace tab when vibe coding is active on SemOS Desktop.
		if (useVibeCoding && tab.workspaceId !== undefined) {
			if (tab.harnessSessionId) {
				const fresh = newHarnessTab(harness, { workspaceId: undefined });
				return sendHarnessMessage(input, fresh, page);
			}
			updateSession(id, (session) => ({ ...session, workspaceId: undefined }));
		}
		const sendPicture = Boolean(page?.picture && harnessTakesPictures.has(harness));
		const desktop = getDesktopContext?.() ?? undefined;
		const vibeContext = getDesktopContext
			? {
					allowed: vibePolicy.canVibeCode,
					reason: vibePolicy.isProduction
						? ('production' as const)
						: !vibePolicy.isAdmin
							? ('unauthorized' as const)
							: undefined
				}
			: undefined;
		const formattedInput = toHarnessSkillSyntax(harness, input);
		const message = page
			? withPageContext(
					formattedInput,
					buildPageContext({
						...page,
						text: input,
						page: { ...page.page, picture: sendPicture },
						desktop,
						vibeCoding: vibeContext
					})
				)
			: desktop
				? withPageContext(
						formattedInput,
						buildPageContext({
							address: location.pathname + location.search + location.hash,
							view: null,
							child: null,
							text: input,
							occurrences: [],
							desktop,
							vibeCoding: vibeContext
						})
					)
				: formattedInput;
		const turnStart = tab.items?.length ?? 0;
		updateSession(id, (session) => ({
			...session,
			running: true,
			title: session.harnessSessionId || session.items?.length ? session.title : input.slice(0, 40),
			items: [
				...(session.items ?? []),
				{
					kind: 'user',
					id: `user-${Date.now()}`,
					text: message,
					picture: sendPicture
						? `data:${page!.picture!.mediaType};base64,${page!.picture!.data}`
						: undefined,
					pictureNote:
						page?.picture && !sendPicture
							? m.page_chat_picture_not_sent({ agent: selectedAgent })
							: undefined
				}
			]
		}));
		const model = modelChoices.some((choice) => choice.value === selectedModel)
			? selectedModel
			: undefined;
		try {
			await streamHarnessTurn(
				harness,
				{
					session_id: tab.harnessSessionId,
					message,
					model,
					permission_mode: modeChoices.length ? selectedMode : undefined,
					workspace_id: useVibeCoding ? undefined : tab.workspaceId,
					vibe_coding: useVibeCoding || undefined,
					image: sendPicture
						? { media_type: page!.picture!.mediaType, data: page!.picture!.data }
						: undefined
				},
				(event, eventId) => onTurnEvent(id, event, eventId),
				following.signal
			);
			offerReload(id, turnStart);
		} catch (error) {
			if (leaving || following.signal.aborted) return;
			if (
				error instanceof HarnessRequestError &&
				error.code === 'production_code_modify_rejected'
			) {
				showVibeBlockedPopup('production', error.message);
				return;
			}
			if (error instanceof HarnessRequestError && error.code === 'code_modify_unauthorized') {
				showVibeBlockedPopup('unauthorized', error.message);
				return;
			}
			addNotice(
				id,
				error instanceof HarnessRequestError && error.code === 'assistant_not_available'
					? notAvailableText(error)
					: m.chatter_01_harness_unavailable({
							agent: selectedAgent,
							detail: error instanceof Error ? error.message : String(error),
							loc: 'MID-20261216-03'
						})
			);
		} finally {
			if (!leaving && !following.signal.aborted) {
				runningTurn = null;
				updateSession(id, (session) => ({ ...session, running: false }));
			}
		}
	}

	/** One streamed event of a turn in tab tabId; eventId is its number, for following it after a reload. */
	function onTurnEvent(tabId: string, event: HarnessEvent, eventId: number) {
		runningTurn = { tabId, after: eventId };
		updateSession(tabId, (session) => ({
			...session,
			harnessSessionId: event.type === 'session' ? event.sessionId : session.harnessSessionId,
			provider:
				event.type === 'session'
					? (event.provider ??
						(session.harness === 'pi' || session.harness === 'gemini'
							? providerOfModel(event.model)
							: ''))
					: session.provider,
			items: applyEvent(session.items ?? [], event)
		}));
		if (event.type === 'page_action') void handlePageAction(tabId, event);
	}

	/** After a turn that edited files, offers to reload the page (the agent's change may need it). */
	function offerReload(tabId: string, turnStart: number) {
		const items = sessions.find((session) => session.id === tabId)?.items ?? [];
		const tools = items
			.slice(turnStart)
			.flatMap((item) => (item.kind === 'tool' ? [item.name] : []));
		if (afterTurn(tools) !== 'reload') return;
		updateSession(tabId, (session) => ({
			...session,
			items: [...(session.items ?? []), { kind: 'reload_offer', id: `reload-${Date.now()}` }]
		}));
	}

	function reloadPage() {
		leaving = true;
		persist();
		location.reload();
	}

	/**
	 * Does what the agent asked in this page, then tells the agent how it went.
	 * A replayed request (after a reload) that was already answered is skipped.
	 */
	async function handlePageAction(
		tabId: string,
		event: Extract<HarnessEvent, { type: 'page_action' }>
	) {
		if (handledActions.has(event.requestId)) return;
		handledActions.add(event.requestId);
		persist();
		const tab = sessions.find((session) => session.id === tabId);
		if (!tab?.harness || !tab.harnessSessionId) return;
		const result = await runPageAction(event.action, event.args ?? {}, {
			origin: location.origin,
			openAgentDoc: (documentId) => agentDocWindows.open(documentId),
			goTo: (path) => void goto(path),
			reload: () => location.reload(),
			highlight: (componentId) => highlightComponent(componentId),
			runAppAction: (app, action, args) => executeAppAction(app, action, args)
		});
		updateSession(tabId, (session) => ({
			...session,
			items: withPageActionResult(session.items ?? [], event.requestId, result.ok, result.message)
		}));
		try {
			await answerHarnessPageAction(
				tab.harness,
				tab.harnessSessionId,
				event.requestId,
				{ ok: result.ok, message: result.message },
				tab.workspaceId
			);
		} catch (error) {
			addNotice(
				tabId,
				`${error instanceof Error ? error.message : String(error)} (MID-20261216-49)`
			);
			return;
		}
		if (result.after) {
			// Leaving this page: what the turn does next is followed on the next one.
			if (event.action === 'reload_page') leaving = true;
			persist();
			result.after();
		}
	}

	/** Captures the page for /send-page: a picture (when it can be made) and a description. */
	async function capturePageForMessage(): Promise<CapturedPage> {
		let picture: PagePicture | null = null;
		try {
			picture = await capturePage(document);
		} catch (error) {
			console.warn('page picture failed (MID-20261216-66)', error);
		}
		const activeFrame = getActivePageFrame
			? getActivePageFrame()
			: openedPageWindows.topIframe();
		let targetDoc: Document = document;
		let address = location.pathname + location.search + location.hash;
		if (activeFrame) {
			try {
				const frameDoc = activeFrame.contentDocument;
				const addr = frameAddress(activeFrame);
				if (frameDoc?.body && addr) {
					targetDoc = frameDoc;
					address = addr;
				}
			} catch {
				// Cross-origin frame: fall back to parent document metadata.
			}
		}
		const { view, child } = viewChildOf(address);
		const occurrences = collectOccurrences(targetDoc)
			.filter((occurrence) => !occurrence.element.closest(NOT_PAGE))
			.map(({ cid, tag, text, source }) => ({ cid, tag, text, source }));
		return {
			address,
			view,
			child,
			occurrences,
			page: {
				title: targetDoc.title,
				mainSource: mainContentSource(targetDoc),
				selection: pageSelection(targetDoc),
				outline: pageOutline(targetDoc),
				undrawn: undrawnRegions(targetDoc)
			},
			picture
		};
	}

	const attachedLabel = $derived(
		attachedPage
			? attachedPage.picture
				? m.page_chat_page_attached({ title: attachedPage.page.title || attachedPage.address })
				: m.page_chat_page_attached_text_only({
						title: attachedPage.page.title || attachedPage.address
					})
			: ''
	);

	/** Follows a turn that was still running when the page was left (after a reload or a page change). */
	async function resumeTurn(tabId: string, after: number) {
		const tab = sessions.find((session) => session.id === tabId);
		if (!tab?.harness || !tab.harnessSessionId) return;
		const turnStart = tab.items?.length ?? 0;
		updateSession(tabId, (session) => ({ ...session, running: true }));
		try {
			const followed = await followHarnessTurn(
				tab.harness,
				tab.harnessSessionId,
				after,
				(event, eventId) => onTurnEvent(tabId, event, eventId),
				tab.workspaceId,
				following.signal
			);
			if (followed) {
				offerReload(tabId, turnStart);
			} else if (!leaving && !following.signal.aborted) {
				// The turn finished before we could reattach (e.g. after Vite HMR remount): pull latest messages.
				const latest = await getHarnessMessages(
					tab.harness,
					tab.harnessSessionId,
					tab.workspaceId
				).catch(() => null);
				if (latest) {
					updateSession(tabId, (session) => ({ ...session, items: itemsFromHistory(latest) }));
				}
			}
		} catch (error) {
			if (leaving || following.signal.aborted) return;
			if (
				error instanceof HarnessRequestError &&
				error.code === 'production_code_modify_rejected'
			) {
				showVibeBlockedPopup('production', error.message);
				return;
			}
			if (error instanceof HarnessRequestError && error.code === 'code_modify_unauthorized') {
				showVibeBlockedPopup('unauthorized', error.message);
				return;
			}
			addNotice(
				tabId,
				`${error instanceof Error ? error.message : String(error)} (MID-20261216-15)`
			);
		} finally {
			if (!leaving && !following.signal.aborted) {
				runningTurn = null;
				updateSession(tabId, (session) => ({ ...session, running: false }));
			}
		}
	}

	/** Brings back this browser tab's conversations, and the running turn if there was one. */
	async function restoreChat() {
		const saved = loadChat(chatUser);
		if (!saved) {
			continueOffer = loadLast(chatUser);
			return;
		}
		for (const id of saved.handled) handledActions.add(id);
		runningTurn = saved.running ?? null;
		const restored = saved.tabs.filter((tab) => !sessions.some((session) => session.id === tab.id));
		sessions = [
			...sessions,
			...restored.map((tab) => ({ ...tab, dialogs: [], items: [] as HarnessItem[] }))
		];
		if (sessions.some((session) => session.id === saved.activeSessionId))
			activeSessionId = saved.activeSessionId;
		const active = sessions.find((session) => session.id === saved.activeSessionId);
		if (active?.harness) {
			savedAgent = chatAgentForHarness(active.harness) || savedAgent;
			if (active.harnessSessionId) {
				try {
					const messages = await getHarnessMessages(
						active.harness,
						active.harnessSessionId,
						active.workspaceId
					);
					updateSession(active.id, (session) => ({
						...session,
						items: itemsFromHistory(messages)
					}));
				} catch (error) {
					addNotice(
						active.id,
						`${error instanceof Error ? error.message : String(error)} (MID-20261216-44)`
					);
				}
			}
		}
		if (saved.running && sessions.some((session) => session.id === saved.running!.tabId)) {
			void resumeTurn(saved.running.tabId, saved.running.after);
		}
	}

	async function continueLastConversation() {
		const last = continueOffer;
		continueOffer = null;
		if (!last?.harnessSessionId) return;
		const agent = chatAgentForHarness(last.harness);
		if (agent && settings.agents.includes(agent)) selectAgent(agent);
		await openHarnessSession(
			{ sessionId: last.harnessSessionId, title: last.title } as HarnessSession,
			last.workspaceId
		);
	}

	async function stopHarnessTurn() {
		const tab = activeSession;
		if (!tab?.harness || !tab.harnessSessionId) return;
		try {
			await interruptHarnessTurn(tab.harness, tab.harnessSessionId, tab.workspaceId);
		} catch (error) {
			addNotice(
				tab.id,
				`${error instanceof Error ? error.message : String(error)} (MID-20261216-19)`
			);
		}
	}

	async function decideHarness(requestId: string, decision: HarnessDecision) {
		const tab = activeSession;
		if (!tab?.harness || !tab.harnessSessionId) return;
		try {
			await decideHarnessPermission(
				tab.harness,
				tab.harnessSessionId,
				requestId,
				decision,
				tab.workspaceId
			);
			updateSession(tab.id, (session) => ({
				...session,
				items: withDecision(session.items ?? [], requestId, decision.behavior === 'allow')
			}));
		} catch (error) {
			addNotice(
				tab.id,
				`${error instanceof Error ? error.message : String(error)} (MID-20261216-42)`
			);
		}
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
		if (!input || geminiUnavailable) return;
		commandNotice = null;

		// /open-page [open] <url>: opens a page in a floating dialog on the desktop.
		const openPageCmd = parseOpenPageCommand(input);
		if (openPageCmd) {
			const resolved = resolveOpenPageUrl(openPageCmd.rawTarget, location.origin);
			if (!resolved.ok) {
				commandNotice =
					resolved.reason === 'missing_url'
						? m.page_chat_open_page_missing_url({ loc: 'MID-20261217-77' })
						: m.page_chat_open_page_invalid_url({
								target: openPageCmd.rawTarget,
								loc: 'MID-20261217-80'
							});
				return;
			}
			draft = '';
			if (onOpenPage) {
				onOpenPage(resolved);
			} else {
				openedPageWindows.open(resolved);
			}
			return;
		}

		// /send-page [text]: handled here, never sent to the agent.
		const sendPage = /^\/send-page(?:\s+([\s\S]*))?$/.exec(input);
		if (sendPage) {
			if (!CHAT_HARNESSES[selectedAgent]) {
				commandNotice = m.page_chat_send_page_needs_agent();
				return;
			}
			draft = '';
			const page = await capturePageForMessage();
			const text = sendPage[1]?.trim();
			if (!text) {
				attachedPage = page;
				composerRef?.focusAt(0);
				return;
			}
			setHistoryOpen(true);
			ensureActiveTab();
			await sendHarnessMessage(text, activeSession?.id, page);
			return;
		}

		// /commit [text]: commit the changes this session made, without sending a screenshot.
		// If no code was changed in the session, do nothing.
		const commitCmd = parseCommitCommand(input);
		if (commitCmd) {
			if (!CHAT_HARNESSES[selectedAgent]) {
				commandNotice = m.page_chat_commit_needs_agent();
				return;
			}
			if (getDesktopContext) {
				if (vibePolicy.isProduction) {
					showVibeBlockedPopup('production');
					return;
				}
				if (!vibePolicy.canVibeCode) {
					showVibeBlockedPopup('unauthorized');
					return;
				}
			}
			draft = '';
			if (!sessionMayHaveCodeChanges(activeSession)) {
				return;
			}
			setHistoryOpen(true);
			ensureActiveTab();
			await sendHarnessMessage(buildCommitPrompt(commitCmd.extraText), activeSession?.id, null);
			return;
		}

		// Enforce vibe-coding policy on SemOS Desktop before sending code-modification requests:
		// production systems reject automatically; unauthorized users see an informative popup.
		if (getDesktopContext) {
			const decision = evaluateCodeModifyAccess(input, vibePolicy);
			if (decision === 'reject_production') {
				showVibeBlockedPopup('production');
				return;
			}
			if (decision === 'reject_unauthorized') {
				showVibeBlockedPopup('unauthorized');
				return;
			}
		}

		// On SemOS Desktop (where the composer is part of the desktop), /send-page is the
		// default for harness messages: capture the page automatically unless one is already
		// attached or the user is running another slash command.
		if (
			getDesktopContext &&
			CHAT_HARNESSES[selectedAgent] &&
			!attachedPage &&
			!input.startsWith('/')
		) {
			draft = '';
			const page = await capturePageForMessage();
			setHistoryOpen(true);
			ensureActiveTab();
			await sendHarnessMessage(input, activeSession?.id, page);
			return;
		}

		setHistoryOpen(true);
		ensureActiveTab();

		if (!activeSession) return;
		if (activeSession.harness) {
			draft = '';
			const page = attachedPage;
			attachedPage = null;
			await sendHarnessMessage(input, activeSession.id, page);
			return;
		}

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

	async function updateSkillPicker(el: HTMLTextAreaElement) {
		const end = el.selectionStart;
		const match = el.value.slice(0, end).match(/(?:^|\s)\$([a-zA-Z0-9_-]*)$/);
		if (!match) {
			skillQuery = null;
			return;
		}
		skillStart = end - match[1].length - 1;
		skillEnd = end;
		skillQuery = match[1];
		skillIndex = 0;
		const harness = selectedHarness ?? 'codex';
		if (skillStatus === 'idle' || skillStatus === 'error' || skillNamesHarness !== harness) {
			skillStatus = 'loading';
			skillNamesHarness = harness;
			try {
				skillNames = await listHarnessSkills(harness);
				skillStatus = 'ready';
			} catch {
				skillStatus = 'error';
			}
		}
	}

	function insertSkill(name: string) {
		const inserted = `${skillPrefix(selectedHarness ?? 'codex')}${name} `;
		draft = draft.slice(0, skillStart) + inserted + draft.slice(skillEnd);
		skillQuery = null;
		composerRef?.focusAt(skillStart + inserted.length);
	}

	function handleSkillKeydown(event: KeyboardEvent) {
		if (skillQuery === null) return;
		if (event.key === 'Escape') {
			event.preventDefault();
			skillQuery = null;
		} else if (skillMatches.length && (event.key === 'ArrowDown' || event.key === 'ArrowUp')) {
			event.preventDefault();
			skillIndex =
				(skillIndex + (event.key === 'ArrowDown' ? 1 : -1) + skillMatches.length) %
				skillMatches.length;
		} else if (skillMatches.length && (event.key === 'Enter' || event.key === 'Tab')) {
			event.preventDefault();
			insertSkill(skillMatches[skillIndex] ?? skillMatches[0]);
		}
	}

	onMount(async () => {
		try {
			const savedOpen = sessionStorage.getItem(HISTORY_OPEN_KEY);
			if (savedOpen === '0') historyOpen = false;
			const savedDraft = sessionStorage.getItem(DRAFT_KEY);
			if (savedDraft) draft = savedDraft;
		} catch {
			// Ignore unavailable storage.
		}

		const userId = appAuthStore.getUser()?.id;
		if (userId) {
			chatUser = userId;
			selectionStorageKey = `chenweb:chatter:${userId}:selection`;
			try {
				const saved = JSON.parse(localStorage.getItem(selectionStorageKey) ?? 'null');
				if (typeof saved?.agent === 'string') savedAgent = saved.agent;
				if (saved?.models && typeof saved.models === 'object' && !Array.isArray(saved.models)) {
					savedModels = Object.fromEntries(
						Object.entries(saved.models).filter(([, value]) => typeof value === 'string')
					) as Record<string, string>;
				}
			} catch {
				// Ignore invalid storage.
			}
		}

		window.addEventListener('pagehide', leavePage);

		await loadVibePolicy();
		void loadWorkspaces();
		await restoreChat();
		await Promise.all([loadSettings(), loadPrompts(), loadSlashCommands(), loadSessions()]);
		mountDone = true;
		applyRemoteChatState();
	});

	function leavePage() {
		leaving = true;
		persist();
	}

	onDestroy(() => {
		// onDestroy also runs after server rendering, where there is no window and nothing to save.
		if (typeof window === 'undefined') return;
		clearTimeout(draftSyncTimer);
		window.removeEventListener('pagehide', leavePage);
		// Moving to a page with its own chat (the desktop, or away from it): that chat follows the turn.
		persist();
		following.abort();
	});
</script>

<!-- Agent doc windows the agent opened on this page (part of the page, so they are in its picture). -->
<AgentDocWindows />

{#if !onOpenPage}
	{#each openedPageWindows.list as pageWin (pageWin.id)}
		<OpenedPageWindow
			entry={pageWin}
			onFocus={() => openedPageWindows.front(pageWin.id)}
			onClose={() => openedPageWindows.close(pageWin.id)}
		/>
	{/each}
{/if}

{#if vibePolicyPopup}
	<dialog
		bind:this={vibePopupEl}
		use:movableDialog
		onclose={() => (vibePolicyPopup = null)}
		data-no-capture
		aria-labelledby="vibe-policy-popup-title"
		class="fixed z-9999 m-0 w-105 max-w-[92vw] min-w-72 resize overflow-auto rounded-2xl border border-amber-300/80 bg-white p-0 text-slate-900 shadow-2xl"
	>
		<div
			data-drag-handle
			class="flex cursor-move items-center justify-between border-b border-amber-200 bg-amber-50 px-4 py-2.5 select-none"
		>
			<h3 id="vibe-policy-popup-title" class="text-sm font-semibold text-amber-950">
				{vibePolicyPopup.title}
			</h3>
			<button
				type="button"
				class="cursor-pointer rounded px-1.5 py-0.5 text-xs text-amber-800 hover:bg-amber-100"
				aria-label={m.chatter_01_close()}
				onclick={() => (vibePolicyPopup = null)}
			>
				✕
			</button>
		</div>
		<div class="p-4 text-sm text-slate-700">
			<p class="leading-relaxed">{vibePolicyPopup.message}</p>
			<div class="mt-4 flex justify-end">
				<button
					type="button"
					class="cursor-pointer rounded-lg bg-slate-900 px-3.5 py-1.5 text-xs font-semibold text-white hover:bg-slate-800"
					onclick={() => (vibePolicyPopup = null)}
				>
					{m.page_chat_vibe_ok()}
				</button>
			</div>
		</div>
	</dialog>
{/if}

<div data-page-chat class={hidden ? 'hidden' : 'contents'}>
	<!-- Chat History Mini-Window (opened on the right of desktop, moveable, resizeable, closeable) -->
	<DesktopChatHistoryWindow
		open={historyOpen}
		zIndex={historyZIndex}
		onFocus={onFocusHistory}
		initialRect={initialChatState?.history_rect}
		onRectChange={(r) => onPatchChatState?.({ history_rect: r })}
		sessionTitle={activeSession?.title ?? m.semos_desktop_chat_history_title()}
		agentLabel={selectedAgent}
		isHarness={Boolean(activeSession?.harness)}
		harnessItems={activeSession?.items ?? []}
		dialogs={activeSession?.dialogs ?? []}
		running={Boolean(activeSession?.running)}
		sessions={visibleSessions.map((s) => ({ id: s.id, title: s.title }))}
		activeSessionId={activeSession?.id ?? ''}
		{harnessSessionList}
		onSelectSession={selectSession}
		onLoadHarnessSessions={loadHarnessSessions}
		onOpenHarnessSession={openHarnessSession}
		onNewSession={newSession}
		onDecide={decideHarness}
		onReloadPage={reloadPage}
		onClose={() => setHistoryOpen(false)}
	/>

	<!-- Edge-resizable Chat Message Composer at the bottom of desktop -->
	<DesktopChatComposer
		bind:this={composerRef}
		{alwaysShowDock}
		initialSize={initialChatState?.composer_size}
		onSizeChange={(s) => onPatchChatState?.({ composer_size: s })}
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
		sendDisabled={geminiUnavailable}
		{historyOpen}
		{commandNotice}
		onSelectAgent={selectAgent}
		onSelectModel={selectModel}
		onSelectMode={(mode) => {
			chosenMode = mode;
			if (appliedRemoteChatState) onPatchChatState?.({ selected_mode: mode });
		}}
		onSelectResult={(result) => {
			selectedResult = result;
			if (appliedRemoteChatState) onPatchChatState?.({ selected_result: result });
		}}
		onNewSession={newSession}
		onSend={sendMessage}
		onStop={stopHarnessTurn}
		onToggleHistory={() => setHistoryOpen(!historyOpen)}
		onDismissNotice={() => (commandNotice = null)}
		onInsertSlashCommand={(command) => {
			draft = `${command} `;
			composerRef?.focusAt(draft.length);
		}}
		onUpdateSkillPicker={updateSkillPicker}
		onSkillQueryChange={(query) => {
			skillQuery = query;
			skillIndex = 0;
		}}
		onSkillKeydown={handleSkillKeydown}
		onInsertSkill={insertSkill}
		attachedPage={attachedPage ? { label: attachedLabel } : null}
		onRemoveAttachedPage={() => (attachedPage = null)}
		offer={continueOffer
			? {
					text: m.page_chat_continue_offer({ title: continueOffer.title || continueOffer.harness }),
					accept: m.page_chat_continue(),
					onAccept: () => void continueLastConversation(),
					onDismiss: () => (continueOffer = null)
				}
			: null}
	/>
</div>
