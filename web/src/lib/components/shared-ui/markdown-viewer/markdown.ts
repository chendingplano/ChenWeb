// Safe Markdown → HTML for display. See
// KnowledgeStore/doc-repo/modules/module-markdown-viewer.md for usage.
import { Marked } from 'marked';

function escapeHtml(text: string): string {
	return text.replace(
		/[&<>"']/g,
		(c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c]!
	);
}

export interface MarkdownOptions {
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
	const key = `${gfm}|${breaks}|${images}|${tables}|${base ?? ''}`;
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
					return escaped.replace(
						/&lt;(\/?)(table|caption|thead|tbody|tfoot|tr|th|td)\b([\s\S]*?)&gt;/gi,
						(_, closing: string, name: string, attributes: string) => {
							const tag = name.toLowerCase();
							if (closing) return `</${tag}>`;
							let spans = '';
							if (
								(tag === 'td' || tag === 'th') &&
								/^(?:\s+(?:rowspan|colspan)\s*=\s*(?:&quot;\d{1,4}&quot;|&#39;\d{1,4}&#39;|\d{1,4}))*\s*$/i.test(
									attributes
								)
							) {
								for (const match of attributes.matchAll(
									/(rowspan|colspan)\s*=\s*(?:&quot;|&#39;)?(\d{1,4})/gi
								)) {
									spans += ` ${match[1].toLowerCase()}="${Number(match[2])}"`;
								}
							}
							return `<${tag}${spans}>`;
						}
					);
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
		if (cache.size >= 32) cache.clear();
		cache.set(key, m);
	}
	return m;
}

/** Safe for `{@html}`: raw HTML escaped except opt-in table structure; http(s)/mailto/# links. */
export function renderMarkdown(source: string, opts: MarkdownOptions = {}): string {
	return engine(opts).parse(source ?? '', { async: false }) as string;
}
