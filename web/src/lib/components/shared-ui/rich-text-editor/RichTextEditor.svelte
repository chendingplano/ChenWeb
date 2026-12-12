<script lang="ts">
	import { m } from '$lib/paraglide/messages.js';
	import { onDestroy, onMount } from 'svelte';
	import { Editor } from '@tiptap/core';
	import { redo, undo } from '@tiptap/pm/history';
	import BoldIcon from '@lucide/svelte/icons/bold';
	import ItalicIcon from '@lucide/svelte/icons/italic';
	import StrikethroughIcon from '@lucide/svelte/icons/strikethrough';
	import CodeIcon from '@lucide/svelte/icons/code';
	import Code2Icon from '@lucide/svelte/icons/code-2';
	import Heading1Icon from '@lucide/svelte/icons/heading-1';
	import Heading2Icon from '@lucide/svelte/icons/heading-2';
	import Heading3Icon from '@lucide/svelte/icons/heading-3';
	import ListIcon from '@lucide/svelte/icons/list';
	import ListOrderedIcon from '@lucide/svelte/icons/list-ordered';
	import IndentIncreaseIcon from '@lucide/svelte/icons/indent-increase';
	import QuoteIcon from '@lucide/svelte/icons/quote';
	import LinkIcon from '@lucide/svelte/icons/link';
	import ImageIcon from '@lucide/svelte/icons/image';
	import MinusIcon from '@lucide/svelte/icons/minus';
	import Undo2Icon from '@lucide/svelte/icons/undo-2';
	import Redo2Icon from '@lucide/svelte/icons/redo-2';
	import {
		createRichTextExtensions,
		indentRichTextSelection,
		normalizeLinkHref,
		isSafeImageSrc,
		plainTextToEditorHtml,
		serializeDocToPlainText,
		toggleRichTextList,
		type ImageUploadHandler
	} from './rich-text-schema';

	let {
		value = '',
		editable = true,
		darkMode = true,
		placeholder = '',
		minHeight = '320px',
		outputFormat = 'html',
		onChange,
		onUploadImage
	}: {
		value?: string;
		editable?: boolean;
		darkMode?: boolean;
		placeholder?: string;
		minHeight?: string;
		outputFormat?: 'html' | 'text';
		onChange?: (value: string) => void;
		onUploadImage?: ImageUploadHandler;
	} = $props();

	let editorEl: HTMLDivElement;
	let editor: Editor | undefined;

	export function getScrollElement(): HTMLDivElement | undefined {
		return editorEl;
	}
	let txVersion = $state(0);
	let lastEmitted = '';
	let linkPromptOpen = $state(false);
	let linkUrl = $state('');
	let imagePromptOpen = $state(false);
	let imageUrl = $state('');

	let surfaceBg = $derived(darkMode ? '#161B28' : '#F9FAFB');
	let toolbarBg = $derived(darkMode ? '#1F2333' : '#F3F4F6');
	let borderColor = $derived(darkMode ? '#2D3348' : '#E4E6EB');
	let activeBg = $derived(darkMode ? 'rgba(129,140,248,0.22)' : 'rgba(99,102,241,0.14)');
	let accent = $derived(darkMode ? '#818CF8' : '#6366F1');
	let textPrimary = $derived(darkMode ? '#E2E8F0' : '#111827');
	let textSecondary = $derived(darkMode ? '#94A3B8' : '#4B5563');
	let textMuted = $derived(darkMode ? '#64748B' : '#9CA3AF');
	let codeBg = $derived(darkMode ? '#111521' : '#ECEEF2');

	function normalizeIncoming(raw: string): string {
		if (outputFormat === 'text') {
			return plainTextToEditorHtml(raw ?? '');
		}
		const trimmed = (raw ?? '').trim();
		if (!trimmed) return '<p></p>';
		if (trimmed.startsWith('<')) return raw;
		return plainTextToEditorHtml(raw);
	}

	onMount(() => {
		const initial = normalizeIncoming(value);
		lastEmitted = value ?? '';
		editor = new Editor({
			element: editorEl,
			extensions: createRichTextExtensions({ onUploadImage }),
			editable,
			content: initial,
			parseOptions: outputFormat === 'text' ? { preserveWhitespace: 'full' } : undefined,
			editorProps: {
				handleClick: (_view, _pos, event) => {
					if (!editor?.isEditable || event.button !== 0 || window.getSelection()?.toString()) return false;
					const target = event.target instanceof Element ? event.target.closest('a[href]') : null;
					const href = target && normalizeLinkHref(target.getAttribute('href') ?? '');
					if (!href) return false;
					window.open(href, '_blank', 'noopener,noreferrer');
					return true;
				}
			},
			onUpdate: ({ editor: ed }) => {
				const next = ed.isEmpty
					? ''
					: outputFormat === 'text'
						? serializeDocToPlainText(ed.state.doc)
						: ed.getHTML();
				lastEmitted = next;
				onChange?.(next);
			},
			onTransaction: () => {
				txVersion += 1;
			}
		});
	});

	$effect(() => {
		if (!editor) return;
		if (editor.isEditable !== editable) {
			editor.setEditable(editable);
		}
	});

	$effect(() => {
		const incoming = value ?? '';
		const fmt = outputFormat;
		if (!editor || incoming === lastEmitted) return;
		lastEmitted = incoming;
		editor.commands.setContent(normalizeIncoming(incoming), {
			emitUpdate: false,
			parseOptions: fmt === 'text' ? { preserveWhitespace: 'full' } : undefined
		});
	});

	onDestroy(() => {
		editor?.destroy();
		editor = undefined;
	});

	function isActive(name: string, attrs?: Record<string, unknown>): boolean {
		void txVersion;
		return editor ? editor.isActive(name, attrs) : false;
	}

	function toggleHeading(level: 1 | 2 | 3) {
		if (!editor) return;
		if (editor.isActive('heading', { level })) {
			editor.chain().focus().setNode('paragraph').run();
		} else {
			editor.chain().focus().setNode('heading', { level }).run();
		}
	}

	function toggleBulletList() {
		if (!editor) return;
		toggleRichTextList(editor.view.state, editor.view.dispatch, 'bulletList');
		editor.view.focus();
	}

	function toggleOrderedList() {
		if (!editor) return;
		toggleRichTextList(editor.view.state, editor.view.dispatch, 'orderedList');
		editor.view.focus();
	}

	function runIndent() {
		if (!editor) return;
		indentRichTextSelection(editor.view.state, editor.view.dispatch, outputFormat);
		editor.view.focus();
	}

	function toggleBlockquote() {
		if (!editor) return;
		editor.chain().focus().toggleWrap('blockquote').run();
	}

	function toggleCodeBlock() {
		if (!editor) return;
		if (editor.isActive('codeBlock')) {
			editor.chain().focus().setNode('paragraph').run();
		} else {
			editor.chain().focus().setNode('codeBlock').run();
		}
	}

	function insertHorizontalRule() {
		if (!editor) return;
		editor.chain().focus().insertContent({ type: 'horizontalRule' }).run();
	}

	function runUndo() {
		if (!editor) return;
		undo(editor.view.state, editor.view.dispatch);
		editor.view.focus();
	}

	function runRedo() {
		if (!editor) return;
		redo(editor.view.state, editor.view.dispatch);
		editor.view.focus();
	}

	function openLinkPrompt() {
		if (!editor) return;
		if (editor.isActive('link')) {
			editor.chain().focus().unsetMark('link').run();
			return;
		}
		imagePromptOpen = false;
		linkUrl = '';
		linkPromptOpen = true;
	}

	function applyLink() {
		if (!editor) return;
		const href = normalizeLinkHref(linkUrl);
		if (href) {
			if (editor.state.selection.empty) {
				editor
					.chain()
					.focus()
					.insertContent({
						type: 'text',
						text: linkUrl.trim(),
						marks: [{ type: 'link', attrs: { href } }]
					})
					.run();
			} else {
				editor.chain().focus().setMark('link', { href }).run();
			}
		}
		linkPromptOpen = false;
		linkUrl = '';
	}

	function openImagePrompt() {
		if (!editor) return;
		linkPromptOpen = false;
		imageUrl = '';
		imagePromptOpen = true;
	}

	function applyImage() {
		if (!editor) return;
		const src = imageUrl.trim();
		if (src && isSafeImageSrc(src)) {
			const alt = src.startsWith('data:') ? 'image' : src;
			editor
				.chain()
				.focus()
				.insertContent([
					{ type: 'image', attrs: { src, alt } },
					{ type: 'paragraph' }
				])
				.run();
		}
		imagePromptOpen = false;
		imageUrl = '';
	}

	function handleEditorImageError(event: Event) {
		const target = event.target;
		if (target instanceof HTMLImageElement) {
			target.dataset.broken = 'true';
			target.title = m.rte_image_load_failed();
		}
	}
