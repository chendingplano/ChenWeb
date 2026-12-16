<script lang="ts">
	import { tick, type Snippet } from 'svelte';
	import { captureScroll, restoreScroll, type ScrollSnapshot } from './menu-scroll';
	import type { KbReferenceDetails } from '$lib/services/kbService';
	import { m } from '$lib/paraglide/messages.js';
	import BuildInfoView from '$lib/components/home3/build-info-view.svelte';
	import SystemMonitorView from '$lib/components/home3/system-monitor-view.svelte';
	import DeploymentView from '$lib/components/home3/deployment-view.svelte';
	import CodeMonitorView from '$lib/components/home3/code-monitor-view.svelte';
	import ReusableModulesView from '$lib/components/home3/reusable-modules-view.svelte';
	import type { SiteConfig } from '$lib/services/siteConfigService';
	import DashboardView from '$lib/components/home3/dashboard-view.svelte';
	import SystemDashboardView from '$lib/components/home3/system-dashboard-view.svelte';
	import DocProcessorDashboardView from '$lib/components/home3/doc-processor-dashboard-view.svelte';
	import SiteFooter from '../../../routes/semos/components/SiteFooter.svelte';
	import KbImportView from '$lib/components/home3/kb-import-view.svelte';
	import MetricMgmtView from '$lib/components/home3/metric-mgmt-view.svelte';
	import SummaryGoldView from '$lib/components/home3/summary-gold-view.svelte';
	import TopicGoldView from '$lib/components/home3/topic-gold-view.svelte';
	import ComplianceGoldView from '$lib/components/home3/compliance-gold-view.svelte';
	import ReferencesMgmtView from '$lib/components/home3/references-mgmt-view.svelte';
	import DocGenView from '$lib/components/home3/doc-gen-view.svelte';
	import ImageAnalysisViewer from '$lib/components/shared-ui/image-analysis-viewer/image-analysis-viewer.svelte';
	import DocumentReviewView from '$lib/components/home3/document-review-view.svelte';
	import ProductReviewIntakeView from '$lib/components/home3/product-review-intake-view.svelte';
	import ProductMetricReviewView from '$lib/components/home3/product-metric-review-view.svelte';
	import PromptOptimizerView from '$lib/components/home3/prompt-optimizer-view.svelte';
	import OpenMetadataWorkspace from '$lib/components/home3/openmetadata-workspace.svelte';
	import CdmEditorShell from '$lib/components/cdm/CdmEditorShell.svelte';
	import JetStreamLogsView from '$lib/components/home3/jetstream-logs-view.svelte';
	import DocProcLogsView from '$lib/components/home3/doc-proc-logs-view.svelte';
	import LLMUsageLogsView from '$lib/components/home3/llm-usage-logs-view.svelte';
	import DocReviewLogsView from '$lib/components/home3/doc-review-logs-view.svelte';
	import { findingShelf } from '$lib/components/home3/finding-shelf-store.svelte';
	import FailedLLMCallsView from '$lib/components/home3/failed-llm-calls-view.svelte';
	import AlertLogsView from '$lib/components/home3/alert-logs-view.svelte';
	import SystemLogsView from '$lib/components/home3/system-logs-view.svelte';
	import FileRootsAdminView from '$lib/components/home3/file-roots-admin-view.svelte';
	import FileLocksAdminView from '$lib/components/home3/file-locks-admin-view.svelte';
	import AssistantSpendingAdminView from '$lib/components/home3/assistant-spending-admin-view.svelte';
	import JetStreamEventsView from '$lib/components/home3/jetstream-events-view.svelte';
	import JetStreamSubjectsView from '$lib/components/home3/jetstream-subjects-view.svelte';
	import DiaryView from '$lib/components/home3/diary-view.svelte';
	import ResearchDiaryView from '$lib/components/home3/research-diary-view.svelte';
	import DevPlanView from '$lib/components/home3/dev-plan-view.svelte';
	import ResearchTopicsView from '$lib/components/home3/research-topics-view.svelte';
	import LLMActivitiesView from '$lib/components/home3/llm-activities-view.svelte';
	import LLMAccountsView from '$lib/components/home3/llm-accounts-view.svelte';
	import EmbeddingView from '$lib/components/home3/embedding-view.svelte';
	import LLMModelProfilesView from '$lib/components/home3/llm-model-profiles-view.svelte';
	import LLMModelsView from '$lib/components/home3/llm-models-view.svelte';
	import DecisionPlaygroundView from '$lib/components/home3/decision-playground-view.svelte';
	import ChadSessionsView from '$lib/components/home3/chad-sessions-view.svelte';
	import HarnessProvidersView from '$lib/components/home3/harness-providers-view.svelte';
	import HarnessSessionsView from '$lib/components/home3/harness-sessions-view.svelte';
	import MetricReviewView from '$lib/components/home3/metric-review-view.svelte';
	import MetricScoreView from '$lib/components/home3/metric-score-view.svelte';
	import SummaryScoreView from '$lib/components/home3/summary-score-view.svelte';
	import ReferenceScoreView from '$lib/components/home3/reference-score-view.svelte';
	import ProvisionScoreView from '$lib/components/home3/provision-score-view.svelte';
	import ProvisionMgmtView from '$lib/components/home3/provision-mgmt-view.svelte';
	import ProductScoreView from '$lib/components/home3/product-score-view.svelte';
	import ProductViewer from '$lib/components/shared-ui/product-viewer/product-viewer.svelte';
	import DbConsistencyView from '$lib/components/home3/db-consistency-view.svelte';
	import CleanArtifactDataView from '$lib/components/home3/clean-artifact-data-view.svelte';
	import DbMaintLogView from '$lib/components/home3/db-maint-log-view.svelte';
	import ResolveAmbiguousObjectsView from '$lib/components/home3/resolve-ambiguous-objects-view.svelte';
	import ObjectTypesView from '$lib/components/home3/object-types-view.svelte';
	import ResolveMetricRangeTypesView from '$lib/components/home3/resolve-metric-range-types-view.svelte';
	import ResolveOrphanedLabelsView from '$lib/components/home3/resolve-orphaned-labels-view.svelte';
	import SchedulesView from '$lib/components/home3/schedules-view.svelte';
	import DocProcessConfigView from '$lib/components/home3/doc-process-config-view.svelte';
	import ExtractorConfigView from '$lib/components/home3/extractor-config-view.svelte';
	import ProductsConfigView from '$lib/components/home3/products-config-view.svelte';
	import DocProcessDagView from '$lib/components/home3/doc-process-dag-view.svelte';
	import DocProcessorsView from '$lib/components/home3/doc-processors-view.svelte';
	import SemanticDecisionCandidatesView from '$lib/components/home3/semantic-decision-candidates-view.svelte';
	import SemanticAssertionsView from '$lib/components/home3/semantic-assertions-view.svelte';
	import SemanticRetryQueueView from '$lib/components/home3/semantic-retry-queue-view.svelte';
	import AssertionEvidenceView from '$lib/components/home3/assertion-evidence-view.svelte';
	import UserManagementView from '$lib/components/home3/user-management-view.svelte';
	import RoleManagementView from '$lib/components/home3/role-management-view.svelte';
	import AccessControlsView from '$lib/components/home3/access-controls-view.svelte';
	import BenchmarkSetupView from '$lib/components/home3/benchmark-setup-view.svelte';
	import QuestionGeneratorView from '$lib/components/home3/question-generator-view.svelte';
	import HybridSearchBenchmarkView from '$lib/components/home3/hybrid-search-benchmark-view.svelte';
	import HybridSearchBenchmarkAnalyzeView from '$lib/components/home3/hybrid-search-benchmark-analyze-view.svelte';
	import PiHarnessAdminView from '$lib/components/home3/pi-harness-admin-view.svelte';
	import PageConfigAdminView from '$lib/components/home3/page-config-admin-view.svelte';
	import DocGroupsAdminView from '$lib/components/home3/doc-groups-admin-view.svelte';
	import DocGroupsCardsView from '$lib/components/home3/doc-groups-cards-view.svelte';
	import KanbanBoardView from '$lib/components/home3/kanban-board-view.svelte';
	import AgentsView from '$lib/components/home3/agents-view.svelte';
	import ProjectsView from '$lib/components/home3/projects-view.svelte';
	import SkillMgmtView from '$lib/components/home3/skill-mgmt-view.svelte';
	import DocFacetsView from '$lib/components/home3/doc-facets-view.svelte';
	import OntologyTopicsView from '$lib/components/home3/ontology-topics-view.svelte';
	import OntologyFeaturesView from '$lib/components/home3/ontology-features-view.svelte';
	import OntologyKeywordsView from '$lib/components/home3/ontology-keywords-view.svelte';
	import ScientificPaperConfigView from '$lib/components/home3/scientific-paper-config-view.svelte';
	import FastEvolveConfigView from '$lib/components/home3/fast-evolve-config-view.svelte';
	import DocProcessorDefaultsView from '$lib/components/home3/doc-processor-defaults-view.svelte';
	import AnalyzeImagesConfigView from '$lib/components/home3/analyze-images-config-view.svelte';
	import ScientificPaperSearchView from '$lib/components/home3/scientific-paper-search-view.svelte';
	import KbSearchLabView from '$lib/components/home3/kb-search-lab-view.svelte';
	import VideoManagementView from '$lib/components/home3/video-management-view.svelte';
	import ExternalTerminologyResourcesView from '$lib/components/home3/external-terminology-resources-view.svelte';
	import ReviewExternalResourcesView from '$lib/components/home3/review-external-resources-view.svelte';
	import SyncDataView from '$lib/components/home3/sync-data-view.svelte';
	import ProductDrawingsView from '$lib/components/home3/product-drawings-view.svelte';
	import TrainingVideoViewer from '$lib/components/home3/training-video-viewer.svelte';
	import DocumentBuilderView from '$lib/components/shared-ui/document-builder/document-builder-view.svelte';
	import CurrentUserInfoView from '$lib/components/home3/current-user-info-view.svelte';
	import KeywordRewriteRulesView from '$lib/components/home3/keyword-rewrite-rules-view.svelte';
	import CalendarAdminView from '$lib/components/home3/calendar-admin-view.svelte';
	import PeakHoursView from '$lib/components/home3/peak-hours-view.svelte';
	import ReleasesView from '$lib/components/home3/releases-view.svelte';
	import PricesView from '$lib/components/home3/prices-view.svelte';
	import MechanicalProductNamesImportView from '$lib/components/home3/mechanical-product-names-import-view.svelte';
	import Canvas01 from '$lib/components/shared-ui/canvas-01.svelte';
	import WpiEditor from '$lib/components/shared-ui/wpi-editor.svelte';
	import Chatter01 from '$lib/components/shared-ui/chatter-01.svelte';
	import ChevronRightIcon from '@lucide/svelte/icons/chevron-right';
	import PanelRightIcon from '@lucide/svelte/icons/panel-right';
	import ChevronDownIcon from '@lucide/svelte/icons/chevron-down';
	import ChevronUpIcon from '@lucide/svelte/icons/chevron-up';
	import BotIcon from '@lucide/svelte/icons/bot';
	import ZapIcon from '@lucide/svelte/icons/zap';
	import LayoutGridIcon from '@lucide/svelte/icons/layout-grid';
	import CodeIcon from '@lucide/svelte/icons/code-2';
	import UserIcon from '@lucide/svelte/icons/user';
	import BookOpenIcon from '@lucide/svelte/icons/book-open';
	import SettingsIcon from '@lucide/svelte/icons/settings';
	import InfoIcon from '@lucide/svelte/icons/info';
	import ShieldIcon from '@lucide/svelte/icons/shield';
	import BookMarkedIcon from '@lucide/svelte/icons/book-marked';
	import BrainIcon from '@lucide/svelte/icons/brain';

	type ActiveSelection = {
		itemId: string;
		childId?: string;
		itemTitle: string;
		childTitle?: string;
	};

	let {
		darkMode = true,
		activeMenu = null,
		shelfOpen = true,
		autoShrinkExpand = false,
		railOffset = 56,
		siteConfig,
		analyzeResultId = null,
		onToggleShelf,
		onMetricDetailsChange,
		onSummaryDetailsChange,
		onImageViewerDetailsChange,
		onArtifactDetailsChange,
		onReferenceDetailsChange = (_details: KbReferenceDetails | null) => {},
		onSelectReferences = (
			_references: {
				production: Record<string, unknown> | null;
				gold: Record<string, unknown> | null;
			} | null
		) => {},
		onSelectMetrics = (
			_metrics: {
				production: Record<string, unknown> | null;
				gold: Record<string, unknown> | null;
			} | null
		) => {},
		onAutoShrinkExpandChange = (_enabled: boolean) => {},
		onFocusModeChange = (_focused: boolean) => {},
		onOpenChat = () => {}
	}: {
		darkMode: boolean;
		activeMenu: ActiveSelection | null;
		shelfOpen: boolean;
		autoShrinkExpand?: boolean;
		railOffset?: number;
		siteConfig: SiteConfig;
		/** Hybrid Search Benchmark result shown by the run page's Analyze tab. */
		analyzeResultId?: number | null;
		onToggleShelf: () => void;
		onMetricDetailsChange?: (details: Snippet | null) => void;
		onSummaryDetailsChange?: (details: Snippet | null) => void;
		onImageViewerDetailsChange?: (details: Snippet | null) => void;
		onArtifactDetailsChange?: (details: Snippet | null) => void;
		onReferenceDetailsChange?: (details: KbReferenceDetails | null) => void;
		onSelectReferences?: (
			references: {
				production: Record<string, unknown> | null;
				gold: Record<string, unknown> | null;
			} | null
		) => void;
		onSelectMetrics?: (
			metrics: {
				production: Record<string, unknown> | null;
				gold: Record<string, unknown> | null;
			} | null
		) => void;
		onAutoShrinkExpandChange?: (enabled: boolean) => void;
		onFocusModeChange?: (focused: boolean) => void;
		onOpenChat?: () => void;
	} = $props();

	// --- Layout constants ---
	const radiusCard = '12px'; // cards, panels
	const radiusButton = '8px'; // buttons

	// --- Design tokens ---
	let pageBg = $derived(darkMode ? '#171B26' : '#F2F4F7');
	let cardBg = $derived(darkMode ? '#1F2333' : '#FFFFFF');
	let surface2 = $derived(darkMode ? '#252A3A' : '#ECEEF2');
	let borderColor = $derived(darkMode ? '#2D3348' : '#E4E6EB');
	let accent = $derived(darkMode ? '#818CF8' : '#6366F1');
	let accentTint = $derived(darkMode ? 'rgba(129,140,248,0.15)' : 'rgba(99,102,241,0.10)');
	let textPrimary = $derived(darkMode ? '#E2E8F0' : '#111827');
	let textSecondary = $derived(darkMode ? '#94A3B8' : '#6B7280');
	let textMuted = $derived(darkMode ? '#64748B' : '#9CA3AF');

	// Section icon map
	const sectionIcons: Record<string, any> = {
		agents: BotIcon,
		chat: BotIcon,
		skills: ZapIcon,
		applications: LayoutGridIcon,
		coding: CodeIcon,
		personal: UserIcon,
		knowledge: BookOpenIcon,
		settings: SettingsIcon,
		about: InfoIcon,
		'system-admin': ShieldIcon,
		jetstream: ShieldIcon,
		'my-workspace': BookMarkedIcon,
		'knowledge-engineering': BrainIcon,
		ontology: BrainIcon
	};

	// Section descriptions
	const sectionDesc: Record<string, string> = {
		agents: m.content_panel_manage_browse_and_create_ai(),
		chat: m.content_panel_chat_with_multiple_agents_and(),
		skills: m.content_panel_discover_and_manage_modular_skills(),
		applications: m.content_panel_connect_and_manage_third_party(),
		coding: m.content_panel_ai_powered_coding_assistance_review(),
		personal: 'Your personal AI assistant for tasks, calendar, and email.',
		knowledge: m.content_panel_your_document_library_and_semantic(),
		settings: m.content_panel_configure_your_workspace_models_and(),
		about: m.content_panel_version_info_credits_and_system(),
		jetstream: m.content_panel_operational_monitoring_and_diagnostics_for(),
		'system-admin': m.content_panel_system_administration_jetstream_monitoring_doc(),
		'my-workspace': m.content_panel_your_personal_workspace_diary_notes(),
		'knowledge-engineering': m.content_panel_manage_research_topic_beans_articles(),
		research: m.content_panel_research_desc(),
		ontology: m.content_panel_browse_and_manage_ontology_artifacts()
	};

	// These pages have been reviewed for safe retention; other pages keep their existing lifecycle.
	const retainedPages = [
		{ id: 'apps-document-review', component: DocumentReviewView },
		{ id: 'apps-standard-compliance-review', component: DocumentReviewView },
		{ id: 'apps-product-compliance-review', component: DocumentReviewView },
		{ id: 'apps-technical-document-compliance-review', component: DocumentReviewView },
		{ id: 'apps-company-policy-compliance-review', component: DocumentReviewView },
		{ id: 'apps-user-manual-compliance-review', component: DocumentReviewView },
		{ id: 'apps-installation-manual-compliance-review', component: DocumentReviewView },
		{ id: 'sysadmin-scientific-paper-config', component: ScientificPaperConfigView },
		{ id: 'sysadmin-fast-evolve-config', component: FastEvolveConfigView },
		{ id: 'sysadmin-config-doc-processors-default', component: DocProcessorDefaultsView },
		{ id: 'sysadmin-config-doc-processors-analyze-images', component: AnalyzeImagesConfigView },
		{ id: 'scientific-paper-search', component: ScientificPaperSearchView },
		{ id: 'doc-processor-dashboard', component: DocProcessorDashboardView },
		{ id: 'dashboard-system', component: SystemDashboardView },
		{ id: 'kb-import', component: KbImportView },
		{ id: 'sysadmin-resources-sync-data', component: SyncDataView },
		{ id: 'sysadmin-llm-compliance-gold', component: ComplianceGoldView },
		{ id: 'sysadmin-llm-topics-gold', component: TopicGoldView },
		{ id: 'sysadmin-jetstream-events', component: JetStreamEventsView },
		{ id: 'sysadmin-jetstream-subjects', component: JetStreamSubjectsView },
		{ id: 'sysadmin-alert-logs', component: AlertLogsView },
		{ id: 'sysadmin-system-logs', component: SystemLogsView },
		{ id: 'sysadmin-file-roots', component: FileRootsAdminView },
		{ id: 'sysadmin-file-locks', component: FileLocksAdminView },
		{ id: 'sysadmin-assistant-spending', component: AssistantSpendingAdminView },
		{ id: 'sysadmin-failed-llm-calls', component: FailedLLMCallsView },
		{ id: 'sysadmin-db-maint-log', component: DbMaintLogView },
		{ id: 'sysadmin-system-build-info', component: BuildInfoView },
		{ id: 'sysadmin-system-monitor', component: SystemMonitorView },
		{ id: 'sysadmin-system-deployment', component: DeploymentView }
	];
	let compliancePageTitles = $derived<Record<string, string>>({
		'apps-standard-compliance-review': m.nav_apps_standard_compliance_review(),
		'apps-product-compliance-review': m.nav_apps_product_compliance_review(),
		'apps-technical-document-compliance-review': m.nav_apps_technical_document_compliance_review(),
		'apps-company-policy-compliance-review': m.nav_apps_company_policy_compliance_review(),
		'apps-user-manual-compliance-review': m.nav_apps_user_manual_compliance_review(),
		'apps-installation-manual-compliance-review': m.nav_apps_installation_manual_compliance_review()
	});
	let visitedPages = $state<string[]>([]);
	let contentMain: HTMLElement;
	let previousPage: string | undefined;
	const pageScroll = new Map<string, ScrollSnapshot>();
	$effect.pre(() => {
		const current = activeMenu?.childId;
		if (current === previousPage) return;
		if (previousPage && contentMain) {
			const previous = contentMain.querySelector<HTMLElement>(
				`[data-retained-page="${previousPage}"]`
			);
			if (previous) pageScroll.set(previousPage, captureScroll(contentMain, previous));
		}
		previousPage = current;
		if (
			current &&
			retainedPages.some((entry) => entry.id === current) &&
			!visitedPages.includes(current)
		) {
			visitedPages = [...visitedPages, current];
		}
		if (current && pageScroll.has(current)) {
			void tick().then(() => {
				if (previousPage === current && contentMain)
					restoreScroll(contentMain, pageScroll.get(current)!);
			});
		}
	});
	let wpiEditorVisited = $state(false);
	let imageDemosVisited = $state(false);
	$effect(() => {
		if (activeMenu?.childId === 'wpi-editor') wpiEditorVisited = true;
		if (activeMenu?.childId === 'tools-image-generation-demos') imageDemosVisited = true;
	});
	let sectionId = $derived(activeMenu?.itemId ?? 'dashboard');
	let isDashboard = $derived(sectionId === 'dashboard' || !activeMenu);
	// Chat stays mounted once opened, so its tabs, open pages and running turns
	// survive a visit to another menu page.
	let chatVisited = $state(false);
	$effect(() => {
		if (sectionId === 'chat') chatVisited = true;
	});
	let metricsHeaderVisible = $state(true);
	const isMetricsView = $derived(
		activeMenu?.childId === 'kb-metrics' || activeMenu?.childId === 'sysadmin-llm-metrics-gold'
	);
	$effect(() => {
		// Reset when navigating to a different page, without persisting the folded state.
		activeMenu?.childId;
		metricsHeaderVisible = true;
	});

	// Product Review: starting a review swaps the embedded intake view for the
	// embedded results view (same nav item, no navigation away from the
	// shell); leaving the nav item resets back to the intake view.
	let productReviewRunId = $state<number | null>(null);
	let productReviewOpen = $derived(activeMenu?.childId === 'apps-product-review' && !!productReviewRunId);
	$effect(() => {
		if (activeMenu?.childId !== 'apps-product-review') {
			productReviewRunId = null;
		}
	});

	// Chat's topbar toggle controls its Dialog/Context/Settings column, not the context shelf.
	let chatInfoOpen = $state(true);
	let topbarPanelOpen = $derived(sectionId === 'chat' ? chatInfoOpen : shelfOpen);
	function toggleTopbarPanel() {
		if (sectionId === 'chat') chatInfoOpen = !chatInfoOpen;
		else onToggleShelf();
	}

	// Flow pages scroll naturally and show the footer at the bottom.
	// App-shell pages (chat, resolve-ambiguous, llm-usage-logs) fill the viewport, manage their
	// own internal scroll (need min-h-0 on the content wrapper), and hide the footer.
	// An open Document Review report (findingShelf.active) hides it too.
	let showFooter = $derived(
		sectionId !== 'chat' &&
			!productReviewOpen &&
			!findingShelf.active &&
			activeMenu?.childId !== 'sysadmin-system-monitor' &&
			activeMenu?.childId !== 'dev-demos-customers' &&
			activeMenu?.childId !== 'tools-image-generation-demos' &&
			activeMenu?.childId !== 'sysadmin-question-generator' &&
			activeMenu?.childId !== 'sysadmin-db-resolve-ambiguous' &&
			activeMenu?.childId !== 'sysadmin-db-object-types' &&
			activeMenu?.childId !== 'sysadmin-db-resolve-metric-range-types' &&
			activeMenu?.childId !== 'sysadmin-db-resolve-orphaned-labels' &&
			activeMenu?.childId !== 'sysadmin-llm-usage-logs' &&
			activeMenu?.childId !== 'sysadmin-llm-review-metrics' &&
			activeMenu?.childId !== 'sysadmin-llm-metrics-gold' &&
			activeMenu?.childId !== 'sysadmin-llm-summaries-gold' &&
			activeMenu?.childId !== 'sysadmin-llm-topics-gold' &&
			activeMenu?.childId !== 'sysadmin-llm-compliance-gold' &&
			activeMenu?.childId !== 'sysadmin-llm-metrics-benchmark' &&
			activeMenu?.childId !== 'sysadmin-llm-summaries-benchmark' &&
			activeMenu?.childId !== 'sysadmin-llm-references-gold' &&
			activeMenu?.childId !== 'sysadmin-llm-references-benchmark' &&
			activeMenu?.childId !== 'sysadmin-llm-provisions-gold' &&
			activeMenu?.childId !== 'sysadmin-llm-provisions-benchmark' &&
			activeMenu?.childId !== 'sysadmin-llm-products-gold' &&
			activeMenu?.childId !== 'sysadmin-llm-products-benchmark' &&
			activeMenu?.childId !== 'sysadmin-llm-chat-sessions' &&
			activeMenu?.childId !== 'sysadmin-llm-harness-sessions' &&
			activeMenu?.childId !== 'sysadmin-doc-proc-logs' &&
			activeMenu?.childId !== 'sysadmin-doc-review-logs' &&
			activeMenu?.childId !== 'sysadmin-alert-logs' &&
			activeMenu?.childId !== 'sysadmin-failed-llm-calls' &&
			activeMenu?.childId !== 'sysadmin-doc-process-config-products' &&
			!['sysadmin-doc-process-config-metrics-simple', 'sysadmin-doc-process-config-references', 'sysadmin-doc-process-config-provisions'].includes(activeMenu?.childId ?? '') &&
			activeMenu?.childId !== 'sysadmin-doc-process-semantic-decision-candidates' &&
			activeMenu?.childId !== 'sysadmin-doc-process-semantic-assertions' &&
			activeMenu?.childId !== 'cdm-editor' &&
			activeMenu?.childId !== 'research-diary' &&
			!(activeMenu?.childId === 'sysadmin-hybrid-search-benchmark-run' && analyzeResultId)
	);
