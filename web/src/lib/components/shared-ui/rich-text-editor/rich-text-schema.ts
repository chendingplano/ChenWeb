import { Extension, Mark, Node, type Extensions } from '@tiptap/core';
import { baseKeymap } from '@tiptap/pm/commands';
import { dropCursor } from '@tiptap/pm/dropcursor';
import { history, redo, undo } from '@tiptap/pm/history';
import { keymap } from '@tiptap/pm/keymap';
import { liftListItem, sinkListItem, splitListItem, wrapInList } from '@tiptap/pm/schema-list';
import { DOMParser as PMDOMParser, type Node as PMNode, type NodeType, type Schema } from '@tiptap/pm/model';
import { Plugin, PluginKey, TextSelection, type Command, type EditorState, type Transaction } from '@tiptap/pm/state';
import { addRowAfter, columnResizing, goToNextCell, isInTable, tableEditing } from '@tiptap/pm/tables';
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

function createCellAttributes() {
	return {
		colspan: {
			default: 1,
			parseHTML: (el: HTMLElement) => {
				const raw = Number(el.getAttribute('colspan'));
				return Number.isInteger(raw) && raw > 1 ? raw : 1;
			},
			renderHTML: (attrs: Record<string, unknown>) =>
				Number(attrs.colspan) > 1 ? { colspan: Number(attrs.colspan) } : {}
		},
		rowspan: {
			default: 1,
			parseHTML: (el: HTMLElement) => {
				const raw = Number(el.getAttribute('rowspan'));
				return Number.isInteger(raw) && raw > 1 ? raw : 1;
			},
			renderHTML: (attrs: Record<string, unknown>) =>
				Number(attrs.rowspan) > 1 ? { rowspan: Number(attrs.rowspan) } : {}
		},
		colwidth: {
			default: null,
			parseHTML: (el: HTMLElement) => {
				const raw = el.getAttribute('data-colwidth');
				if (!raw) return null;
				const widths = raw.split(',').map((n) => Number(n));
				return widths.every((n) => Number.isFinite(n) && n > 0) ? widths : null;
			},
			renderHTML: (attrs: Record<string, unknown>) =>
				Array.isArray(attrs.colwidth) && attrs.colwidth.length > 0
					? { 'data-colwidth': attrs.colwidth.join(',') }
					: {}
		}
	};
}

const TABLE_ROLES: Record<string, string> = {
	table: 'table',
	tableRow: 'row',
	tableHeader: 'header_cell',
	tableCell: 'cell'
};

const TableNode = Node.create({
	name: 'table',
	group: 'block',
	content: 'tableRow+',
	isolating: true,
	extendNodeSchema(extension) {
		return TABLE_ROLES[extension.name] ? { tableRole: TABLE_ROLES[extension.name] } : {};
	},
	parseHTML() {
		return [{ tag: 'table' }];
	},
	renderHTML({ HTMLAttributes }) {
		return ['table', HTMLAttributes, ['tbody', 0]];
	}
});

const TableRowNode = Node.create({
	name: 'tableRow',
	content: '(tableCell | tableHeader)+',
	parseHTML() {
		return [{ tag: 'tr' }];
	},
	renderHTML({ HTMLAttributes }) {
		return ['tr', HTMLAttributes, 0];
	}
});

const TableHeaderNode = Node.create({
	name: 'tableHeader',
	content: 'block+',
	isolating: true,
	addAttributes() {
		return createCellAttributes();
	},
	parseHTML() {
		return [{ tag: 'th' }];
	},
	renderHTML({ HTMLAttributes }) {
		return ['th', HTMLAttributes, 0];
	}
});

