import { Extension, Mark, Node, type Extensions } from '@tiptap/core';
import { baseKeymap } from '@tiptap/pm/commands';
import { dropCursor } from '@tiptap/pm/dropcursor';
import { history, redo, undo } from '@tiptap/pm/history';
import { keymap } from '@tiptap/pm/keymap';
import { liftListItem, sinkListItem, splitListItem, wrapInList } from '@tiptap/pm/schema-list';
import { DOMParser as PMDOMParser, type Node as PMNode, type NodeType, type Schema } from '@tiptap/pm/model';
import { Plugin, PluginKey, type EditorState, type Transaction } from '@tiptap/pm/state';
import { renderVisualBlocks } from './html-visual-blocks';
import { MAX_TEXT_FILE_BYTES, textFileKind, textFileToHtml } from './text-file-import';
import { m } from '../../../paraglide/messages.js';

const DocNode = Node.create({
	name: 'doc',
	topNode: true,
	content: 'block+'
});

const TextNode = Node.create({
	name: 'text',
	group: 'inline'
});

const ParagraphNode = Node.create({
	name: 'paragraph',
	group: 'block',
	content: 'inline*',
	parseHTML() {
		return [{ tag: 'p' }];
	},
	renderHTML({ HTMLAttributes }) {
		return ['p', HTMLAttributes, 0];
	}
});

const HeadingNode = Node.create({
	name: 'heading',
	group: 'block',
	content: 'inline*',
	defining: true,
	addAttributes() {
		return {
			level: {
				default: 2,
				rendered: false
			}
		};
	},
	parseHTML() {
		return [
			{ tag: 'h1', attrs: { level: 1 } },
			{ tag: 'h2', attrs: { level: 2 } },
			{ tag: 'h3', attrs: { level: 3 } }
		];
	},
	renderHTML({ node, HTMLAttributes }) {
		const level = [1, 2, 3].includes(Number(node.attrs.level)) ? Number(node.attrs.level) : 2;
		return [`h${level}`, HTMLAttributes, 0];
	}
});

const BlockquoteNode = Node.create({
	name: 'blockquote',
	group: 'block',
	content: 'block+',
	defining: true,
	parseHTML() {
		return [{ tag: 'blockquote' }];
	},
	renderHTML({ HTMLAttributes }) {
		return ['blockquote', HTMLAttributes, 0];
	}
});

const CodeBlockNode = Node.create({
	name: 'codeBlock',
	group: 'block',
	content: 'text*',
	marks: '',
	code: true,
	defining: true,
	parseHTML() {
		return [{ tag: 'pre', preserveWhitespace: 'full' }];
	},
	renderHTML({ HTMLAttributes }) {
		return ['pre', HTMLAttributes, ['code', 0]];
	}
});

const HorizontalRuleNode = Node.create({
	name: 'horizontalRule',
	group: 'block',
	parseHTML() {
		return [{ tag: 'hr' }];
	},
	renderHTML() {
		return ['hr'];
	}
});

const HardBreakNode = Node.create({
	name: 'hardBreak',
	group: 'inline',
	inline: true,
	selectable: false,
	parseHTML() {
		return [{ tag: 'br' }];
	},
	renderHTML() {
		return ['br'];
	},
	addKeyboardShortcuts() {
		return {
			'Shift-Enter': () => this.editor.commands.insertContent({ type: this.name })
		};
	}
});