</script>

<main
	bind:this={contentMain}
	class="relative flex min-h-0 min-w-0 flex-1 flex-col {activeMenu?.childId === 'sysadmin-llm-chat-sessions' || activeMenu?.childId === 'sysadmin-llm-harness-sessions' || activeMenu?.childId === 'research-diary' || productReviewOpen
		? 'overflow-hidden'
		: 'overflow-y-auto'}"
	style="background:{pageBg}; scrollbar-width:thin; scrollbar-color:{borderColor} transparent;"
>
	<!-- Topbar: breadcrumb + shelf toggle -->
	{#if !isDashboard}
		<div
			class="sticky top-0 flex shrink-0 items-center justify-between px-6 py-3"
			style="background:{pageBg}; border-bottom:1px solid {borderColor}; z-index:5;"
		>
			<!-- Breadcrumb -->
			<nav class="flex items-center gap-1.5" style="font-size:13px; color:{textMuted};">
				<span>{m.content_panel_home()}</span>
				<ChevronRightIcon class="h-3 w-3" />
				<span style="color:{textSecondary};">{activeMenu?.itemTitle}</span>
				{#if activeMenu?.childTitle}
					<ChevronRightIcon class="h-3 w-3" />
					<span style="color:{textPrimary}; font-weight:500;">{activeMenu.childTitle}</span>
				{/if}
			</nav>
			<div class="flex items-center gap-2">
				{#if isMetricsView}
					<button
						type="button"
						onclick={() => (metricsHeaderVisible = !metricsHeaderVisible)}
						class="flex cursor-pointer items-center gap-1.5 rounded-lg px-2.5 py-1.5 transition-colors duration-150"
						style="background:{accentTint}; color:{accent}; font-size:12px; border:none;"
						aria-expanded={metricsHeaderVisible}
						aria-controls="metrics-header"
					>
						{#if metricsHeaderVisible}<ChevronUpIcon class="h-3.5 w-3.5" />{:else}<ChevronDownIcon
								class="h-3.5 w-3.5"
							/>{/if}
						{metricsHeaderVisible ? m.metric_mgmt_hide_header() : m.metric_mgmt_show_header()}
					</button>
				{/if}
				<!-- Pages with their own multi-pane layout use the shelf's space. -->
				{#if activeMenu?.childId !== 'apps-product-review' && activeMenu?.childId !== 'sysadmin-llm-review-metrics'}
					<button
						onclick={toggleTopbarPanel}
						class="flex cursor-pointer items-center gap-1.5 rounded-lg px-2.5 py-1.5 transition-colors duration-150"
						style="background:{accentTint}; color:{accent}; font-size:12px; border:none;"
						aria-label={topbarPanelOpen
							? m.content_panel_close_context_panel()
							: m.content_panel_open_context_panel()}
					>
						<PanelRightIcon class="h-3.5 w-3.5" />
						{topbarPanelOpen ? m.content_panel_close_panel() : m.content_panel_open_panel()}
					</button>
				{/if}
			</div>
		</div>
	{/if}

	<!-- Keep the editor mounted so navigation preserves its working state. -->
	{#if wpiEditorVisited}
		<div
			style:visibility={activeMenu?.childId === 'wpi-editor' ? 'visible' : 'hidden'}
			inert={activeMenu?.childId !== 'wpi-editor'}
			aria-hidden={activeMenu?.childId !== 'wpi-editor'}
		>
			<WpiEditor
				{darkMode}
				{railOffset}
				active={activeMenu?.childId === 'wpi-editor'}
				onClose={() => {}}
			/>
		</div>
	{/if}

	<!-- Main content area -->
	<div class="min-w-0 flex-1 {showFooter ? '' : 'min-h-0'}">
		{#if imageDemosVisited}
			<div class="h-full select-text" hidden={activeMenu?.childId !== 'tools-image-generation-demos'} inert={activeMenu?.childId !== 'tools-image-generation-demos'}>
				<iframe src={darkMode ? '/demos/token-bucket.html' : '/demos/token-bucket-light.html'} title={m.nav_tools_image_generation_demos()} class="h-full w-full border-0"></iframe>
			</div>
		{/if}
		{#if chatVisited}
			<div class="h-full" hidden={sectionId !== 'chat'} inert={sectionId !== 'chat'} data-retained-chat>
				<Chatter01 {darkMode} {activeMenu} bind:infoOpen={chatInfoOpen} />
			</div>
		{/if}
		{#each retainedPages as retained (retained.id)}
			{#if visitedPages.includes(retained.id)}
				<div
					class:h-full={retained.id === 'sysadmin-failed-llm-calls' || retained.id === 'sysadmin-alert-logs' || retained.id === 'sysadmin-system-logs' || retained.id === 'sysadmin-llm-compliance-gold' || retained.id === 'sysadmin-llm-topics-gold'}
					class:select-text={retained.component === DocumentReviewView}
					data-retained-page={retained.id}
					hidden={activeMenu?.childId !== retained.id}
					inert={activeMenu?.childId !== retained.id}
				>
					{#if retained.component === DocumentReviewView}
						<DocumentReviewView
							{darkMode}
							complianceOnly={retained.id in compliancePageTitles}
							pageTitle={compliancePageTitles[retained.id]}
							pageConfigKey={retained.id.slice('apps-'.length)}
							active={activeMenu?.childId === retained.id}
						/>
					{:else}
						<retained.component {...({ darkMode } as any)} />
					{/if}
				</div>
			{/if}
		{/each}
		{#if activeMenu?.childId === 'tools-image-generation-demos' || retainedPages.some((entry) => entry.id === activeMenu?.childId)}
			<!-- Retained page is rendered above. -->
		{:else if activeMenu?.childId === 'dev-demos-customers'}
			<iframe
				src="/wpi/customers-demo"
				title={m.nav_dev_demos_customers()}
				class="h-full w-full border-0 select-text"
			></iframe>
		{:else if activeMenu?.childId === 'llm-activities'}
			<LLMActivitiesView {darkMode} />
		{:else if activeMenu?.childId === 'kb-search-lab'}
			<KbSearchLabView {darkMode} />
		{:else if activeMenu?.childId === 'coding-harness-pi'}
			<PiHarnessAdminView {darkMode} />
		{:else if activeMenu?.childId === 'flow'}
			<Canvas01
				{darkMode}
				{railOffset}
				onClose={() => {
					/* no-op — handled by parent navigation */
				}}
			/>
		{:else if activeMenu?.childId === 'kb-metrics'}
			<MetricMgmtView
				{darkMode}
				{onFocusModeChange}
				{onMetricDetailsChange}
				bind:headerVisible={metricsHeaderVisible}
			/>
		{:else if activeMenu?.childId === 'sysadmin-llm-metrics-gold'}
			<MetricMgmtView
				{darkMode}
				{onFocusModeChange}
				{onMetricDetailsChange}
				bind:headerVisible={metricsHeaderVisible}
				source="testbed"
			/>
		{:else if activeMenu?.childId === 'sysadmin-llm-summaries-gold'}
			<SummaryGoldView {darkMode} {onSummaryDetailsChange} />
		{:else if activeMenu?.childId === 'apps-generate-doc'}
			<DocGenView {darkMode} />
		{:else if activeMenu?.childId === 'apps-images'}
			<ImageAnalysisViewer {darkMode} onDetailsChange={onImageViewerDetailsChange} />
		{:else if activeMenu?.childId === 'apps-product-review'}
			{#if productReviewRunId}
				<ProductMetricReviewView
					{darkMode}
					embedded
					initialRunId={productReviewRunId}
					onBack={() => (productReviewRunId = null)}
				/>
			{:else}
				<ProductReviewIntakeView
					{darkMode}
					embedded
					onStartedRun={(runId) => (productReviewRunId = runId)}
				/>
			{/if}
		{:else if activeMenu?.childId === 'prompt-optimizer'}
			<PromptOptimizerView {darkMode} />
		{:else if activeMenu?.childId === 'openmetadata'}
			<OpenMetadataWorkspace {darkMode} />
		{:else if activeMenu?.childId === 'cdm-editor'}
			<CdmEditorShell {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-jetstream-logs'}
			<JetStreamLogsView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-doc-proc-logs'}
			<DocProcLogsView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-llm-usage-logs'}
			<LLMUsageLogsView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-doc-review-logs'}
			<DocReviewLogsView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-llm-accounts'}
			<LLMAccountsView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-llm-embedding'}
			<EmbeddingView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-llm-model-profiles'}
			<LLMModelProfilesView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-llm-models'}
			<LLMModelsView {darkMode} onServerDetailsChange={onMetricDetailsChange} />
		{:else if activeMenu?.childId === 'sysadmin-llm-chat-sessions'}
			<ChadSessionsView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-llm-harness-providers'}
			<HarnessProvidersView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-llm-harness-sessions'}
			<HarnessSessionsView {darkMode} {onOpenChat} />
		{:else if activeMenu?.childId === 'sysadmin-llm-decision-models-playground'}
			<DecisionPlaygroundView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-llm-metrics-benchmark'}
			<MetricScoreView {darkMode} {onSelectMetrics} />
		{:else if activeMenu?.childId === 'sysadmin-llm-summaries-benchmark'}
			<SummaryScoreView {darkMode} {onSummaryDetailsChange} />
		{:else if activeMenu?.childId === 'sysadmin-llm-references-gold'}
			<ReferencesMgmtView {darkMode} source="testbed" {onReferenceDetailsChange} />
		{:else if activeMenu?.childId === 'sysadmin-llm-references-benchmark'}
			<ReferenceScoreView {darkMode} {onSelectReferences} />
		{:else if activeMenu?.childId === 'sysadmin-llm-provisions-gold'}
			<ProvisionMgmtView {darkMode} {onFocusModeChange} source="testbed" />
		{:else if activeMenu?.childId === 'sysadmin-llm-provisions-benchmark'}
			<ProvisionScoreView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-llm-products-gold'}
			<ProductViewer
				{darkMode}
				{onFocusModeChange}
				source="testbed"
				browserInstanceKey="gold-products"
			/>
		{:else if activeMenu?.childId === 'sysadmin-llm-products-benchmark'}
			<ProductScoreView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-llm-review-metrics'}
			<MetricReviewView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-db-consistency'}
			<DbConsistencyView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-db-clean-artifact-data'}
			<CleanArtifactDataView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-db-resolve-ambiguous'}
			<ResolveAmbiguousObjectsView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-db-object-types'}
			<ObjectTypesView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-db-resolve-metric-range-types'}
			<ResolveMetricRangeTypesView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-db-resolve-orphaned-labels'}
			<ResolveOrphanedLabelsView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-schedules'}
			<SchedulesView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-doc-process-config'}
			<DocProcessConfigView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-doc-process-config-products'}
			<ProductsConfigView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-doc-process-config-metrics-simple'}
			<ExtractorConfigView {darkMode} extractor="metrics-simple" />
		{:else if activeMenu?.childId === 'sysadmin-doc-process-config-references'}
			<ExtractorConfigView {darkMode} extractor="references" />
		{:else if activeMenu?.childId === 'sysadmin-doc-process-config-provisions'}
			<ExtractorConfigView {darkMode} extractor="provisions" />
		{:else if activeMenu?.childId === 'sysadmin-doc-process-dag'}
			<DocProcessDagView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-doc-process-processors'}
			<DocProcessorsView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-doc-process-semantic-decision-candidates'}
			<SemanticDecisionCandidatesView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-doc-process-semantic-assertions'}
			<SemanticAssertionsView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-doc-process-assertion-evidence'}
			<AssertionEvidenceView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-doc-process-semantic-retry-queue'}
			<SemanticRetryQueueView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-user-management'}
			<UserManagementView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-role-management'}
			<RoleManagementView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-access-controls'}
			<AccessControlsView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-question-generator'}
			<QuestionGeneratorView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-hybrid-search-benchmark-run'}
			{#if analyzeResultId}
				<HybridSearchBenchmarkAnalyzeView
					{darkMode}
					resultId={analyzeResultId}
					{onMetricDetailsChange}
				/>
			{:else}
				<HybridSearchBenchmarkView {darkMode} />
			{/if}
		{:else if activeMenu?.childId === 'sysadmin-benchmark-setup'}
			<BenchmarkSetupView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-page-config'}
			<PageConfigAdminView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-doc-groups'}
			<DocGroupsAdminView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-resources-documents'}
			<DocGroupsCardsView {darkMode} />
		{:else if activeMenu?.childId === 'diary'}
			<DiaryView {darkMode} />
		{:else if activeMenu?.childId === 'research-diary'}
			<ResearchDiaryView {darkMode} />
		{:else if activeMenu?.childId === 'research-dev-plans'}
			<DevPlanView {darkMode} />
		{:else if activeMenu?.childId === 'ke-research-topics'}
			<ResearchTopicsView {darkMode} />
		{:else if activeMenu?.childId === 'ontology-topics'}
			<OntologyTopicsView {darkMode} {onArtifactDetailsChange} />
		{:else if activeMenu?.childId === 'ontology-keywords'}
			<OntologyKeywordsView {darkMode} />
		{:else if activeMenu?.childId === 'ontology-features' || activeMenu?.childId === 'apps-features'}
			<OntologyFeaturesView {darkMode} />
		{:else if activeMenu?.childId === 'ontology-doc-facets'}
			<DocFacetsView {darkMode} />
		{:else if activeMenu?.itemId === 'skills' && activeMenu?.childId === 'skills-active'}
			<SkillMgmtView {darkMode} initialFilter="activated" />
		{:else if activeMenu?.itemId === 'skills' && activeMenu?.childId === 'skills-create'}
			<SkillMgmtView {darkMode} openAdd={true} />
		{:else if activeMenu?.itemId === 'skills'}
			<SkillMgmtView {darkMode} />
		{:else if activeMenu?.childId === 'ap-board'}
			<KanbanBoardView {darkMode} />
		{:else if activeMenu?.childId === 'ap-agents'}
			<AgentsView {darkMode} />
		{:else if activeMenu?.childId === 'ap-projects'}
			<ProjectsView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-resources-videos'}
			<VideoManagementView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-resources-product-drawings'}
			<ProductDrawingsView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-keyword-rewrite-rules'}
			<KeywordRewriteRulesView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-system-calendar'}
			<CalendarAdminView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-system-code-monitor'}
			<CodeMonitorView {darkMode} />
		{:else if activeMenu?.childId === 'dev-modules'}
			<ReusableModulesView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-system-peak-hours'}
			<PeakHoursView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-system-releases'}
			<ReleasesView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-system-prices'}
			<PricesView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-resources-external-terminology'}
			<ExternalTerminologyResourcesView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-resources-review-external-terminology'}
			<ReviewExternalResourcesView {darkMode} />
		{:else if activeMenu?.childId === 'sysadmin-resources-china-mechanical-product-names'}
			<MechanicalProductNamesImportView {darkMode} />
		{:else if activeMenu?.childId === 'videos-training'}
			<TrainingVideoViewer {darkMode} />
		{:else if activeMenu?.childId?.startsWith('docgroup-')}
			{#key activeMenu.childId}
				{@const ref = activeMenu.childId.slice('docgroup-'.length).split('/')}
				<DocumentBuilderView
					group={ref[0]}
					docId={ref[1] ? Number(ref[1]) : undefined}
					{darkMode}
				/>
			{/key}
		{:else if activeMenu?.childId === 'docs-users-manual'}
			<DocumentBuilderView group="user-manuals" {darkMode} />
		{:else if sectionId === '__user_info__'}
			<CurrentUserInfoView {darkMode} />
		{:else if sectionId === 'chat'}
			<!-- Chat is rendered above and kept while hidden. -->
		{:else if isDashboard}
			<!-- Dashboard shelf toggle in top-right -->
			<div class="flex justify-end px-6 pt-4">
				<button
					onclick={onToggleShelf}
					class="flex cursor-pointer items-center gap-1.5 rounded-lg px-2.5 py-1.5 transition-colors duration-150"
					style="background:{accentTint}; color:{accent}; font-size:12px; border:none;"
					aria-label={shelfOpen
						? m.content_panel_close_context_panel()
						: m.content_panel_open_context_panel()}
				>
					<PanelRightIcon class="h-3.5 w-3.5" />
					{shelfOpen ? m.content_panel_close_panel() : m.content_panel_open_panel()}
				</button>
			</div>
			<DashboardView {darkMode} />
		{:else}
			<!-- Section header + placeholder content -->
			<div class="p-6">
				<div
					class="mb-6 rounded-xl p-6"
					style="background:{cardBg}; border:1px solid {borderColor}; border-radius:{radiusCard};"
				>
					<div class="flex items-start justify-between">
						<div class="flex items-center gap-4">
							{#if sectionIcons[sectionId]}
								{@const IconComponent = sectionIcons[sectionId]}
								<div
									role="presentation"
									class="flex shrink-0 items-center justify-center rounded-xl"
									style="width:48px; height:48px; background:{accentTint}; border:1px solid {accent}30;"
								>
									<IconComponent class="h-6 w-6" style="color:{accent};" />
								</div>
							{/if}
							<div>
								<h1
									style="font-size:20px; font-weight:600; color:{textPrimary}; margin-bottom:4px;"
								>
									{activeMenu?.childTitle ?? activeMenu?.itemTitle}
								</h1>
								<p style="font-size:14px; color:{textSecondary};">
									{sectionDesc[sectionId] ?? m.content_panel_select_a_section_from_the()}
								</p>
							</div>
						</div>
						<button
							class="flex cursor-pointer items-center gap-2 rounded-lg px-4 py-2 transition-opacity duration-150"
							style="background:{accent}; color:white; font-size:13px; font-weight:600; border:none; border-radius:{radiusButton};"
							onmouseenter={(e) => {
								(e.currentTarget as HTMLElement).style.opacity = '0.88';
							}}
							onmouseleave={(e) => {
								(e.currentTarget as HTMLElement).style.opacity = '1';
							}}
						>
							{m.content_panel_new()}
						</button>
					</div>
				</div>

				{#if sectionId === 'settings'}
					<div
						class="space-y-6 rounded-xl p-6"
						style="background:{cardBg}; border:1px solid {borderColor}; border-radius:{radiusCard}; min-height:300px;"
					>
						<div>
							<h2 style="font-size:16px; font-weight:600; color:{textPrimary}; margin-bottom:6px;">
								{m.content_panel_navigation_settings()}
							</h2>
							<p style="font-size:13px; color:{textSecondary};">
								{m.content_panel_control_how_the_left_navigation()}
							</p>
						</div>

						<div
							class="rounded-xl p-5"
							style="background:{surface2}; border:1px solid {borderColor};"
						>
							<div class="flex items-start justify-between gap-6">
								<div>
									<div
										style="font-size:14px; font-weight:600; color:{textPrimary}; margin-bottom:4px;"
									>
										{m.content_panel_auto_shrink_expand()}
									</div>
									<p style="font-size:13px; color:{textSecondary}; line-height:1.5;">
										{m.content_panel_when_enabled_the_left_panel()}
									</p>
								</div>
								<button
									type="button"
									role="switch"
									aria-checked={autoShrinkExpand}
									aria-label={m.content_panel_toggle_auto_shrink_expand()}
									onclick={() => onAutoShrinkExpandChange(!autoShrinkExpand)}
									class="relative shrink-0 cursor-pointer rounded-full transition-colors duration-200"
									style="
										width:52px;
										height:30px;
										padding:3px;
										border:none;
										background:{autoShrinkExpand ? accent : borderColor};
									"
								>
									<span
										class="block rounded-full transition-transform duration-200"
										style="
											width:24px;
											height:24px;
											background:white;
											transform:translateX({autoShrinkExpand ? '22px' : '0'});
										"
									></span>
								</button>
							</div>
							<div
								class="mt-4 inline-flex items-center rounded-full px-3 py-1"
								style="background:{autoShrinkExpand
									? accentTint
									: borderColor}; color:{autoShrinkExpand
									? accent
									: textMuted}; font-size:12px; font-weight:600;"
							>
								{m.content_panel_default_disabled()}
							</div>
						</div>
					</div>
				{:else}
					<!-- Placeholder content card -->
					<div
						role="presentation"
						class="flex items-center justify-center rounded-xl p-8"
						style="background:{cardBg}; border:1px solid {borderColor}; border-radius:{radiusCard}; min-height:300px;"
						onmouseenter={(e) => {
							(e.currentTarget as HTMLElement).style.background = surface2;
						}}
						onmouseleave={(e) => {
							(e.currentTarget as HTMLElement).style.background = cardBg;
						}}
					>
						<div class="text-center">
							{#if sectionIcons[sectionId]}
								{@const IconComponent = sectionIcons[sectionId]}
								<IconComponent
									class="mx-auto mb-4 h-12 w-12"
									style="color:{accent}; opacity:0.4;"
								/>
							{/if}
							<p style="font-size:16px; font-weight:500; color:{textSecondary}; margin-bottom:8px;">
								{activeMenu?.childTitle ?? activeMenu?.itemTitle}
							</p>
							<p style="font-size:13px; color:{textMuted};">
								{m.content_panel_content_for_this_section_will()}
							</p>
						</div>
					</div>
				{/if}
			</div>
		{/if}
	</div>

	{#if showFooter}
		<div style="margin-top:48px;">
			<SiteFooter config={siteConfig} />
		</div>
	{/if}
</main>