const TableCellNode = Node.create({
	name: 'tableCell',
	content: 'block+',
	isolating: true,
	addAttributes() {
		return createCellAttributes();
	},
	parseHTML() {
		return [{ tag: 'td' }];
	},
	renderHTML({ HTMLAttributes }) {
		return ['td', HTMLAttributes, 0];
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
			columnResizing({ handleWidth: 5, cellMinWidth: 48, defaultCellMinWidth: 100, lastColumnResizable: true }),
			tableEditing(),
			keymap({
				'Mod-z': undo,
				'Mod-Shift-z': redo,
				'Mod-y': redo,
				Tab: chainCommands(tabInTable, ...(listItemType ? [sinkListItem(listItemType)] : [])),
				'Shift-Tab': chainCommands(goToNextCell(-1), ...(listItemType ? [liftListItem(listItemType)] : [])),
				...(listItemType ? { Enter: splitListItem(listItemType) } : {})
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

function chainCommands(...commands: Command[]): Command {
	return (state, dispatch, view) => {
		for (const cmd of commands) {
			if (cmd(state, dispatch, view)) return true;
		}
		return false;
	};
}

/** Moves to the next table cell; when in the last cell of the last row, appends a new row and moves into its first cell. */
export function tabInTable(state: EditorState, dispatch?: (tr: Transaction) => void): boolean {
	if (!isInTable(state)) return false;
	if (goToNextCell(1)(state, dispatch)) return true;
	if (!dispatch) return addRowAfter(state);
	let nextState = state;
	const applyTr = (tr: Transaction) => {
		nextState = nextState.apply(tr);
		dispatch(tr);
	};
	if (!addRowAfter(state, applyTr)) return false;
	goToNextCell(1)(nextState, dispatch);
	return true;
}

const MIN_TABLE_ROWS = 1;
const MAX_TABLE_ROWS = 50;
const MIN_TABLE_COLS = 1;
const MAX_TABLE_COLS = 20;

function clampTableDim(value: number, min: number, max: number, fallback: number): number {
	if (!Number.isFinite(value)) return fallback;
	return Math.max(min, Math.min(max, Math.round(value)));
}

/** Builds a GFM Markdown table string with 1 header row and (rows - 1) body rows. */
export function buildMarkdownTable(rows: number, cols: number): string {
	const r = clampTableDim(rows, MIN_TABLE_ROWS, MAX_TABLE_ROWS, 3);
	const c = clampTableDim(cols, MIN_TABLE_COLS, MAX_TABLE_COLS, 3);
	const header = `| ${Array.from({ length: c }, (_, i) => `Header ${i + 1}`).join(' | ')} |`;
	const separator = `| ${Array.from({ length: c }, () => '---').join(' | ')} |`;
	const bodyRows = Array.from(
		{ length: Math.max(0, r - 1) },
		() => `| ${Array.from({ length: c }, () => '').join(' | ')} |`
	);
	return [header, separator, ...bodyRows].join('\n');
}

function escapeMarkdownCell(text: string): string {
	return text.replace(/\|/g, '\\|');
}

/** Builds a GFM Markdown table from flat cell texts (first `cols` items are the header row). */
export function buildMarkdownTableFromCells(cells: string[], cols: number): string {
	const rows: string[][] = [];
	for (let i = 0; i < cells.length; i += cols) {
		rows.push(cells.slice(i, i + cols).map(escapeMarkdownCell));
	}
	if (!rows.length) return '';
	const header = `| ${rows[0].join(' | ')} |`;
	const separator = `| ${Array.from({ length: cols }, () => '---').join(' | ')} |`;
	const body = rows.slice(1).map((r) => `| ${r.join(' | ')} |`);
	return [header, separator, ...body].join('\n');
}

/** Extracts non-empty trimmed lines from a ProseMirror document range. */
export function extractSelectionTableCells(doc: PMNode, from: number, to: number): string[] {
	const safeFrom = Math.max(0, Math.min(from, doc.content.size));
	const safeTo = Math.max(safeFrom, Math.min(to, doc.content.size));
	const raw = doc.textBetween(safeFrom, safeTo, '\n', (leaf) => (leaf.type.name === 'hardBreak' ? '\n' : ''));
	return raw
		.split(/\r?\n/)
		.map((line) => line.trim())
		.filter((line) => line.length > 0);
}

export type ConvertToTableResult =
	| { ok: true; rowCount: number; cellCount: number }
	| { ok: false; reason: 'empty' | 'invalid_cols' | 'not_divisible'; cellCount: number; cols: number };

function insertTableNode(
	state: EditorState,
	dispatch: ((tr: Transaction) => void) | undefined,
	rows: string[][],
	range?: { from: number; to: number }
): boolean {
	const { schema } = state;
	const { table, tableRow, tableHeader, tableCell, paragraph } = schema.nodes;
	if (!table || !tableRow || !tableHeader || !tableCell || !paragraph || rows.length === 0) {
		return false;
	}

	const rowNodes: PMNode[] = rows.map((cells, r) => {
		const cellType = r === 0 ? tableHeader : tableCell;
		const cellNodes = cells.map((text) =>
			cellType.create(null, paragraph.create(null, text ? schema.text(text) : null))
		);
		return tableRow.create(null, cellNodes);
	});
	const tableNode = table.create(null, rowNodes);
	const insertFrom = range ? range.from : state.selection.from;
	let tr = range
		? state.tr.setSelection(TextSelection.create(state.doc, range.from, range.to))
		: state.tr;
	tr = tr.replaceSelectionWith(tableNode, false);
	let tablePos = -1;
	tr.doc.nodesBetween(
		Math.max(0, insertFrom - 1),
		Math.min(tr.doc.content.size, tr.selection.to + 1),
		(node, pos) => {
			if (node === tableNode) {
				tablePos = pos;
				return false;
			}
			return tablePos < 0;
		}
	);
	if (tablePos >= 0) {
		tr = tr.setSelection(TextSelection.near(tr.doc.resolve(tablePos + 4)));
	}
	dispatch?.(tr.scrollIntoView());
	return true;
}

function splitMarkdownTableRow(line: string): string[] | null {
	const trimmed = line.trim();
	if (!trimmed.includes('|')) return null;
	let inner = trimmed;
	if (inner.startsWith('|')) inner = inner.slice(1);
	if (inner.endsWith('|') && !inner.endsWith('\\|')) inner = inner.slice(0, -1);
	const cells: string[] = [];
	let current = '';
	for (let i = 0; i < inner.length; i += 1) {
		const ch = inner[i];
		if (ch === '\\' && i + 1 < inner.length && inner[i + 1] === '|') {
			current += '|';
			i += 1;
		} else if (ch === '|') {
			cells.push(current.trim());
			current = '';
		} else {
			current += ch;
		}
	}
	cells.push(current.trim());
	return cells;
}

/**
 * Parses a GFM Markdown table string into a 2D array of cell strings (row 0 is the header).
 * Returns null if the text is not a valid Markdown table.
 */
export function parseMarkdownTable(text: string): string[][] | null {
	const lines = (text ?? '')
		.split(/\r?\n/)
		.map((l) => l.trim())
		.filter((l) => l.length > 0);
	if (lines.length < 2) return null;

	const header = splitMarkdownTableRow(lines[0]);
	const separator = splitMarkdownTableRow(lines[1]);
	if (!header || !separator || separator.length === 0) return null;
	if (!separator.every((cell) => /^:?-{1,}:?$/.test(cell))) return null;

	const bodyRows: string[][] = [];
	for (let i = 2; i < lines.length; i += 1) {
		const row = splitMarkdownTableRow(lines[i]);
		if (!row) return null;
		bodyRows.push(row);
	}

	const colCount = Math.max(header.length, separator.length, ...bodyRows.map((r) => r.length));
	if (colCount < 1 || colCount > MAX_TABLE_COLS) return null;
	const totalRows = 1 + bodyRows.length;
	if (totalRows > MAX_TABLE_ROWS) return null;

	const pad = (r: string[]) => Array.from({ length: colCount }, (_, i) => r[i] ?? '');
	return [pad(header), ...bodyRows.map(pad)];
}

/**
 * Converts a highlighted GFM Markdown table in [from, to] into an interactive ProseMirror table.
 * Returns false if the selection does not contain a valid Markdown table.
 */
export function convertMarkdownTableSelection(
	state: EditorState,
	dispatch: ((tr: Transaction) => void) | undefined,
	from: number,
	to: number
): boolean {
	const safeFrom = Math.max(0, Math.min(from, state.doc.content.size));
	const safeTo = Math.max(safeFrom, Math.min(to, state.doc.content.size));
	if (safeFrom >= safeTo) return false;
	const raw = state.doc.textBetween(safeFrom, safeTo, '\n', (leaf) =>
		leaf.type.name === 'hardBreak' ? '\n' : ''
	);
	const rows = parseMarkdownTable(raw);
	if (!rows) return false;
	return insertTableNode(state, dispatch, rows, { from: safeFrom, to: safeTo });
}

/**
 * Converts the non-empty lines in [from, to] into an interactive ProseMirror table
 * with `cols` columns (serialized to GFM Markdown when `outputFormat === 'text'`).
 * The first `cols` lines become the header row and the remaining lines form body rows.
 */
export function convertSelectionToTable(
	state: EditorState,
	dispatch: ((tr: Transaction) => void) | undefined,
	options: { from: number; to: number; cols: number; outputFormat?: 'html' | 'text' }
): ConvertToTableResult {
	const cols = Number.isInteger(options.cols) ? options.cols : NaN;
	if (!Number.isInteger(cols) || cols < MIN_TABLE_COLS || cols > MAX_TABLE_COLS) {
		return { ok: false, reason: 'invalid_cols', cellCount: 0, cols: options.cols };
	}

	const cells = extractSelectionTableCells(state.doc, options.from, options.to);
	if (cells.length === 0) {
		return { ok: false, reason: 'empty', cellCount: 0, cols };
	}
	if (cells.length % cols !== 0) {
		return { ok: false, reason: 'not_divisible', cellCount: cells.length, cols };
	}

	const rowCount = cells.length / cols;
	const safeFrom = Math.max(0, Math.min(options.from, state.doc.content.size));
	const safeTo = Math.max(safeFrom, Math.min(options.to, state.doc.content.size));

	const rows: string[][] = [];
	for (let r = 0; r < rowCount; r += 1) {
		rows.push(cells.slice(r * cols, (r + 1) * cols));
	}
	if (!insertTableNode(state, dispatch, rows, { from: safeFrom, to: safeTo })) {
		return { ok: false, reason: 'empty', cellCount: cells.length, cols };
	}
	return { ok: true, rowCount, cellCount: cells.length };
}

/** Inserts an interactive ProseMirror table node at the current selection (serialized to GFM Markdown in text mode). */
export function insertRichTextTable(
	state: EditorState,
	dispatch: ((tr: Transaction) => void) | undefined,
	options: { rows?: number; cols?: number; outputFormat?: 'html' | 'text' } = {}
): boolean {
	const rowCount = clampTableDim(options.rows ?? 3, MIN_TABLE_ROWS, MAX_TABLE_ROWS, 3);
	const colCount = clampTableDim(options.cols ?? 3, MIN_TABLE_COLS, MAX_TABLE_COLS, 3);
	const rows = Array.from({ length: rowCount }, () => Array.from({ length: colCount }, () => ''));
	return insertTableNode(state, dispatch, rows);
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
		TableNode,
		TableRowNode,
		TableHeaderNode,
		TableCellNode,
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

function sanitizeHtmlTableBlock(rawBlock: string): string {
	const escaped = rawBlock
		.replace(/&/g, '&amp;')
		.replace(/</g, '&lt;')
		.replace(/>/g, '&gt;');
	const restored = escaped.replace(
		/&lt;(\/?)(table|caption|thead|tbody|tfoot|tr|th|td)\b([\s\S]*?)&gt;/gi,
		(_, closing: string, name: string, attributes: string) => {
			const tag = name.toLowerCase();
			if (closing) return `</${tag}>`;
			let safeAttrs = '';
			if (
				(tag === 'td' || tag === 'th') &&
				/^(?:\s+(?:rowspan|colspan|data-colwidth)\s*=\s*(?:"[\d,]+"|'[\d,]+'|[\d,]+))*\s*$/i.test(
					attributes
				)
			) {
				for (const match of attributes.matchAll(
					/(rowspan|colspan|data-colwidth)\s*=\s*(?:"([\d,]+)"|'([\d,]+)'|([\d,]+))/gi
				)) {
					const attrName = match[1].toLowerCase();
					const val = match[2] ?? match[3] ?? match[4] ?? '';
					if (attrName === 'data-colwidth') {
						const widths = val
							.split(',')
							.map((w) => Number(w))
							.filter((w) => Number.isFinite(w) && w > 0)
							.map((w) => Math.round(w));
						if (widths.length > 0) safeAttrs += ` data-colwidth="${widths.join(',')}"`;
					} else {
						const n = Number(val);
						if (Number.isFinite(n) && n >= 1 && n <= 9999) {
							safeAttrs += ` ${attrName}="${n}"`;
						}
					}
				}
			}
			return `<${tag}${safeAttrs}>`;
		}
	);
	return restored.replace(/>\s+</g, '><');
}

/**
 * Converts plain text (such as raw Markdown source) into escaped paragraph HTML
 * suitable for loading into ProseMirror with preserveWhitespace: 'full'.
 * Structural `<table>...</table>` blocks are preserved so interactive tables and
 * column widths survive save/reopen cycles.
 */
export function plainTextToEditorHtml(raw: string): string {
	const normalized = (raw ?? '').replace(/\r\n?/g, '\n');
	if (!normalized) return '<p></p>';
	return normalized
		.split('\n\n')
		.map((para) => {
			const trimmed = para.trim();
			if (/^<table\b[\s\S]*<\/table>$/i.test(trimmed)) {
				return sanitizeHtmlTableBlock(trimmed);
			}
			const escaped = para
				.replace(/&/g, '&amp;')
				.replace(/</g, '&lt;')
				.replace(/>/g, '&gt;');
			return `<p>${escaped.replace(/\n/g, '<br>')}</p>`;
		})
		.join('');
}

function serializeTableToHtml(tableNode: PMNode): string {
	const rowsHtml: string[] = [];
	tableNode.forEach((row) => {
		const cellsHtml: string[] = [];
		row.forEach((cell) => {
			const tag = cell.type.name === 'tableHeader' ? 'th' : 'td';
			const attrs: string[] = [];
			const colspan = Number(cell.attrs?.colspan ?? 1);
			const rowspan = Number(cell.attrs?.rowspan ?? 1);
			if (colspan > 1) attrs.push(`colspan="${colspan}"`);
			if (rowspan > 1) attrs.push(`rowspan="${rowspan}"`);
			const colwidth = Array.isArray(cell.attrs?.colwidth)
				? (cell.attrs.colwidth as unknown[])
						.map((w) => Number(w))
						.filter((w) => Number.isFinite(w) && w > 0)
						.map((w) => Math.round(w))
				: [];
			if (colwidth.length > 0) {
				attrs.push(`data-colwidth="${colwidth.join(',')}"`);
			}
			const text = serializeNodeText(cell)
				.replace(/\n+/g, ' ')
				.trim()
				.replace(/&/g, '&amp;')
				.replace(/</g, '&lt;')
				.replace(/>/g, '&gt;');
			const attrStr = attrs.length > 0 ? ` ${attrs.join(' ')}` : '';
			cellsHtml.push(`<${tag}${attrStr}>${text}</${tag}>`);
		});
		rowsHtml.push(`<tr>${cellsHtml.join('')}</tr>`);
	});
	return `<table><tbody>${rowsHtml.join('')}</tbody></table>`;
}

function serializeNodeText(node: PMNode): string {
	if (node.isText) return node.text ?? '';
	if (node.type.name === 'hardBreak') return '\n';
	if (node.type.name === 'horizontalRule') return '---';
	if (node.type.name === 'table') {
		return serializeTableToHtml(node);
	}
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
