// Safe Markdown → HTML for display. See
// KnowledgeStore/doc-repo/modules/module-markdown-viewer.md for usage.
import { Marked } from 'marked';
import markedKatex from 'marked-katex-extension';
import katex from 'katex';

function escapeHtml(text: string): string {
	return text.replace(
		/[&<>"']/g,
		(c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c]!
	);
}

export interface MarkdownOptions {
	// Render LaTeX math delimited by dollar signs. Default false.
	math?: boolean;
	// GitHub-flavoured Markdown (tables, task lists, strikethrough). Default true.
	gfm?: boolean;
	// A single newline becomes <br>. Default false.
	breaks?: boolean;
	// Allow image tags with http(s) sources. Default false (alt text is shown).
	allowImages?: boolean;
	// Render structural HTML table tags and numeric cell spans. Default false.
	allowHtmlTables?: boolean;
	// Absolute HTTP(S) asset base for relative Markdown image paths.
	imageBaseUrl?: string;
}

const SAFE_LINK = /^(https?:|mailto:|#)/i;
const SAFE_IMAGE = /^https?:/i;

const cache = new Map<string, Marked>();

function engine(opts: MarkdownOptions): Marked {
	const gfm = opts.gfm ?? true;
	const breaks = opts.breaks ?? false;
	const images = opts.allowImages ?? false;
	const tables = opts.allowHtmlTables ?? false;
	const base = opts.imageBaseUrl;
	const key = `${gfm}|${breaks}|${images}|${tables}|${opts.math ?? false}|${base ?? ''}`;
	let m = cache.get(key);
	if (!m) {
		m = new Marked({
			gfm,
			breaks,
			renderer: {
				// Escape first; opt-in document tables restore only structural tags and cell spans.
				html({ text }) {
					const escaped = escapeHtml(text);
					if (!tables) return escaped;
					const hasColWidths = /data-colwidth\s*=/i.test(text);
					const safeTable = escaped.replace(
						/&lt;(\/?)(table|caption|thead|tbody|tfoot|tr|th|td)\b([\s\S]*?)&gt;/gi,
						(_, closing: string, name: string, attributes: string) => {
							const tag = name.toLowerCase();
							if (closing) return `</${tag}>`;
							let spans = '';
							if (tag === 'table' && hasColWidths) {
								spans = ' style="table-layout:fixed;width:100%"';
							} else if (
								(tag === 'td' || tag === 'th') &&
								/^(?:\s+(?:rowspan|colspan|data-colwidth)\s*=\s*(?:&quot;[\d,]{1,64}&quot;|&#39;[\d,]{1,64}&#39;|[\d,]{1,64}))*\s*$/i.test(
									attributes
								)
							) {
								for (const match of attributes.matchAll(
									/(rowspan|colspan|data-colwidth)\s*=\s*(?:&quot;|&#39;)?([\d,]{1,64})/gi
								)) {
									const attrName = match[1].toLowerCase();
									const rawVal = match[2];
									if (attrName === 'data-colwidth') {
										const totalWidth = rawVal
											.split(',')
											.map((w) => Number(w))
											.filter((w) => Number.isFinite(w) && w > 0)
											.reduce((sum, w) => sum + Math.round(w), 0);
										if (totalWidth > 0) {
											spans += ` style="width:${totalWidth}px;min-width:${totalWidth}px"`;
										}
									} else {
										spans += ` ${attrName}="${Number(rawVal)}"`;
									}
								}
							}
							return `<${tag}${spans}>`;
						}
					);
					if (!opts.math) return safeTable;
					return safeTable.split(/(<\/?(?:table|caption|thead|tbody|tfoot|tr|th|td)\b[^>]*>)/i)
						.map((part) => part.startsWith('<') ? part : part.replace(/\$([^$\n]+)\$/g, (match, formula: string) => {
							const decoded = formula.replace(/&(?:amp|lt|gt|quot|#39);/g, (entity) => ({ '&amp;': '&', '&lt;': '<', '&gt;': '>', '&quot;': '"', '&#39;': "'" })[entity] ?? entity);
							return katex.renderToString(decoded, { throwOnError: false, trust: false });
						})).join('');
				},
				link({ href, title, tokens }) {
					const body = this.parser.parseInline(tokens);
					if (!SAFE_LINK.test(href)) return body;
					const t = title ? ` title="${escapeHtml(title)}"` : '';
					const external = href.startsWith('#') ? '' : ' target="_blank" rel="noopener noreferrer"';
					return `<a href="${escapeHtml(href)}"${t}${external}>${body}</a>`;
				},
				image({ href, title, text }) {
					if (!images) return escapeHtml(text);
					if (base && !/^(?:[a-z][a-z0-9+.-]*:|\/\/|\/|#)/i.test(href)) {
						try {
							href = new URL(href, base).href;
						} catch {
							return escapeHtml(text);
						}
					}
					if (!SAFE_IMAGE.test(href)) return escapeHtml(text);
					const t = title ? ` title="${escapeHtml(title)}"` : '';
					return `<img src="${escapeHtml(href)}" alt="${escapeHtml(text)}"${t} loading="lazy">`;
				}
			}
		});
		if (opts.math) m.use(markedKatex({ throwOnError: false, trust: false }));
		if (cache.size >= 32) cache.clear();
		cache.set(key, m);
	}
	return m;
}

/** Safe for `{@html}`: raw HTML escaped except opt-in table structure; http(s)/mailto/# links. */
export function renderMarkdown(source: string, opts: MarkdownOptions = {}): string {
	return engine(opts).parse(source ?? '', { async: false }) as string;
}

const MATH_SPAN = /\$\$([^$]+?)\$\$|\$([^$\n]+?)\$/g;

/**
 * Plain text with `$…$` / `$$…$$` LaTeX typeset by KaTeX; everything else is
 * escaped, never parsed as Markdown. A span KaTeX rejects stays as written.
 * Safe for `{@html}`; the caller must load `katex/dist/katex.min.css`.
 */
export function renderTextWithMath(text: string | null | undefined): string {
	const source = text ?? '';
	let out = '';
	let last = 0;
	for (const match of source.matchAll(MATH_SPAN)) {
		const formula = match[1] ?? match[2];
		let rendered: string;
		try {
			rendered = katex.renderToString(formula.trim(), {
				displayMode: match[1] != null,
				throwOnError: true,
				trust: false
			});
		} catch {
			continue;
		}
		out += escapeHtml(source.slice(last, match.index)) + rendered;
		last = match.index! + match[0].length;
	}
	return out + escapeHtml(source.slice(last));
}
