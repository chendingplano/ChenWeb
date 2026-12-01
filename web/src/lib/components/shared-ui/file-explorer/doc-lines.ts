// The `docN: <path>` lines that attach files to a Chat message (openspec chat-file-explorer).

const DOC_LINE = /^doc(\d+):[ \t]*(.+?)[ \t]*$/;

/** The docN lines of a message, in order, with their numbers and paths. */
export function docLines(text: string): { n: number; path: string }[] {
	const out: { n: number; path: string }[] = [];
	for (const line of text.split(/\r?\n/)) {
		const match = DOC_LINE.exec(line.trim());
		if (match) out.push({ n: Number(match[1]), path: match[2] });
	}
	return out;
}

/** The highest docN number in a message, or 0. */
export function highestDocNumber(text: string): number {
	return docLines(text).reduce((max, line) => Math.max(max, line.n), 0);
}

/**
 * Appends one `docN: <path>` line for each path not already in the message, numbered on from the
 * highest docN there. The lines go at the end, after a blank line when the message ends with text.
 */
export function appendDocLines(text: string, paths: string[]): string {
	const present = new Set(docLines(text).map((line) => line.path));
	let n = highestDocNumber(text);
	const added: string[] = [];
	for (const path of paths) {
		if (present.has(path)) continue;
		present.add(path);
		added.push(`doc${++n}: ${path}`);
	}
	if (!added.length) return text;
	const body = text.replace(/\s+$/, '');
	if (!body) return added.join('\n');
	const lastLine = body.slice(body.lastIndexOf('\n') + 1);
	const gap = DOC_LINE.test(lastLine.trim()) ? '\n' : '\n\n';
	return body + gap + added.join('\n');
}

/** The distinct paths of a message's docN lines, for the send-time check. */
export function docLinePaths(text: string): string[] {
	return [...new Set(docLines(text).map((line) => line.path))];
}