const ImageNode = Node.create({
	name: 'image',
	group: 'block',
	atom: true,
	selectable: true,
	draggable: true,
	addAttributes() {
		return {
			src: { default: null },
			alt: { default: '' },
			width: { default: null }
		};
	},
	parseHTML() {
		return [
			{
				tag: 'img[src]',
				getAttrs: (el) => {
					const src = (el as HTMLElement).getAttribute('src') ?? '';
					if (!isSafeImageSrc(src)) return false;
					const alt = (el as HTMLElement).getAttribute('alt') ?? '';
					const rawWidth = (el as HTMLElement).getAttribute('width');
					const width = rawWidth && /^\d+$/.test(rawWidth) ? Number(rawWidth) : null;
					return { src, alt, width: width && width > 0 ? width : null };
				}
			}
		];
	},
	renderHTML({ HTMLAttributes }) {
		const src = typeof HTMLAttributes.src === 'string' && isSafeImageSrc(HTMLAttributes.src)
			? HTMLAttributes.src
			: '';
		const width = Number(HTMLAttributes.width);
		return ['img', { src, alt: HTMLAttributes.alt ?? '', ...(Number.isFinite(width) && width > 0 ? { width: Math.round(width) } : {}) }];
	},
	addNodeView() {
		return ({ node, editor, getPos }) => {
			const dom = document.createElement('div');
			dom.className = 'rte-image-wrap';
			dom.contentEditable = 'false';

			const img = document.createElement('img');
			const src = typeof node.attrs.src === 'string' && isSafeImageSrc(node.attrs.src)
				? node.attrs.src
				: '';
			img.src = src;
			img.alt = typeof node.attrs.alt === 'string' ? node.attrs.alt : '';
			if (node.attrs.width) img.style.width = `${node.attrs.width}px`;
			img.draggable = true;
			img.addEventListener('error', () => {
				img.dataset.broken = 'true';
			});
			dom.appendChild(img);

			const delBtn = document.createElement('button');
			delBtn.type = 'button';
			delBtn.className = 'rte-image-del';
			delBtn.textContent = '×';
			delBtn.setAttribute('aria-label', 'Delete image');
			delBtn.addEventListener('mousedown', (e) => {
				e.preventDefault();
				e.stopPropagation();
			});
			delBtn.addEventListener('click', (e) => {
				e.preventDefault();
				e.stopPropagation();
				if (!editor.isEditable) return;
				const pos = typeof getPos === 'function' ? getPos() : undefined;
				if (typeof pos === 'number') {
					editor
						.chain()
						.focus()
						.deleteRange({ from: pos, to: pos + node.nodeSize })
						.run();
				}
			});
			dom.appendChild(delBtn);

			const resize = document.createElement('button');
			resize.type = 'button';
			resize.className = 'rte-image-resize';
			resize.setAttribute('aria-label', m.rte_resize_image());
			resize.title = m.rte_resize_image();
			dom.appendChild(resize);
			const setWidth = (width: number) => {
				const pos = getPos();
				if (typeof pos !== 'number' || !editor.isEditable) return;
				const current = editor.state.doc.nodeAt(pos);
				if (current?.type.name !== 'image') return;
				const max = dom.parentElement?.clientWidth || width;
				editor.view.dispatch(editor.state.tr.setNodeMarkup(pos, undefined, {
					...current.attrs, width: Math.round(Math.max(32, Math.min(width, max)))
				}));
			};
			resize.addEventListener('pointerdown', (event) => {
				if (!editor.isEditable || event.button !== 0) return;
				event.preventDefault();
				event.stopPropagation();
				const startX = event.clientX;
				const startWidth = img.getBoundingClientRect().width;
				const previousWidth = img.style.width;
				const max = dom.parentElement?.clientWidth || startWidth;
				let width = startWidth;
				resize.setPointerCapture(event.pointerId);
				const move = (e: PointerEvent) => {
					width = Math.max(32, Math.min(max, startWidth + e.clientX - startX));
					img.style.width = `${width}px`;
				};
				const finish = (e: PointerEvent) => {
					resize.removeEventListener('pointermove', move);
					resize.removeEventListener('pointerup', finish);
					resize.removeEventListener('pointercancel', finish);
					if (e.type === 'pointercancel') img.style.width = previousWidth;
					else setWidth(width);
				};
				resize.addEventListener('pointermove', move);
				resize.addEventListener('pointerup', finish);
				resize.addEventListener('pointercancel', finish);
			});
			resize.addEventListener('keydown', (event) => {
				if (event.key !== 'ArrowLeft' && event.key !== 'ArrowRight') return;
				event.preventDefault();
				setWidth(img.getBoundingClientRect().width + (event.key === 'ArrowRight' ? 10 : -10));
			});

			return {
				dom,
				update(updatedNode) {
					if (updatedNode.type.name !== 'image') return false;
					const nextSrc =
						typeof updatedNode.attrs.src === 'string' && isSafeImageSrc(updatedNode.attrs.src)
							? updatedNode.attrs.src
							: '';
					if (img.src !== nextSrc) {
						delete img.dataset.broken;
						img.src = nextSrc;
					}
					img.alt = typeof updatedNode.attrs.alt === 'string' ? updatedNode.attrs.alt : '';
					img.style.width = updatedNode.attrs.width ? `${updatedNode.attrs.width}px` : '';
					return true;
				}
			};
		};
	}
});

