<script lang="ts">
 import { drawLineHighlights } from '$lib/components/home3/pdf-line-highlights';
 import { m } from '$lib/paraglide/messages.js';
 import { onMount } from 'svelte';
 import { theme } from '$lib/stores/theme.svelte';
 import BookOpen from '@lucide/svelte/icons/book-open';
 import FileText from '@lucide/svelte/icons/file-text';
 import FileSpreadsheet from '@lucide/svelte/icons/file-spreadsheet';
 import FileQuestion from '@lucide/svelte/icons/file-question';
 import ImageIcon from '@lucide/svelte/icons/image';
 import ListTree from '@lucide/svelte/icons/list-tree';
 import FileCode from '@lucide/svelte/icons/file-code';
 import Layers from '@lucide/svelte/icons/layers';
 import Network from '@lucide/svelte/icons/network';
 import Globe from '@lucide/svelte/icons/globe';
 import ChartBar from '@lucide/svelte/icons/chart-bar';
 import FileSearch from '@lucide/svelte/icons/file-search';
 import Link from '@lucide/svelte/icons/link';
 import Boxes from '@lucide/svelte/icons/boxes';
 import Clapperboard from '@lucide/svelte/icons/clapperboard';
 import Scale from '@lucide/svelte/icons/scale';
 import Package from '@lucide/svelte/icons/package';
 import Sigma from '@lucide/svelte/icons/sigma';
 import Table from '@lucide/svelte/icons/table';
 import Quote from '@lucide/svelte/icons/quote';
 import Briefcase from '@lucide/svelte/icons/briefcase';
 import Workflow from '@lucide/svelte/icons/workflow';
 import PanelLeftCloseIcon from '@lucide/svelte/icons/panel-left-close';
 import PanelLeftOpenIcon from '@lucide/svelte/icons/panel-left-open';

 import KbInputRecordBrowser from '$lib/components/home3/kb-input-record-browser.svelte';
 import DocumentMetadataPanel from '$lib/components/home3/document-metadata-panel.svelte';
 import LineFileViewer from '$lib/components/home3/line-file-viewer.svelte';
 import MarkdownFilesView from '$lib/components/home3/markdown-files-view.svelte';
 import ChunkViewer from '$lib/components/home3/chunk-mgmt-view.svelte';
 import MetricViewer from '$lib/components/home3/metric-mgmt-view.svelte';
 import ReferencesViewer from '$lib/components/home3/references-mgmt-view.svelte';
 import ProvisionsViewer from '$lib/components/home3/provision-mgmt-view.svelte';
 import PdfViewWindow from '$lib/components/home3/pdf-view-window.svelte';
 import ImageViewer from '$lib/components/shared-ui/image-viewer/image-viewer.svelte';
 import MarkdownViewer from '$lib/components/shared-ui/markdown-viewer/markdown-viewer.svelte';
 import { artifactLabel, normalizeArtifacts, documentFileKind, lineHighlightRect, type Artifact } from '$lib/components/home3/doc-viewer-data';
 import type { PdfPageViewport } from '$lib/components/home3/shared-pdf-viewer.svelte';
 import { updateKbInput, getKbInput, type DocStructureLine, type KbInputRecord, type ListKbInputsParams } from '$lib/services/kbService';
 import { registerAppControls } from '$lib/page-chat/frontend-controller';
 import { buildDocStructureLineViews } from '$lib/components/home3/doc-structure-line-keys.js';
 import { DOC_STRUCTURE_FILTER_OPTIONS } from '$lib/components/home3/doc-structure-filters.js';
 import { listManagedUsers } from '$lib/services/userManagementService';
 import { buildKbInputUpdatePayloadForMetadataEdit, buildUserSelectOptions } from '$lib/components/home3/kb-input-metadata.js';

 interface Props {
  embedded?: boolean;
 }

 let { embedded = false }: Props = $props();

 type Node = { id: string; label: string; endpoint?: string; parameter?: string; field?: string };
 type MetadataEditor = 'text' | 'textarea' | 'datetime' | 'array' | 'json' | 'user-select';
 type MetadataRow = { key: string; label: string; value: string; rawValue: unknown; editable: boolean; editor?: MetadataEditor; editKey?: string; wide?: boolean; pathLike?: boolean; options?: { value: string; label: string }[] };
 let nodes: Node[] = $derived([
  {id:'metadata', label:m.home3_knowledge_document_metadata()},
  {id:'structure', label:m.home3_knowledge_document_structure(), endpoint:'doc-structure'},
  {id:'markdown', label:m.markdown_files_title()},
  {id:'chunks', label:m.chunk_mgmt_chunks(), endpoint:'chunks'},
  {id:'summaries', label:m.home3_knowledge_document_tree(), endpoint:'record-summaries', parameter:'record_id'},
  {id:'projections', label:m.home3_knowledge_semantic_projections(), endpoint:'semantic-projections'},
  {id:'topics', label:m.home3_knowledge_document_topic_tree(), endpoint:'record-topics', parameter:'record_id'},
  {id:'metrics', label:m.home3_knowledge_metrics(), endpoint:'metrics'},
  {id:'extracted-summaries', label:m.home3_knowledge_extracted_summaries(), endpoint:'record-summaries', parameter:'record_id'},
  {id:'references', label:m.references_mgmt_title(), endpoint:'references'},
  {id:'products', label:m.home3_knowledge_products(), endpoint:'products'},
  {id:'scenes', label:m.home3_knowledge_scene_blocks(), endpoint:'scene-blocks'},
  {id:'provisions', label:m.home3_knowledge_provisions(), endpoint:'provisions'},
  {id:'inventory', label:m.home3_knowledge_inventory_items(), endpoint:'inventory-items'},
  {id:'objects', label:m.home3_knowledge_object_manager()},
  {id:'formulas', label:m.doc_viewer_formulas()},
  {id:'tables', label:m.doc_viewer_tables()},
  {id:'quotations', label:m.doc_viewer_quotations()},
  {id:'case-studies', label:m.doc_viewer_case_studies()},
  {id:'workflow', label:m.doc_viewer_workflow()},
  {id:'product-parts', label:m.doc_viewer_product_parts()}
 ]);
 const nodeIcons: Record<string, typeof BookOpen> = {
  metadata: FileText, structure: ListTree,
  markdown: FileCode, chunks: Layers, summaries: ListTree,
  projections: Globe, topics: Network, metrics: ChartBar, 'extracted-summaries': FileSearch,
  references: Link, products: Boxes, scenes: Clapperboard, provisions: Scale,
  inventory: Package, objects: Network, formulas: Sigma, tables: Table,
  quotations: Quote, 'case-studies': Briefcase, workflow: Workflow, 'product-parts': Boxes
 };
 const listParams: Partial<ListKbInputsParams> = {orderBy:'create_time', orderDir:'desc'};
 let selected = $state<KbInputRecord | null>(null);
 let userOptions = $state<{ value: string; label: string }[]>([]);
 let active = $state('metadata');
 let collections = $state<Record<string, readonly Artifact[]>>({});
 let showNonEmpty = $state(false);
 let visibleNodes = $derived(showNonEmpty ? nodes.filter((node) => (collections[node.id]?.length ?? 0) > 0) : nodes);
 let failed = $state<string[]>([]);
 let selectedIndex = $state(0);
 let docPage = $state(1);
 let highlightVersion = $state(0);
 let markdown = $state('');
 let loading = $state(false);
 let recordListFolded = $state(false);
 let recordWidth = $state(300);
 let paneWidths = $state([22, 55, 23]);
 let panelsEl = $state<HTMLDivElement>();
 let resizeState = $state<{ pointerId: number; startX: number; widths: number[]; target: 'record' | 'panes'; index?: number } | null>(null);
 let requestVersion = 0;
 let items = $derived(active === 'metadata' && selected
  ? Object.entries(selected).map(([name, value]) => ({ name, value }))
  : collections[active] ?? []);
 let artifact = $derived(items[selectedIndex] ?? null);
 let structureLines = $derived(buildDocStructureLineViews(items as unknown as DocStructureLine[]));
 let fileUrl = $derived(selected ? `/api/v1/kb/inputs/${selected.id}/file` : '');
 let fileKind = $derived(selected ? documentFileKind(selected) : 'other');
 let isOffice = $derived(fileKind === 'office');
 let previewUrl = $derived(isOffice ? fileUrl + '?preview=pdf' : fileUrl);
 let isImage = $derived(fileKind === 'image');
 let isMarkdown = $derived(fileKind === 'markdown');
 let isPdf = $derived(fileKind === 'pdf');
 const fileIcons = { image: ImageIcon, pdf: FileText, office: FileSpreadsheet, markdown: FileCode, other: FileQuestion };
 function fileKindName(kind: ReturnType<typeof documentFileKind>) {
  return kind === 'image' ? m.doc_viewer_type_image() : kind === 'pdf' ? m.doc_viewer_type_pdf() : kind === 'office' ? m.doc_viewer_type_office() : kind === 'markdown' ? m.doc_viewer_type_markdown() : m.doc_viewer_type_other();
 }
 function mapDocument(record: KbInputRecord) {
  const title = record.title?.trim();
  const filename = (record.file_name || '').split(/[\\/]/).pop();
  const status = [...(record.status ?? [])].reverse().find(item => item != null);
  return { id: record.id, title: title && title !== filename && title !== record.file_name ? title : m.kb_input_record_browser_record({ id: record.id }), meta: [record.doc_no?.trim() || '—', record.parser_name?.trim() || '—'], status: status?.proc_status || status?.['proc-status'] || status?.status || 'pending', description: (record.create_time || '').replace('T', ' ').slice(0, 19) };
 }
 async function loadUserOptions() {
  try {
   const result = await listManagedUsers();
   userOptions = buildUserSelectOptions(result.users.map((user) => ({
    id: user.id,
    name: [user.first_name, user.last_name].map((part) => part?.trim()).filter(Boolean).join(' ') || user.name,
    email: user.email
   }))).sort((a, b) => a.label.localeCompare(b.label));
  } catch {
   userOptions = [];
  }
 }
 async function saveDocumentMetadataRow(row: MetadataRow, draft: string, editor: MetadataEditor) {
  if (!selected) return;
  const payload = buildKbInputUpdatePayloadForMetadataEdit(selected, row, draft, editor);
  const updated = await updateKbInput(selected.id, payload);
  selected = updated.record;
 }
 async function selectDocument(record: KbInputRecord) {
  const version = ++requestVersion;
  selected = record; selectedIndex = 0; docPage = 1; collections = {}; failed = []; markdown = ''; loading = true;
  const entries = await Promise.all(nodes.map(async (node) => {
   if (node.id === 'metadata') return [node.id, [record as unknown as Artifact], false] as const;
   if (node.id === 'markdown') {
    try {
    const originalMarkdown = (record.type || '').toLowerCase() === 'markdown' || /\.md$/i.test(record.file_name || '');
    const response = await fetch(originalMarkdown ? `/api/v1/kb/inputs/${record.id}/file` : `/api/v1/kb/inputs/${record.id}/markdown?optional=1`);
    if (response.status === 204 || response.status === 404) return [node.id, [], false] as const;
    if (!response.ok) return [node.id, [], true] as const;
    const text = await response.text();
    if (version === requestVersion) markdown = text;
    return [node.id, [{title: record.title || record.file_name || record.name || String(record.id)}], false] as const;
    } catch { return [node.id, [], true] as const; }
   }
   if (!node.endpoint) return [node.id, [], true] as const;
   try {
    const query = new URLSearchParams({[node.parameter || 'input_record_id']: String(record.id)});
    const response = await fetch(`/api/v1/kb/${node.endpoint}?${query}`);
    if (!response.ok) throw new Error(String(response.status));
    return [node.id, normalizeArtifacts(await response.json()), false] as const;
   } catch { return [node.id, [], true] as const; }
  }));
  if (version !== requestVersion) return;
  collections = Object.fromEntries(entries.map(([id, rows]) => [id, rows]));
  failed = entries.filter(([, , error]) => error).map(([id]) => id);
  loading = false;
 }
 onMount(() => { void loadUserOptions(); });

 $effect(() => {
  const unregister = registerAppControls(
   'doc_viewer',
   [
    {
     app: 'doc_viewer',
     name: 'open_record',
     description: 'Load and open a kb.inputs document record by its numeric record ID.',
     inputSchema: {
      type: 'object',
      properties: {
       record_id: { type: 'number', description: 'Numeric kb.inputs record ID' }
      },
      required: ['record_id']
     },
     safety: 'read_only',
     execute: async (args) => {
      const id = Number(args.record_id);
      if (!Number.isInteger(id) || id <= 0) {
       return { ok: false, message: 'record_id must be a positive integer (MID-20261217-97)' };
      }
      try {
       const res = await getKbInput(id);
       await selectDocument(res.record);
       const label = res.record.title || res.record.file_name || res.record.name || `#${res.record.id}`;
       return { ok: true, message: `Opened record #${res.record.id} (${label}) (MID-20261217-04)` };
      } catch (err) {
       const detail = err instanceof Error ? err.message : String(err);
       return { ok: false, message: `Failed to open record #${id}: ${detail} (MID-20261217-07)` };
      }
     }
    },
    {
     app: 'doc_viewer',
     name: 'select_section',
     description: 'Switch the active artifact section in Document Viewer.',
     inputSchema: {
      type: 'object',
      properties: {
       section: {
        type: 'string',
        enum: [
         'metadata', 'structure', 'markdown', 'chunks', 'summaries',
         'projections', 'topics', 'metrics', 'extracted-summaries',
         'references', 'products', 'scenes', 'provisions', 'inventory',
         'objects', 'formulas', 'tables', 'quotations', 'case-studies',
         'workflow', 'product-parts'
        ]
       }
      },
      required: ['section']
     },
     safety: 'read_only',
     execute: (args) => {
      const section = typeof args.section === 'string' ? args.section.trim() : '';
      const target = nodes.find((n) => n.id === section);
      if (!target) {
       return { ok: false, message: `Unknown Document Viewer section "${section}" (MID-20261217-37)` };
      }
      selectNode(target.id);
      return { ok: true, message: `Switched Document Viewer section to ${target.id} (MID-20261217-40)` };
     }
    },
    {
     app: 'doc_viewer',
     name: 'select_artifact',
     description: 'Select an artifact item by zero-based index within the active section.',
     inputSchema: {
      type: 'object',
      properties: {
       index: { type: 'number', description: 'Zero-based artifact index' }
      },
      required: ['index']
     },
     safety: 'read_only',
     execute: (args) => {
      const index = Number(args.index);
      if (!Number.isInteger(index) || index < 0 || index >= items.length) {
       return {
        ok: false,
        message: `Artifact index ${args.index} is out of range (0..${Math.max(0, items.length - 1)}) (MID-20261217-58)`
       };
      }
      if (active === 'structure' && structureLines[index]) {
       selectLine(structureLines[index]);
      } else {
       selectedIndex = index;
      }
      return { ok: true, message: `Selected artifact #${index} in ${active} (MID-20261217-67)` };
     }
    },
    {
     app: 'doc_viewer',
     name: 'set_non_empty_only',
     description: 'Toggle showing only non-empty artifact sections or all sections.',
     inputSchema: {
      type: 'object',
      properties: {
       non_empty_only: { type: 'boolean' }
      },
      required: ['non_empty_only']
     },
     safety: 'read_only',
     execute: (args) => {
      if (typeof args.non_empty_only !== 'boolean') {
       return { ok: false, message: 'non_empty_only must be a boolean (MID-20261217-82)' };
      }
      showNonEmpty = args.non_empty_only;
      return {
       ok: true,
       message: `${showNonEmpty ? 'Showing only non-empty sections' : 'Showing all sections'} (MID-20261217-86)`
      };
     }
    }
   ],
   () => ({
    selectedRecordId: selected?.id ?? null,
    selectedTitle: selected?.title ?? selected?.file_name ?? selected?.name ?? null,
    activeSection: active,
    selectedIndex,
    itemCount: items.length,
    showNonEmpty,
    loading
   })
  );
  return unregister;
 });
 function selectNode(id: string) { active = id; selectedIndex = 0; }
 function selectLine(item: { line: DocStructureLine; uiKey?: string }) {
  const index = structureLines.findIndex((view) => view.uiKey === item.uiKey);
  selectedIndex = index < 0 ? 0 : index;
  if (item.line.page_number > 0) docPage = item.line.page_number;
  highlightVersion++;
 }
 function renderLineHighlight(page: number, viewport: PdfPageViewport, overlay: HTMLDivElement) {
  const line = active === 'structure' ? structureLines[selectedIndex]?.line ?? null : null;
  const rect = lineHighlightRect(line, page, viewport);
  if (!rect) return;
  drawLineHighlights(overlay, [{ line: null, rect: { left: rect.left, top: rect.top, right: rect.left + rect.width, bottom: rect.top + rect.height } }]);
 }
 function startResize(event: PointerEvent, target: 'record' | 'panes', index?: number) { event.preventDefault(); resizeState = { pointerId: event.pointerId, startX: event.clientX, widths: target === 'record' ? [recordWidth] : [...paneWidths], target, index }; }
 function moveResize(event: PointerEvent) {
  if (!resizeState || resizeState.pointerId !== event.pointerId) return;
  const delta = event.clientX - resizeState.startX;
  if (resizeState.target === 'record') recordWidth = Math.max(220, Math.min(560, resizeState.widths[0] + delta));
  else {
   const container = panelsEl?.clientWidth ?? 1;
   const change = delta / container * 100;
   const next = [...resizeState.widths]; const i = resizeState.index ?? 0; const min = [14, 25, 15];
   const left = Math.max(min[i], Math.min(resizeState.widths[i] + resizeState.widths[i + 1] - min[i + 1], resizeState.widths[i] + change));
   next[i] = left; next[i + 1] = resizeState.widths[i] + resizeState.widths[i + 1] - left; paneWidths = next;
  }
 }
 function endResize(event: PointerEvent) { if (resizeState?.pointerId === event.pointerId) resizeState = null; }
 function resizeKey(event: KeyboardEvent, target: 'record' | 'panes', index?: number) {
  const direction = event.key === 'ArrowRight' ? 1 : event.key === 'ArrowLeft' ? -1 : 0; if (!direction) return;
  event.preventDefault();
  if (target === 'record') recordWidth = Math.max(220, Math.min(560, recordWidth + direction * 12));
  else { const next = [...paneWidths]; const i = index ?? 0; const pair = next[i] + next[i + 1]; next[i] = Math.max([14, 25][i], Math.min(pair - [25, 15][i], next[i] + direction * 1.5)); next[i + 1] = pair - next[i]; paneWidths = next; }
 }
