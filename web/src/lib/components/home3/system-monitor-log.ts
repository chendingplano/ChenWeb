function unescapeLogText(text: string): string {
	return text.replace(/\\\\|\\n|\\"/g, (match) => {
		if (match === '\\n') return '\n';
		if (match === '\\"') return '"';
		return match;
	});
}

function formatTimestamp(raw: string): string {
	const match = raw.match(/^(\d{4})[-/](\d{2})[-/](\d{2})[T ](\d{2}:\d{2}:\d{2})/);
	return match ? `${match[1]}-${match[2]}-${match[3]} ${match[4]}` : raw;
}

function stripWorkspacePrefix(filePath: string): string {
	const marker = 'Workspace/';
	const idx = filePath.indexOf(marker);
	if (idx >= 0) return filePath.slice(idx + marker.length);
	const winMarker = 'Workspace\\';
	const winIdx = filePath.indexOf(winMarker);
	if (winIdx >= 0) return filePath.slice(winIdx + winMarker.length);
	return filePath;
}

function formatJsonEntry(entry: string): string | null {
	if (!entry.startsWith('{')) return null;
	let parsed: unknown;
	try {
		parsed = JSON.parse(entry);
	} catch {
		return null;
	}
	if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return null;
	const obj = parsed as Record<string, unknown>;
	if (typeof obj.time !== 'string' || typeof obj.level !== 'string' || typeof obj.msg !== 'string') {
		return null;
	}

	const ts = formatTimestamp(obj.time);
	let filePart = '';
	if (obj.source && typeof obj.source === 'object' && !Array.isArray(obj.source)) {
		const src = obj.source as Record<string, unknown>;
		if (typeof src.file === 'string' && src.file.length > 0) {
			const shortFile = stripWorkspacePrefix(src.file);
			const lineSuffix = typeof src.line === 'number' ? `:${src.line}` : '';
			filePart = ` File: ${shortFile}${lineSuffix}`;
		}
	}

	const extraParts: string[] = [];
	for (const [key, val] of Object.entries(obj)) {
		if (key === 'time' || key === 'level' || key === 'source' || key === 'msg') continue;
		extraParts.push(typeof val === 'string' ? `${key}: "${val}"` : `${key}: ${JSON.stringify(val)}`);
	}
	const rest = extraParts.length > 0 ? `, ${extraParts.join(', ')}` : '';
	return `[${ts}] ${obj.level}${filePart}\nmsg: ${obj.msg}${rest}`;
}

const JOURNAL_PREFIX_RE =
	/^(\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:?\d{2})?)\s+\S+\s+\S+\[\d+\]:\s*(.*)$/;

const TEXT_ENTRY_RE =
	/^(\d{4}[-/]\d{2}[-/]\d{2}[T ]\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:?\d{2})?)\s+(?:(DEBUG|INFO|WARN|WARNING|ERROR)\s+)?(.*)$/;

function formatEntry(entry: string): string {
	const jsonFormatted = formatJsonEntry(entry);
	if (jsonFormatted !== null) return jsonFormatted;

	const journalMatch = entry.match(JOURNAL_PREFIX_RE);
	const journalTs = journalMatch ? formatTimestamp(journalMatch[1]) : null;
	const body = journalMatch ? journalMatch[2] : entry;

	if (journalMatch) {
		const nestedJson = formatJsonEntry(body);
		if (nestedJson !== null) return nestedJson;
	}

	const textMatch = body.match(TEXT_ENTRY_RE);
	if (textMatch) {
		const ts = formatTimestamp(textMatch[1]);
		const level = textMatch[2] ? ` ${textMatch[2]}` : '';
		return `[${ts}]${level}\nmsg: ${unescapeLogText(textMatch[3])}`;
	}

	if (journalTs !== null) {
		return `[${journalTs}]\nmsg: ${unescapeLogText(body)}`;
	}

	return unescapeLogText(entry);
}

/**
 * Formats raw monitor log text for display by formatting JSON and journald
 * log entries with a concise header and `msg:` on the next line, interpreting
 * escaped `\n` and `\"` sequences, and separating log entries with a blank line.
 */
export function formatLogText(raw: string): string {
	if (!raw) return '';
	const entries = raw.split(/\r?\n/).filter((line) => line.length > 0);
	if (entries.length === 0) return '';
	return entries.map(formatEntry).join('\n\n');
}
