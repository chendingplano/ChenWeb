<script lang="ts">
	import { onMount } from 'svelte';
	import { m } from '$lib/paraglide/messages.js';
	import { appAuthStore } from '@chendingplano/shared';
	import {
		chatterService,
		type ChatterDialogItem,
		type ChatterSettings
	} from '$lib/services/chatterService';
	import {
		HARNESS_BY_AGENT,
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
		HarnessRequestError,
		type HarnessDecision,
		type HarnessSession
	} from '$lib/services/harnessFrontendService';
	import {
		applyEvent,
		itemsFromHistory,
		withDecision,
		type HarnessItem
	} from '$lib/components/shared-ui/harness-conversation';
	import { filesApi } from '$lib/components/shared-ui/file-explorer/explorer-api';
	import DesktopChatComposer, {
		type ModelChoice,
		type PromptItem
	} from './DesktopChatComposer.svelte';
	import DesktopChatHistoryWindow from './DesktopChatHistoryWindow.svelte';

	interface Props {
		alwaysShowDock: boolean;
	}

	let { alwaysShowDock }: Props = $props();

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
		agents: ['OpenClaw', 'Claude Code', 'Codex', 'DeepSeek Harness', 'Qwen Code', 'OpenCode', 'pi'],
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

	const selectedHarness = $derived(HARNESS_BY_AGENT[selectedAgent]);
	let chosenMode = $state<HarnessPermissionMode>('auto');
	const modeChoices = $derived(HARNESS_MODES[selectedHarness] ?? []);
	const selectedMode = $derived(modeChoices.includes(chosenMode) ? chosenMode : 'default');
	const modelChoices = $derived<ModelChoice[]>(
		selectedHarness
			? (harnessModels[selectedHarness] ?? [])
			: settings.models.map((model) => ({ value: model, label: model }))
	);

	let sessions = $state<ChatSession[]>([
		{ id: 'desktop-local-1', title: m.chatter_01_new_session(), dialogs: [] }
	]);
	let activeSessionId = $state('desktop-local-1');
	let harnessSessionList = $state<HarnessSession[]>([]);
	let selectedWorkspaceId = $state<number | null>(null);

	let draft = $state('');
	let historyOpen = $state(true);
	let commandNotice = $state<string | null>(null);
	let composerRef = $state<DesktopChatComposer>();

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

	const slashMatches = $derived(
		draft.startsWith('/')
			? settings.slashCommands.filter((command) =>
					command.toLowerCase().includes(draft.toLowerCase())
				)
			: []
	);

	const visibleSessions = $derived(
		sessions.filter((session) => (session.harness ?? '') === (selectedHarness ?? ''))
	);

	const activeSession = $derived(
		visibleSessions.find((session) => session.id === activeSessionId) ?? visibleSessions[0]
	);

	$effect(() => {
		try {
			sessionStorage.setItem(DRAFT_KEY, draft);
		} catch {
			// Ignore unavailable storage.
		}
	});

	function setHistoryOpen(next: boolean) {
		historyOpen = next;
		try {
			sessionStorage.setItem(HISTORY_OPEN_KEY, next ? '1' : '0');
		} catch {
			// Ignore unavailable storage.
		}
	}

	function saveSelection() {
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
		sessions = [
			...sessions,
			{
				id,
				title: existing?.title || m.chatter_01_new_session(),
				dialogs: [],
				harness,
				harnessSessionId: existing?.sessionId,
				items: [],
				workspaceId: existing?.workspaceId ?? selectedWorkspaceId ?? undefined
			}
		];
		activeSessionId = id;
		return id;
	}

	function ensureActiveTab() {
		const harness = HARNESS_BY_AGENT[selectedAgent];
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
		const harness = HARNESS_BY_AGENT[selectedAgent];
		const request = ++modelsRequest;
		if (harness && !harnessModels[harness]) {
			modelsStatus = 'loading';
			try {
				const models = await listHarnessModels(harness);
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
			const missing = Object.keys(HARNESS_BY_AGENT).filter((a) => !settings.agents.includes(a));
			if (missing.length) settings = { ...settings, agents: [...settings.agents, ...missing] };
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

	async function openHarnessSession(entry: HarnessSession) {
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
			workspaceId: selectedWorkspaceId ?? undefined
		});
		try {
			const messages = await getHarnessMessages(
				harness,
				entry.sessionId,
				selectedWorkspaceId ?? undefined
			);
			updateSession(id, (session) => ({ ...session, items: itemsFromHistory(messages) }));
		} catch (error) {
			addNotice(
				id,
				`${error instanceof Error ? error.message : String(error)} (MID-20261216-87)`
			);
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

	async function sendHarnessMessage(input: string, sessionId = activeSession?.id) {
		const tab = sessions.find((session) => session.id === sessionId);
		if (!tab?.harness || tab.running) return;
		if (
			tab.harnessSessionId &&
			tab.provider !== undefined &&
			tab.provider !== providerOfModel(selectedModel)
		) {
			const fresh = newHarnessTab(tab.harness, { workspaceId: tab.workspaceId });
			addNotice(fresh, m.chatter_01_new_session_for_provider());
			return sendHarnessMessage(input, fresh);
		}
		const { id, harness } = tab;
		const message = toHarnessSkillSyntax(harness, input);
		updateSession(id, (session) => ({
			...session,
			running: true,
			title:
				session.harnessSessionId || session.items?.length ? session.title : input.slice(0, 40),
			items: [...(session.items ?? []), { kind: 'user', id: `user-${Date.now()}`, text: message }]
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
					workspace_id: tab.workspaceId
				},
				(event) => {
					updateSession(id, (session) => ({
						...session,
						harnessSessionId:
							event.type === 'session' ? event.sessionId : session.harnessSessionId,
						provider: event.type === 'session' ? (event.provider ?? '') : session.provider,
						items: applyEvent(session.items ?? [], event)
					}));
				}
			);
		} catch (error) {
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
			updateSession(id, (session) => ({ ...session, running: false }));
		}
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
		if (!input) return;
		commandNotice = null;
		setHistoryOpen(true);
		ensureActiveTab();

		if (!activeSession) return;
		if (activeSession.harness) {
			draft = '';
			await sendHarnessMessage(input);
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

		void loadWorkspaces();
		await Promise.all([loadSettings(), loadPrompts(), loadSlashCommands(), loadSessions()]);
	});
</script>

<!-- Chat History Mini-Window (opened on the right of desktop, moveable, resizeable, closeable) -->
<DesktopChatHistoryWindow
	open={historyOpen}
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
	onClose={() => setHistoryOpen(false)}
/>

<!-- Edge-resizable Chat Message Composer at the bottom of desktop -->
<DesktopChatComposer
	bind:this={composerRef}
	{alwaysShowDock}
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
	{historyOpen}
	{commandNotice}
	onSelectAgent={selectAgent}
	onSelectModel={selectModel}
	onSelectMode={(mode) => (chosenMode = mode)}
	onSelectResult={(result) => (selectedResult = result)}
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
/>