const ListItemNode = Node.create({
	name: 'listItem',
	content: 'paragraph block*',
	defining: true,
	parseHTML() {
		return [{ tag: 'li' }];
	},
	renderHTML({ HTMLAttributes }) {
		return ['li', HTMLAttributes, 0];
	}
});

const BulletListNode = Node.create({
	name: 'bulletList',
	group: 'block',
	content: 'listItem+',
	parseHTML() {
		return [{ tag: 'ul' }];
	},
	renderHTML({ HTMLAttributes }) {
		return ['ul', HTMLAttributes, 0];
	}
});

const OrderedListNode = Node.create({
	name: 'orderedList',
	group: 'block',
	content: 'listItem+',
	parseHTML() {
		return [{ tag: 'ol' }];
	},
	renderHTML({ HTMLAttributes }) {
		return ['ol', HTMLAttributes, 0];
	}
});

const BoldMark = Mark.create({
	name: 'bold',
	parseHTML() {
		return [
			{ tag: 'strong' },
			{ tag: 'b' },
			{ style: 'font-weight', getAttrs: (v) => /^(bold|[5-9]00)$/.test(String(v)) && null }
		];
	},
	renderHTML({ HTMLAttributes }) {
		return ['strong', HTMLAttributes, 0];
	},
	addKeyboardShortcuts() {
		return {
			'Mod-b': () => this.editor.commands.toggleMark(this.name)
		};
	}
});

const ItalicMark = Mark.create({
	name: 'italic',
	parseHTML() {
		return [{ tag: 'em' }, { tag: 'i' }, { style: 'font-style=italic' }];
	},
	renderHTML({ HTMLAttributes }) {
		return ['em', HTMLAttributes, 0];
	},
	addKeyboardShortcuts() {
		return {
			'Mod-i': () => this.editor.commands.toggleMark(this.name)
		};
	}
});

const StrikeMark = Mark.create({
	name: 'strike',
	parseHTML() {
		return [{ tag: 's' }, { tag: 'del' }, { tag: 'strike' }];
	},
	renderHTML({ HTMLAttributes }) {
		return ['s', HTMLAttributes, 0];
	}
});

const CodeMark = Mark.create({
	name: 'code',
	excludes: '_',
	code: true,
	parseHTML() {
		return [{ tag: 'code' }];
	},
	renderHTML({ HTMLAttributes }) {
		return ['code', HTMLAttributes, 0];
	},
	addKeyboardShortcuts() {
		return {
			'Mod-e': () => this.editor.commands.toggleMark(this.name)
		};
	}
});

export function isSafeHref(href: string): boolean {
	const trimmed = href.trim();
	if (!trimmed) return false;
	if (trimmed.startsWith('#')) return true;
	try {
		const url = new URL(trimmed, 'https://example.invalid');
		return url.protocol === 'http:' || url.protocol === 'https:' || url.protocol === 'mailto:';
	} catch {
		return false;
	}
}

