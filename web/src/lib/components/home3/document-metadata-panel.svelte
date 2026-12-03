<script lang="ts">
	import { m } from '$lib/paraglide/messages.js';
	import type { KbInputRecord } from '$lib/services/kbService';
	import EditableMetadataSection from './editable-metadata-section.svelte';
	import {
		buildKbInputDocMetadataRows,
		buildKbInputRecordMetadataRows
	} from './kb-input-metadata.js';

	type EditorKind = 'text' | 'textarea' | 'datetime' | 'array' | 'json' | 'user-select';
	type MetadataOption = { value: string; label: string };
	type MetadataRow = {
		label: string;
		key: string;
		value: string;
		rawValue: unknown;
		editable: boolean;
		editor?: EditorKind;
		editKey?: string;
		wide?: boolean;
		pathLike?: boolean;
		options?: MetadataOption[];
	};

	let {
		record = null,
		darkMode = true,
		userOptions = [],
		canEdit = false,
		onSave = null,
		errorText = '',
		showTitle = true,
		title = m.inputs_mgmt_document()
	}: {
		record?: KbInputRecord | null;
		darkMode?: boolean;
		userOptions?: MetadataOption[];
		canEdit?: boolean;
		onSave?: ((row: MetadataRow, draft: string, editor: EditorKind) => Promise<void>) | null;
		errorText?: string;
		showTitle?: boolean;
		title?: string;
	} = $props();

	let recordRows = $derived(buildKbInputRecordMetadataRows(record, userOptions));
	let docMetadataRows = $derived(buildKbInputDocMetadataRows(record));
	let colors = $derived(
		darkMode
			? {
				panel: '#161A22', panelAlt: '#1C212C', line: '#2A3140', lineSoft: '#1F2530',
				primary: '#EDE7D3', secondary: '#B5AE94', muted: '#7C7560', brass: '#D4A24C', crimson: '#C8553D'
			}
			: {
				panel: '#FBF8F0', panelAlt: '#F0EADB', line: '#D7CFB8', lineSoft: '#E5DEC8',
				primary: '#1A1410', secondary: '#5C5345', muted: '#8F8472', brass: '#B8801E', crimson: '#A23E26'
			}
	);
</script>

<div class="document-metadata" style="--panel-bg:{colors.panel};--panel-bg-alt:{colors.panelAlt};--ink-line:{colors.line};--ink-line-soft:{colors.lineSoft};--text-primary:{colors.primary};--text-secondary:{colors.secondary};--text-muted:{colors.muted};--brass:{colors.brass};--crimson:{colors.crimson};">
	{#if showTitle}<h2>{title}</h2>{/if}
	<EditableMetadataSection
		title={m.inputs_mgmt_record_fields()}
		rows={recordRows}
		emptyText={m.inputs_mgmt_no_record_loaded()}
		{canEdit}
		{onSave}
	/>
	{#if errorText}<div class="metadata-error">{errorText}</div>{/if}
	<EditableMetadataSection
		title={m.inputs_mgmt_doc_metadata()}
		rows={docMetadataRows}
		emptyText={m.inputs_mgmt_no_doc_metadata_available()}
		{canEdit}
		{onSave}
	/>
</div>

<style>
	.document-metadata {
		box-sizing: border-box;
		display: flex;
		flex-direction: column;
		gap: 10px;
		min-width: 0;
		min-height: 100%;
		padding: 12px;
		background: var(--panel-bg);
		color: var(--text-primary);
	}

	h2 {
		margin: 0;
		padding: 0 0 10px;
		border-bottom: 1px solid var(--ink-line);
		color: var(--brass);
		font: 20px Georgia, serif;
	}

	.metadata-error {
		font-size: 11px;
		color: var(--crimson);
	}
</style>