</script>

<div
	class="rte-root select-text flex flex-col overflow-hidden rounded-lg border"
	style="background:{editable ? surfaceBg : 'transparent'}; border-color:{editable ? borderColor : 'transparent'}; color:{textPrimary}; --rte-code-bg:{codeBg}; --rte-border:{borderColor}; --rte-accent:{accent}; --rte-muted:{textMuted};"
>
	{#if editable}
		<div
			class="flex flex-wrap items-center gap-0.5 border-b px-2 py-1.5"
			style="background:{toolbarBg}; border-color:{borderColor};"
			role="toolbar"
			aria-label={m.rte_toolbar()}
		>
			<button
				type="button"
				onclick={() => editor?.chain().focus().toggleMark('bold').run()}
				title={m.rte_bold()}
				aria-label={m.rte_bold()}
				class="rounded p-1.5 transition-colors"
				style="background:{isActive('bold') ? activeBg : 'transparent'}; color:{isActive('bold') ? accent : textSecondary};"
			>
				<BoldIcon class="h-3.5 w-3.5" />
			</button>
			<button
				type="button"
				onclick={() => editor?.chain().focus().toggleMark('italic').run()}
				title={m.rte_italic()}
				aria-label={m.rte_italic()}
				class="rounded p-1.5 transition-colors"
				style="background:{isActive('italic') ? activeBg : 'transparent'}; color:{isActive('italic') ? accent : textSecondary};"
			>
				<ItalicIcon class="h-3.5 w-3.5" />
			</button>
			<button
				type="button"
				onclick={() => editor?.chain().focus().toggleMark('strike').run()}
				title={m.rte_strike()}
				aria-label={m.rte_strike()}
				class="rounded p-1.5 transition-colors"
				style="background:{isActive('strike') ? activeBg : 'transparent'}; color:{isActive('strike') ? accent : textSecondary};"
			>
				<StrikethroughIcon class="h-3.5 w-3.5" />
			</button>
			<button
				type="button"
				onclick={() => editor?.chain().focus().toggleMark('code').run()}
				title={m.rte_inline_code()}
				aria-label={m.rte_inline_code()}
				class="rounded p-1.5 transition-colors"
				style="background:{isActive('code') ? activeBg : 'transparent'}; color:{isActive('code') ? accent : textSecondary};"
			>
				<CodeIcon class="h-3.5 w-3.5" />
			</button>

			<span class="mx-1 h-4 w-px" style="background:{borderColor};"></span>

			<button
				type="button"
				onclick={() => toggleHeading(1)}
				title={m.rte_h1()}
				aria-label={m.rte_h1()}
				class="rounded p-1.5 transition-colors"
				style="background:{isActive('heading', { level: 1 }) ? activeBg : 'transparent'}; color:{isActive('heading', { level: 1 }) ? accent : textSecondary};"
			>
				<Heading1Icon class="h-3.5 w-3.5" />
			</button>
			<button
				type="button"
				onclick={() => toggleHeading(2)}
				title={m.rte_h2()}
				aria-label={m.rte_h2()}
				class="rounded p-1.5 transition-colors"
				style="background:{isActive('heading', { level: 2 }) ? activeBg : 'transparent'}; color:{isActive('heading', { level: 2 }) ? accent : textSecondary};"
			>
				<Heading2Icon class="h-3.5 w-3.5" />
			</button>
			<button
				type="button"
				onclick={() => toggleHeading(3)}
				title={m.rte_h3()}
				aria-label={m.rte_h3()}
				class="rounded p-1.5 transition-colors"
				style="background:{isActive('heading', { level: 3 }) ? activeBg : 'transparent'}; color:{isActive('heading', { level: 3 }) ? accent : textSecondary};"
			>
				<Heading3Icon class="h-3.5 w-3.5" />
			</button>

			<span class="mx-1 h-4 w-px" style="background:{borderColor};"></span>

			<button
				type="button"
				onclick={toggleBulletList}
				title={m.rte_bullet_list()}
				aria-label={m.rte_bullet_list()}
				class="rounded p-1.5 transition-colors"
				style="background:{isActive('bulletList') ? activeBg : 'transparent'}; color:{isActive('bulletList') ? accent : textSecondary};"
			>
				<ListIcon class="h-3.5 w-3.5" />
			</button>
			<button
				type="button"
				onclick={toggleOrderedList}
				title={m.rte_ordered_list()}
				aria-label={m.rte_ordered_list()}
				class="rounded p-1.5 transition-colors"
				style="background:{isActive('orderedList') ? activeBg : 'transparent'}; color:{isActive('orderedList') ? accent : textSecondary};"
			>
				<ListOrderedIcon class="h-3.5 w-3.5" />
			</button>
			<button
				type="button"
				onclick={runIndent}
				title={m.rte_indent()}
				aria-label={m.rte_indent()}
				class="rounded p-1.5 transition-colors"
				style="color:{textSecondary};"
			>
				<IndentIncreaseIcon class="h-3.5 w-3.5" />
			</button>
			<button
				type="button"
				onclick={toggleBlockquote}
				title={m.rte_blockquote()}
				aria-label={m.rte_blockquote()}
				class="rounded p-1.5 transition-colors"
				style="background:{isActive('blockquote') ? activeBg : 'transparent'}; color:{isActive('blockquote') ? accent : textSecondary};"
			>
				<QuoteIcon class="h-3.5 w-3.5" />
			</button>
			<button
				type="button"
				onclick={toggleCodeBlock}
				title={m.rte_code_block()}
				aria-label={m.rte_code_block()}
				class="rounded p-1.5 transition-colors"
				style="background:{isActive('codeBlock') ? activeBg : 'transparent'}; color:{isActive('codeBlock') ? accent : textSecondary};"
			>
				<Code2Icon class="h-3.5 w-3.5" />
			</button>
			<button
				type="button"
				onclick={openLinkPrompt}
				title={m.rte_link()}
				aria-label={m.rte_link()}
				class="rounded p-1.5 transition-colors"
				style="background:{isActive('link') ? activeBg : 'transparent'}; color:{isActive('link') ? accent : textSecondary};"
			>
				<LinkIcon class="h-3.5 w-3.5" />
			</button>
			<button
				type="button"
				onclick={openImagePrompt}
				title={m.rte_image()}
				aria-label={m.rte_image()}
				class="rounded p-1.5 transition-colors"
				style="color:{textSecondary};"
			>
				<ImageIcon class="h-3.5 w-3.5" />
			</button>
			<button
				type="button"
				onclick={insertHorizontalRule}
				title={m.rte_hr()}
				aria-label={m.rte_hr()}
				class="rounded p-1.5 transition-colors"
				style="color:{textSecondary};"
			>
				<MinusIcon class="h-3.5 w-3.5" />
			</button>

			<span class="mx-1 h-4 w-px" style="background:{borderColor};"></span>

			<button
				type="button"
				onclick={runUndo}
				title={m.rte_undo()}
				aria-label={m.rte_undo()}
				class="rounded p-1.5 transition-colors"
				style="color:{textSecondary};"
			>
				<Undo2Icon class="h-3.5 w-3.5" />
			</button>
			<button
				type="button"
				onclick={runRedo}
				title={m.rte_redo()}
				aria-label={m.rte_redo()}
				class="rounded p-1.5 transition-colors"
				style="color:{textSecondary};"
			>
				<Redo2Icon class="h-3.5 w-3.5" />
			</button>
		</div>

		{#if linkPromptOpen}
			<div
				class="flex items-center gap-2 border-b px-3 py-1.5 text-xs"
				style="background:{toolbarBg}; border-color:{borderColor};"
			>
				<input
					type="url"
					bind:value={linkUrl}
					placeholder={m.rte_link_placeholder()}
					onkeydown={(e) => {
						if (e.key === 'Enter') {
							e.preventDefault();
							applyLink();
						} else if (e.key === 'Escape') {
							linkPromptOpen = false;
						}
					}}
					class="flex-1 rounded border px-2 py-1 text-xs outline-none"
					style="background:{surfaceBg}; border-color:{borderColor}; color:{textPrimary};"
				/>
				<button
					type="button"
					onclick={applyLink}
					class="rounded px-2.5 py-1 text-xs font-medium text-white"
					style="background:{accent};"
				>
					{m.rte_apply()}
				</button>
				<button
					type="button"
					onclick={() => (linkPromptOpen = false)}
					class="rounded border px-2 py-1 text-xs"
					style="border-color:{borderColor}; color:{textSecondary};"
				>
					{m.research_diary_cancel()}
				</button>
			</div>
		{/if}
		{#if imagePromptOpen}
			<div
				class="flex items-center gap-2 border-b px-3 py-1.5 text-xs"
				style="background:{toolbarBg}; border-color:{borderColor};"
			>
				<input
					type="text"
					bind:value={imageUrl}
					placeholder={m.rte_image_placeholder()}
					onkeydown={(e) => {
						if (e.key === 'Enter') {
							e.preventDefault();
							applyImage();
						} else if (e.key === 'Escape') {
							imagePromptOpen = false;
						}
					}}
					class="flex-1 rounded border px-2 py-1 text-xs outline-none"
					style="background:{surfaceBg}; border-color:{borderColor}; color:{textPrimary};"
				/>
				<button
					type="button"
					onclick={applyImage}
					class="rounded px-2.5 py-1 text-xs font-medium text-white"
					style="background:{accent};"
				>
					{m.rte_apply()}
				</button>
				<button
					type="button"
					onclick={() => (imagePromptOpen = false)}
					class="rounded border px-2 py-1 text-xs"
					style="border-color:{borderColor}; color:{textSecondary};"
				>
					{m.research_diary_cancel()}
				</button>
			</div>
		{/if}
	{/if}

	<div
		bind:this={editorEl}
		onerrorcapture={handleEditorImageError}
		class="rte-body"
		class:rte-editable={editable}
		class:rte-plain-text={outputFormat === 'text'}
		data-placeholder={placeholder}
		style={editable ? `min-height:${minHeight}; height:${minHeight};` : ''}
	></div>
</div>

<style>
	.rte-body :global(.ProseMirror) {
		outline: none;
		font-size: 0.875rem;
		line-height: 1.65;
	}
	.rte-editable {
		resize: vertical;
		overflow-y: auto;
	}
	.rte-editable :global(.ProseMirror) {
		padding: 0.75rem 0.875rem;
		min-height: 100%;
	}
	.rte-plain-text :global(.ProseMirror) {
		white-space: pre-wrap;
	}
	.rte-body :global(.ProseMirror p) {
		margin: 0.45rem 0;
	}
	.rte-body :global(.ProseMirror h1) {
		font-size: 1.35rem;
		font-weight: 700;
		margin: 0.9rem 0 0.45rem;
	}
	.rte-body :global(.ProseMirror h2) {
		font-size: 1.15rem;
		font-weight: 700;
		margin: 0.8rem 0 0.4rem;
	}
	.rte-body :global(.ProseMirror h3) {
		font-size: 1rem;
		font-weight: 600;
		margin: 0.65rem 0 0.35rem;
	}
	.rte-body :global(.ProseMirror ul) {
		list-style: disc;
		padding-left: 1.4rem;
		margin: 0.45rem 0;
	}
	.rte-body :global(.ProseMirror ol) {
		list-style: decimal;
		padding-left: 1.4rem;
		margin: 0.45rem 0;
	}
	.rte-body :global(.ProseMirror blockquote) {
		border-left: 3px solid var(--rte-accent);
		padding-left: 0.85rem;
		margin: 0.6rem 0;
		color: var(--rte-muted);
	}
	.rte-body :global(.ProseMirror code) {
		background: var(--rte-code-bg);
		padding: 0.1rem 0.3rem;
		border-radius: 0.25rem;
		font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
		font-size: 0.82em;
	}
	.rte-body :global(.ProseMirror pre) {
		background: var(--rte-code-bg);
		padding: 0.65rem 0.85rem;
		border-radius: 0.45rem;
		overflow-x: auto;
		margin: 0.6rem 0;
	}
	.rte-body :global(.ProseMirror pre code) {
		background: transparent;
		padding: 0;
	}
	.rte-body :global(.ProseMirror hr) {
		border: none;
		border-top: 1px solid var(--rte-border);
		margin: 0.9rem 0;
	}
	.rte-body :global(.ProseMirror a) {
		color: var(--rte-accent);
		text-decoration: underline;
		cursor: pointer;
	}
	.rte-body :global(.ProseMirror .rte-image-wrap) {
		position: relative;
		display: block;
		width: fit-content;
		max-width: 100%;
		margin: 0.5rem 0;
		border-radius: 0.375rem;
	}
	.rte-editable :global(.ProseMirror .rte-image-wrap) {
		cursor: grab;
	}
	.rte-editable :global(.ProseMirror .rte-image-wrap:active) {
		cursor: grabbing;
	}
	.rte-body :global(.ProseMirror .rte-image-wrap.ProseMirror-selectednode) {
		outline: 2px solid var(--rte-accent);
		outline-offset: 2px;
	}
	.rte-body :global(.ProseMirror .rte-image-del) {
		display: none;
	}
	.rte-body :global(.ProseMirror .rte-image-resize) {
		display: none;
	}
	.rte-editable :global(.ProseMirror .rte-image-wrap.ProseMirror-selectednode .rte-image-resize) {
		display: block;
		position: absolute;
		right: -6px;
		bottom: -6px;
		width: 14px;
		height: 14px;
		border: 2px solid white;
		border-radius: 3px;
		background: var(--rte-accent);
		cursor: nwse-resize;
		touch-action: none;
	}
	.rte-editable :global(.ProseMirror .rte-image-wrap:hover .rte-image-del),
	.rte-editable :global(.ProseMirror .rte-image-wrap.ProseMirror-selectednode .rte-image-del) {
		display: flex;
		align-items: center;
		justify-content: center;
		position: absolute;
		top: 6px;
		right: 6px;
		width: 22px;
		height: 22px;
		border-radius: 9999px;
		background: rgba(15, 23, 42, 0.8);
		color: #fff;
		font-size: 14px;
		line-height: 1;
		cursor: pointer;
		border: 1px solid rgba(255, 255, 255, 0.2);
	}
	.rte-editable :global(.ProseMirror .rte-image-wrap .rte-image-del:hover) {
		background: #dc2626;
	}
	.rte-body :global(.ProseMirror img) {
		display: block;
		max-width: 100%;
		height: auto;
		border-radius: 0.375rem;
	}
	.rte-body :global(.ProseMirror img[data-broken='true']) {
		padding: 0.5rem 2rem 0.5rem 0.75rem;
		border: 1px dashed var(--rte-border);
		color: var(--rte-muted);
		font-size: 0.75rem;
	}
</style>