export function normalizeLinkHref(href: string): string | null {
	const trimmed = href.trim();
	const normalized = /^[\w-]+(?:\.[\w-]+)+(?:[/?#:]|$)/i.test(trimmed)
		? `https://${trimmed}`
		: trimmed;
	return isSafeHref(normalized) ? normalized : null;
}

const SAFE_DATA_IMAGE_RE = /^data:image\/(png|jpe?g|gif|webp|avif);base64,[A-Za-z0-9+/=]+$/i;

export function isSafeImageSrc(src: string): boolean {
	const trimmed = src.trim();
	if (!trimmed) return false;
	if (SAFE_DATA_IMAGE_RE.test(trimmed)) return true;
	if (trimmed.startsWith('/api/') && !trimmed.startsWith('//') && !trimmed.includes('..')) return true;
	try {
		const url = new URL(trimmed);
		return url.protocol === 'http:' || url.protocol === 'https:';
	} catch {
		return false;
	}
}

const LinkMark = Mark.create({
	name: 'link',
	inclusive: false,
	addAttributes() {
		return {
			href: { default: null }
		};
	},
	parseHTML() {
		return [
			{
				tag: 'a[href]',
				getAttrs: (el) => {
					const href = (el as HTMLElement).getAttribute('href') ?? '';
					const normalized = normalizeLinkHref(href);
					return normalized ? { href: normalized } : false;
				}
			}
		];
	},
	renderHTML({ HTMLAttributes }) {
		const href = typeof HTMLAttributes.href === 'string'
			? normalizeLinkHref(HTMLAttributes.href) ?? '#'
			: '#';
		return ['a', { href, target: '_blank', rel: 'noopener noreferrer' }, 0];
	}
});

function isDroppableImage(file: File): boolean {
	return /^image\/(png|jpe?g|gif|webp|avif)$/i.test(file.type);
}

function readAs(file: File, as: 'dataUrl' | 'text'): Promise<string | null> {
	return new Promise((resolve) => {
		const reader = new FileReader();
		reader.onload = () => resolve(typeof reader.result === 'string' ? reader.result : null);
		reader.onerror = () => resolve(null);
		reader.onabort = () => resolve(null);
		if (as === 'text') reader.readAsText(file);
		else reader.readAsDataURL(file);
	});
}

export type ImageUploadHandler = (file: File) => Promise<string | null>;

/** Read one dropped or pasted file into editor nodes, or null when it cannot be read or parsed. */
async function readDroppedFile(
	file: File,
	schema: Schema,
	onUploadImage?: ImageUploadHandler
): Promise<{ content: PMNode[] } | null> {
	if (isDroppableImage(file)) {
		const src = onUploadImage ? await onUploadImage(file) : await readAs(file, 'dataUrl');
		return src && isSafeImageSrc(src) ? { content: [schema.nodes.image.create({ src, alt: file.name })] } : null;
	}
	const kind = textFileKind(file);
	const text = kind ? await readAs(file, 'text') : null;
	if (!kind || text === null) return null;
	const html = textFileToHtml(kind, text);
	const prepared = kind === 'text' ? html : await renderVisualBlocks(html).catch(() => html);
	const body = new window.DOMParser().parseFromString(prepared, 'text/html').body;
	const slice = PMDOMParser.fromSchema(schema).parseSlice(body, { preserveWhitespace: kind === 'text' ? 'full' : false });
	const content: PMNode[] = [];
	slice.content.forEach((node) => content.push(node));
	return content.length ? { content } : null;
}

const RichTextKeymap = Extension.create<{ onUploadImage?: ImageUploadHandler }>({
	name: 'richTextKeymap',
	addOptions() {
		return {
			onUploadImage: undefined
		};
	},
	addProseMirrorPlugins() {
		const listItemType = this.editor.schema.nodes.listItem;
		const onUploadImage = this.options?.onUploadImage;
		const imageDrops = new PluginKey<Map<object, number>>('imageDrops');
		return [
			new Plugin({
				key: imageDrops,
				state: {
					init: () => new Map(),
					apply(tr, pending: Map<object, number>) {
						const next = new Map<object, number>();
						for (const [id, pos] of pending) next.set(id, tr.mapping.map(pos));
						const action = tr.getMeta(imageDrops);
						if (action?.add) next.set(action.add, action.pos);
						if (action?.remove) next.delete(action.remove);
						return next;
					}
				},
				props: {
					handleDrop(view, event, _slice, moved) {
						if (moved || !view.editable) return false;
						const files = Array.from(event.dataTransfer?.files ?? []).filter(
							(file) => isDroppableImage(file) || (textFileKind(file) !== null && file.size <= MAX_TEXT_FILE_BYTES)
						);
						if (!files.length) return false;
						const drop = view.posAtCoords({ left: event.clientX, top: event.clientY });
						if (!drop) return false;
						event.preventDefault();
						const id = {};
						view.dispatch(view.state.tr.setMeta(imageDrops, { add: id, pos: drop.pos }));
						const schema = view.state.schema;
						Promise.all(files.map((file) => readDroppedFile(file, schema, onUploadImage))).then((parts) => {
							if (view.isDestroyed) return;
							const pos = imageDrops.getState(view.state)?.get(id);
							if (pos === undefined) return;
							let tr = view.state.tr.setMeta(imageDrops, { remove: id });
							const content = parts.filter((part) => part !== null).flatMap((part) => part.content);
							for (const node of content.reverse()) tr = tr.replaceRangeWith(pos, pos, node);
							view.dispatch(tr);
						});
						return true;
					},
					handlePaste(view, event) {
						if (!view.editable || !onUploadImage) return false;
						const files = Array.from(event.clipboardData?.files ?? []).filter(isDroppableImage);
						if (!files.length) return false;
						event.preventDefault();
						const id = {};
						view.dispatch(view.state.tr.setMeta(imageDrops, { add: id, pos: view.state.selection.from }));
						const schema = view.state.schema;
						Promise.all(files.map((file) => readDroppedFile(file, schema, onUploadImage))).then((parts) => {
							if (view.isDestroyed) return;
							const pos = imageDrops.getState(view.state)?.get(id);
							if (pos === undefined) return;
							let tr = view.state.tr.setMeta(imageDrops, { remove: id });
							const content = parts.filter((part) => part !== null).flatMap((part) => part.content);
							for (const node of content.reverse()) tr = tr.replaceRangeWith(pos, pos, node);
							view.dispatch(tr);
						});
						return true;
					}
				}
			}),
			history(),
			dropCursor({ color: '#818CF8', width: 2 }),
			keymap({
				'Mod-z': undo,
				'Mod-Shift-z': redo,
				'Mod-y': redo,
				...(listItemType
					? {
							Enter: splitListItem(listItemType),
							Tab: sinkListItem(listItemType),
							'Shift-Tab': liftListItem(listItemType)
						}
					: {})
			}),
			keymap(baseKeymap)
		];
	}
});

const MAX_INDENT = 10;
const INDENT_STEP_REM = 1.5;
const INDENTABLE_BLOCK_TYPES = new Set(['paragraph', 'heading', 'codeBlock', 'bulletList', 'orderedList']);

function clampIndent(value: unknown): number {
	const num = typeof value === 'number' ? value : Number(value);
	if (!Number.isFinite(num) || num <= 0) return 0;
	return Math.min(MAX_INDENT, Math.round(num));
}

const IndentExtension = Extension.create({
	name: 'indent',
	addGlobalAttributes() {
		return [
			{
				types: Array.from(INDENTABLE_BLOCK_TYPES),
				attributes: {
					indent: {
						default: 0,
						parseHTML: (element: HTMLElement) => {
							const dataIndent = element.getAttribute('data-indent');
							if (dataIndent !== null) return clampIndent(dataIndent);
							const marginLeft = element.style?.marginLeft ?? '';
							const remMatch = /^([\d.]+)rem$/i.exec(marginLeft.trim());
							if (remMatch) return clampIndent(Number(remMatch[1]) / INDENT_STEP_REM);
							return 0;
						},
						renderHTML: (attributes: Record<string, unknown>) => {
							const indent = clampIndent(attributes.indent);
							if (indent <= 0) return {};
							return {
								'data-indent': String(indent),
								style: `margin-left: ${indent * INDENT_STEP_REM}rem`
							};
						}
					}
				}
			}
		];
	}
});

/** Indents the block(s) at the cursor or selection, or sinks list items when inside a list. */
export function indentRichTextSelection(
	state: EditorState,
	dispatch?: (tr: Transaction) => void,
	outputFormat: 'html' | 'text' = 'html'
): boolean {
	if (outputFormat === 'text') {
		return indentPlainTextLines(state, dispatch);
	}
	const { selection, schema } = state;
	const listItemType = schema.nodes.listItem;
	if (listItemType && selection.$from.sameParent(selection.$to)) {
		let inListItem = false;
		for (let d = selection.$from.depth; d > 0; d -= 1) {
			if (selection.$from.node(d).type === listItemType) {
				inListItem = true;
				break;
			}
		}
		if (inListItem && sinkListItem(listItemType)(state, dispatch)) {
			return true;
		}
	}

	const tr = state.tr;
	state.doc.nodesBetween(selection.from, selection.to, (node, pos) => {
		if (!INDENTABLE_BLOCK_TYPES.has(node.type.name)) return true;
		const current = clampIndent(node.attrs.indent);
		const next = Math.min(MAX_INDENT, current + 1);
		if (next !== current) {
			tr.setNodeMarkup(pos, undefined, { ...node.attrs, indent: next });
		}
		return node.type.name !== 'bulletList' && node.type.name !== 'orderedList';
	});
	if (!tr.docChanged) return false;
	dispatch?.(tr);
	return true;
}

function indentPlainTextLines(state: EditorState, dispatch?: (tr: Transaction) => void): boolean {
	const { from, to } = state.selection;
	const lineStarts = new Set<number>();

	state.doc.nodesBetween(from, to, (node, pos) => {
		if (!node.isTextblock) return true;
		const contentStart = pos + 1;
		const blockEnd = pos + node.nodeSize - 1;
		let lineStart = contentStart;
		const segments: Array<{ start: number; end: number }> = [];

		node.forEach((child, offset) => {
			const childPos = contentStart + offset;
			if (child.type.name === 'hardBreak') {
				segments.push({ start: lineStart, end: childPos });
				lineStart = childPos + child.nodeSize;
			}
		});
		segments.push({ start: lineStart, end: blockEnd });

		for (const seg of segments) {
			const matches =
				from === to
					? from >= seg.start && from <= seg.end
					: seg.end > from && seg.start < to;
			if (matches) lineStarts.add(seg.start);
		}
		return false;
	});

	if (!lineStarts.size) return false;
	const tr = state.tr;
	const sorted = Array.from(lineStarts).sort((a, b) => b - a);
	for (const pos of sorted) {
		tr.insertText('  ', pos);
	}
	dispatch?.(tr);
	return true;
}

function findNearestList(state: EditorState): { node: PMNode; pos: number } | null {
	const { $from } = state.selection;
	const { bulletList, orderedList } = state.schema.nodes;
	for (let d = $from.depth; d > 0; d -= 1) {
		const node = $from.node(d);
		if (node.type === bulletList || node.type === orderedList) {
			return { node, pos: $from.before(d) };
		}
	}
	return null;
}

/** Toggles a bullet or ordered list: wraps selection when off, lifts out to normal paragraphs when on. */
export function toggleRichTextList(
	state: EditorState,
	dispatch: ((tr: Transaction) => void) | undefined,
	listTypeName: 'bulletList' | 'orderedList'
): boolean {
	const targetType: NodeType | undefined = state.schema.nodes[listTypeName];
	const listItemType = state.schema.nodes.listItem;
	if (!targetType) return false;

	const nearest = findNearestList(state);
	if (nearest && nearest.node.type === targetType && listItemType) {
		let currentState = state;
		const applyTr = (tr: Transaction) => {
			currentState = currentState.apply(tr);
			dispatch?.(tr);
		};
		for (let i = 0; i < 20; i += 1) {
			const currentNearest = findNearestList(currentState);
			if (!currentNearest || currentNearest.node.type !== targetType) break;
			if (!liftListItem(listItemType)(currentState, applyTr)) break;
		}
		return currentState !== state;
	}

	if (nearest && nearest.node.type !== targetType) {
		dispatch?.(state.tr.setNodeMarkup(nearest.pos, targetType, nearest.node.attrs));
		return true;
	}

	return wrapInList(targetType)(state, dispatch);
}

export function createRichTextExtensions(options?: { onUploadImage?: ImageUploadHandler }): Extensions {
	return [
		DocNode,
		TextNode,
		ParagraphNode,
		HeadingNode,
		BlockquoteNode,
		CodeBlockNode,
		HorizontalRuleNode,
		HardBreakNode,
		ImageNode,
		ListItemNode,
		BulletListNode,
		OrderedListNode,
		BoldMark,
		ItalicMark,
		StrikeMark,
		CodeMark,
		LinkMark,
		IndentExtension,
		RichTextKeymap.configure({ onUploadImage: options?.onUploadImage })
	];
}

export const RICH_TEXT_EXTENSIONS: Extensions = createRichTextExtensions();

/**
 * Converts plain text (such as raw Markdown source) into escaped paragraph HTML
 * suitable for loading into ProseMirror with preserveWhitespace: 'full'.
 */
export function plainTextToEditorHtml(raw: string): string {
	const normalized = (raw ?? '').replace(/\r\n?/g, '\n');
	if (!normalized) return '<p></p>';
	const escaped = normalized
		.replace(/&/g, '&amp;')
		.replace(/</g, '&lt;')
		.replace(/>/g, '&gt;');
	return escaped
		.split('\n\n')
		.map((para) => `<p>${para.replace(/\n/g, '<br>')}</p>`)
		.join('');
}

function serializeNodeText(node: PMNode): string {
	if (node.isText) return node.text ?? '';
	if (node.type.name === 'hardBreak') return '\n';
	if (node.type.name === 'horizontalRule') return '---';
	if (node.isTextblock) {
		let out = '';
		node.forEach((child) => {
			out += serializeNodeText(child);
		});
		return out;
	}
	const parts: string[] = [];
	node.forEach((child) => {
		parts.push(serializeNodeText(child));
	});
	return parts.join('\n\n');
}

/**
 * Serializes a ProseMirror document back to plain text, preserving hard breaks
 * as single newlines and separating top-level blocks with blank lines.
 */
export function serializeDocToPlainText(doc: PMNode): string {
	const blocks: string[] = [];
	doc.forEach((child) => {
		blocks.push(serializeNodeText(child));
	});
	return blocks.join('\n\n');
}