</script>

<svelte:window onpointermove={moveResize} onpointerup={endResize} onpointercancel={endResize} />

<div class="document-workspace select-text" class:embedded>
 <aside class="documents" class:folded={recordListFolded} style:width={recordListFolded ? '42px' : `${recordWidth}px`}>
  {#if recordListFolded}
   <div class="browser-rail">
    <button type="button" class="fold-toggle" onclick={() => (recordListFolded = false)} title={m.metric_mgmt_unfold_record_list()} aria-label={m.metric_mgmt_unfold_record_list()}><PanelLeftOpenIcon size={16} /></button>
    <span class="rail-label">{m.metric_mgmt_record_2()}</span>
   </div>
  {:else}
   <button type="button" class="fold-toggle" onclick={() => (recordListFolded = true)} title={m.metric_mgmt_fold_record_list()} aria-label={m.metric_mgmt_fold_record_list()}><PanelLeftCloseIcon size={16} /></button>
  {/if}
  <KbInputRecordBrowser instanceKey="semos-doc-viewer" darkMode={theme.isDark} fitPanel renderMode="cards" {listParams} selectedRecordId={selected?.id ?? null} onSelect={selectDocument} mapRecord={mapDocument}>
  {#snippet cardSubtitle(record)}
   {@const kind = documentFileKind(record)}
   {@const Icon = fileIcons[kind]}
   <span class="card-file-type" title={fileKindName(kind)}><span>{m.kb_input_record_browser_type()}:</span> <Icon size={18} aria-label={fileKindName(kind)} /> <span class="type-name">{fileKindName(kind)}</span></span>
  {/snippet}
  </KbInputRecordBrowser>
 </aside>
 {#if !recordListFolded}
  <!-- svelte-ignore a11y_no_noninteractive_tabindex (The separator is keyboard focusable for resizing.) -->
  <!-- svelte-ignore a11y_no_noninteractive_element_interactions (The separator handles pointer and keyboard resizing.) -->
  <div class="record-splitter" role="separator" tabindex="0" aria-orientation="vertical" aria-label={m.doc_viewer_resize_record_list()} onpointerdown={(event) => startResize(event, 'record')} onkeydown={(event) => resizeKey(event, 'record')}></div>
 {/if}
 <main class="content">
  <section class="atlas" aria-label={m.doc_viewer_artifacts()}>
   <div class="atlas-nodes" class:filtered={showNonEmpty}>
   <header class="masthead">
    <p>{m.doc_viewer_kicker()}</p>
    <h1>{m.doc_viewer_title()}</h1>
    <button class="node-filter" type="button" onclick={() => showNonEmpty = !showNonEmpty}>
     {#if showNonEmpty}
      {m.doc_viewer_show_all()}
     {:else}
      {m.doc_viewer_show_non_empty()}
     {/if}
    </button>
   </header>
    {#each visibleNodes as node (node.id)}
     {@const Icon = nodeIcons[node.id]}
     <button class:active={active === node.id} class:non-empty={(collections[node.id]?.length ?? 0) > 0} class:selected={active === node.id} aria-pressed={active === node.id} onclick={() => selectNode(node.id)}><span class="node-icon"><Icon size={22} aria-hidden="true" /></span><span class="node-label">{node.label}</span><strong>{loading ? '…' : failed.includes(node.id) ? '—' : (collections[node.id]?.length ?? 0)}</strong></button>
    {/each}
   </div>
  </section>
  <div bind:this={panelsEl} class="panels" class:markdown-panels={['markdown', 'chunks', 'metrics', 'references', 'provisions'].includes(active)} class:reference-panels={active === 'references'} style="--artifact-width:{paneWidths[0]}%;--viewer-width:{paneWidths[1]}%;--details-width:{paneWidths[2]}%">
   {#if active === 'markdown'}
    <div class="markdown-file-view"><MarkdownFilesView embedded record={selected} darkMode={theme.isDark} /></div>
   {:else if active === 'chunks'}
    <div class="markdown-file-view"><ChunkViewer embedded record={selected} darkMode={theme.isDark} onSelectChunk={(seqno) => { const index = items.findIndex((item) => Number(item.seqno) === seqno); selectedIndex = index < 0 ? 0 : index; }} /></div>
   {:else if active === 'metrics'}
    <div class="markdown-file-view"><MetricViewer embedded record={selected} darkMode={theme.isDark} onSelectMetric={(id) => { const index = items.findIndex((item) => Number(item.id) === id); selectedIndex = index < 0 ? 0 : index; }} /></div>
   {:else if active === 'references'}
    <div class="markdown-file-view"><ReferencesViewer embedded inputRecord={selected} darkMode={theme.isDark} onSelectReference={(id) => { const index = items.findIndex((item) => Number(item.id) === id); selectedIndex = index < 0 ? 0 : index; }} /></div>
   {:else if active === 'provisions'}
    <div class="markdown-file-view"><ProvisionsViewer embedded record={selected} darkMode={theme.isDark} onSelectProvision={(id) => { const index = items.findIndex((item) => Number(item.id) === id); selectedIndex = index < 0 ? 0 : index; }} /></div>
   {:else}
   <section class="panel" class:line-panel={active === 'structure'}>
    {#if active === 'metadata'}
     {#if loading}<p>{m.doc_viewer_loading()}</p>{:else if selected}
      <DocumentMetadataPanel record={selected} darkMode={theme.isDark} userOptions={userOptions} canEdit onSave={saveDocumentMetadataRow} />
     {:else}<p>{m.doc_viewer_select_artifact()}</p>{/if}
    {:else if active === 'structure'}
     {#if loading}<p>{m.doc_viewer_loading()}</p>{:else if failed.includes(active)}<p role="alert">{m.doc_viewer_load_error()}</p>{:else}
      <LineFileViewer
       lines={structureLines}
       totalCount={items.length}
       searchBaseCount={items.length}
       selectedLineKey={structureLines[selectedIndex]?.lineKey ?? null}
       filterOptions={DOC_STRUCTURE_FILTER_OPTIONS}
       onSelect={selectLine}
       emptyTitle={m.doc_viewer_empty()}
       emptyText={m.doc_viewer_empty()}
       darkMode={theme.isDark}
      />
     {/if}
    {:else}
     <h2>{m.doc_viewer_artifact_list()}</h2>
     {#if loading}<p>{m.doc_viewer_loading()}</p>{:else if failed.includes(active)}<p role="alert">{m.doc_viewer_load_error()}</p>{:else if !items.length}<p>{m.doc_viewer_empty()}</p>{:else}
      <ol>{#each items as item, i}<li><button class:chosen={selectedIndex === i} onclick={() => selectedIndex = i}>{artifactLabel(item, i)}</button></li>{/each}</ol>
     {/if}
    {/if}
   </section>
     <!-- svelte-ignore a11y_no_noninteractive_tabindex (The separator is keyboard focusable for resizing.) -->
     <!-- svelte-ignore a11y_no_noninteractive_element_interactions (The separator handles pointer and keyboard resizing.) -->
    <div class="pane-splitter" role="separator" tabindex="0" aria-orientation="vertical" aria-label={m.doc_viewer_resize_artifact_list()} onpointerdown={(event) => startResize(event, 'panes', 0)} onkeydown={(event) => resizeKey(event, 'panes', 0)}></div>
   <section class="panel viewer"><h2>{m.doc_viewer_document()}</h2>
    {#if selected && artifact}
     {#if active === 'markdown' || isMarkdown}<div class="markdown"><MarkdownViewer source={markdown} allowHtmlTables math /></div>
     {:else if isImage}<ImageViewer src={fileUrl} alt={selected.title || selected.file_name || ''} orientationSrc={`/api/v1/kb/inputs/${selected.id}/orientation`} />
     {:else if isPdf || isOffice}<PdfViewWindow inputId={selected.id} fileUrl={previewUrl} bind:page={docPage} highlightVersion={`${active}:${selectedIndex}:${highlightVersion}`} renderHighlights={renderLineHighlight} showSidebar={false} darkMode={theme.isDark} />
     {:else}<p>{m.doc_viewer_unsupported()}</p><a href={fileUrl} target="_blank" rel="noopener noreferrer">{m.doc_viewer_open_file()}</a>{/if}
    {:else}<p>{m.doc_viewer_select_artifact()}</p>{/if}
   </section>
   {/if}
   {#if active !== 'references'}
     <!-- svelte-ignore a11y_no_noninteractive_tabindex (The separator is keyboard focusable for resizing.) -->
     <!-- svelte-ignore a11y_no_noninteractive_element_interactions (The separator handles pointer and keyboard resizing.) -->
    <div class="pane-splitter" role="separator" tabindex="0" aria-orientation="vertical" aria-label={m.doc_viewer_resize_details()} onpointerdown={(event) => startResize(event, 'panes', 1)} onkeydown={(event) => resizeKey(event, 'panes', 1)}></div>
   <section class="panel details"><h2>{m.doc_viewer_details()}</h2>{#if artifact}<dl>{#each Object.entries(artifact) as [key, value]}<div><dt>{key}</dt><dd>{typeof value === 'object' ? JSON.stringify(value, null, 2) : String(value ?? '—')}</dd></div>{/each}</dl>{:else}<p>{m.doc_viewer_select_artifact()}</p>{/if}</section>
   {/if}
  </div>
 </main>
</div>
<style>
 .document-workspace.embedded{height:100%;min-height:0;overflow:hidden}.document-workspace.embedded .documents{height:100%;position:relative}.document-workspace.embedded .content{height:100%;overflow:auto;padding:20px 24px}
 .panels.markdown-panels{grid-template-columns:minmax(470px,1fr) 6px minmax(200px,var(--details-width))}.panels.reference-panels{grid-template-columns:minmax(0,1fr)}.markdown-file-view{min-width:0;min-height:0;overflow:hidden;border:1px solid #343840;border-radius:8px}@media(max-width:1000px){.panels.markdown-panels{grid-template-columns:1fr}.markdown-file-view{height:600px}}
 .card-file-type{display:inline-flex;align-items:center;gap:5px;margin-top:4px;text-decoration:underline;text-underline-offset:3px}.type-name{font-size:.8em}.masthead .node-filter{width:auto;min-height:0;margin:16px auto 0;padding:8px 14px;border-color:#deddd5;border-radius:6px;background:transparent;color:#68717d;font-size:13px}.masthead .node-filter:hover{border-color:#80b9bd}.atlas-nodes.filtered{display:flex;flex-wrap:wrap;justify-content:center}.atlas-nodes.filtered .masthead{flex:0 0 100%;width:100%;box-sizing:border-box}.atlas-nodes.filtered>button{flex:0 0 190px}
 .document-workspace{display:flex;min-height:calc(100vh - 90px);background:#faf9f5;color:#242631}.documents{flex:none;border-right:1px solid #e2ded3;height:calc(100vh - 90px);position:sticky;top:0;z-index:1;overflow:auto}.documents :global(.browser-shell > .panel){border-radius:0}.documents.folded{overflow:hidden}.documents.folded :global(.browser-shell){display:none}.fold-toggle{all:unset;position:absolute;top:10px;right:12px;z-index:6;display:inline-flex;align-items:center;justify-content:center;width:26px;height:26px;border:1px solid #deddd5;border-radius:4px;background:#fff;color:#68717d;cursor:pointer}.fold-toggle:hover,.fold-toggle:focus-visible{border-color:#168598;color:#168598}.browser-rail{position:relative;display:flex;flex-direction:column;align-items:center;height:100%;padding-top:10px;background:#fff}.browser-rail .fold-toggle{position:static}.browser-rail .rail-label{position:absolute;top:52px;left:50%;transform:translateX(-50%) rotate(-90deg);transform-origin:center;color:#87909d;font-size:10px;font-weight:700;letter-spacing:.16em;text-transform:uppercase;white-space:nowrap}.record-splitter{width:8px;flex:none;padding:0;border:0;background:linear-gradient(90deg,transparent 3px,#d6d3ca 3px,#d6d3ca 4px,transparent 4px);cursor:col-resize;touch-action:none}.record-splitter:hover,.record-splitter:focus-visible,.pane-splitter:hover,.pane-splitter:focus-visible{background:#16859855;outline:none}.content{min-width:0;flex:1;padding:30px 36px}.masthead{text-align:center;margin-bottom:24px}.masthead p{font-size:10px;letter-spacing:.2em;text-transform:uppercase;color:#87909d}.masthead h1{font:42px Georgia,serif;margin:6px}.atlas{max-width:100%;margin:0 auto 32px;padding:3px 3px 10px;container-type:inline-size}.atlas-nodes{display:grid;grid-template-columns:repeat(7,190px);grid-auto-rows:minmax(82px,auto);gap:10px;justify-content:center}.atlas-nodes .masthead{grid-column:2 / 7;grid-row:2 / 4;align-self:center;margin:0;padding:30px 24px;overflow-wrap:anywhere}.atlas-nodes button{width:190px}@container (max-width: 1389px){.atlas-nodes{grid-template-columns:repeat(5,190px)}.atlas-nodes .masthead{grid-column:2 / 5;grid-row:2 / 4}}@container (max-width: 989px){.atlas-nodes{grid-template-columns:repeat(auto-fit,190px);justify-content:center}.atlas-nodes .masthead{grid-column:1 / -1;grid-row:auto;padding:8px 0 20px}}.atlas-nodes button{min-height:82px;text-align:left;border:1px solid #deddd5;border-radius:10px;background:white;padding:12px;color:#343a48;display:flex;align-items:center;gap:10px;cursor:pointer}.node-icon{display:grid;place-items:center;flex:none;width:36px;height:36px;border-radius:9px;background:#e7f3f3;color:#168598}.node-label{flex:1;min-width:0;line-height:1.25}.atlas-nodes button strong{align-self:flex-start;color:#168598;font-variant-numeric:tabular-nums}.atlas-nodes button:hover{border-color:#80b9bd}.atlas-nodes button:focus-visible{outline:2px solid #168598;outline-offset:2px}.atlas-nodes button.non-empty{background:#244b55;border-color:#287b89;color:#e1f5f6}.atlas-nodes button.non-empty .node-icon{background:#d9f0f2;color:#087b8b}.atlas-nodes button.non-empty strong{color:#63d4dc}.atlas-nodes button.selected{background:#244b9a;border-color:#6e9cff;color:#fff;box-shadow:0 0 0 2px #6e9cff55}.atlas-nodes button.selected .node-icon{background:#dce8ff;color:#2855a8}.atlas-nodes button.selected strong{color:#b9d0ff}.panels{display:grid;grid-template-columns:minmax(170px,var(--artifact-width)) 6px minmax(300px,var(--viewer-width)) 6px minmax(200px,var(--details-width));gap:6px;height:70vh;min-height:500px}.pane-splitter{width:6px;padding:0;border:0;background:linear-gradient(90deg,transparent 2px,#d6d3ca 2px,#d6d3ca 3px,transparent 3px);cursor:col-resize;touch-action:none}.panel{min-width:0;min-height:0;overflow:auto;background:white;border:1px solid #e1ded5;border-radius:8px;scrollbar-width:thin;scrollbar-color:#d6d3ca transparent}.panel::-webkit-scrollbar{width:10px}.panel::-webkit-scrollbar-thumb{background:#d6d3ca;border-radius:999px}.panel::-webkit-scrollbar-track{background:transparent}.panel.line-panel{display:flex;flex-direction:column;overflow:hidden}.panel h2{font-size:15px;font-weight:700;padding:15px;margin:0;border-bottom:1px solid #e1ded5}.panel p,.panel>a{display:block;padding:15px;color:#6b7280}.viewer{display:flex;flex-direction:column}.viewer h2{flex:none}.viewer :global(.pdf-view-window),.viewer :global(.viewer){flex:1;min-height:0}.markdown{overflow:auto;padding:20px}.details dl{padding:0 15px}.details dl div{padding:10px 0;border-bottom:1px solid #eee}.details dt{font-size:11px;color:#78818d;text-transform:uppercase}.details dd{margin:4px 0;white-space:pre-wrap;overflow-wrap:anywhere;font-size:13px}:global(.dark) .document-workspace{background:#101216;color:#f3f4f6}:global(.dark) .documents{border-color:#30343b}:global(.dark) .fold-toggle{border-color:#343840;background:#1a1d23;color:#a1a8b3}:global(.dark) .fold-toggle:hover,:global(.dark) .fold-toggle:focus-visible{border-color:#63d4dc;color:#63d4dc}:global(.dark) .browser-rail{background:#1a1d23}:global(.dark) .browser-rail .rail-label{color:#a1a8b3}:global(.dark) .atlas-nodes button,:global(.dark) .panel{background:#1a1d23;color:#e5e7eb;border-color:#343840}:global(.dark) .atlas-nodes button{color:#e5e7eb}:global(.dark) .atlas-nodes button.non-empty{background:#244b55;border-color:#287b89;color:#e1f5f6}:global(.dark) .atlas-nodes button.selected{background:#244b9a;border-color:#6e9cff;color:#fff}:global(.dark) .panel h2,:global(.dark) .details dl div{border-color:#343840}:global(.dark) .panel p,:global(.dark) .panel>a{color:#a1a8b3}:global(.dark) .panel{scrollbar-color:#343840 transparent}:global(.dark) .panel::-webkit-scrollbar-thumb{background:#343840}:global(.dark) .details dt{color:#a1a8b3}:global(.dark) .record-splitter,:global(.dark) .pane-splitter{filter:brightness(1.8)}@media(max-width:1000px){.document-workspace{display:block}.documents{position:relative;width:auto!important;height:350px}.documents.folded{height:44px}.browser-rail{flex-direction:row;padding:0 12px}.browser-rail .rail-label{position:static;transform:none;margin-left:10px}.record-splitter{display:none}.panels{grid-template-columns:1fr;height:auto}.pane-splitter{display:none}.panel{min-height:250px}.viewer{height:600px}}
</style>
