// Language choices for SKOS label rows in the ontology topic and keyword editors.
// The list is [languages].languages in config.toml / config.local.toml, served by
// GET /api/config as `languages`. Names are shown in the interface language
// through Intl.DisplayNames, so no per-language message keys are needed.

import { getLocale } from '$lib/paraglide/runtime';

let cached: Promise<string[]> | null = null;

/** Configured label languages; loaded once per page load. */
export function loadLabelLangs(): Promise<string[]> {
	if (!cached) {
		cached = fetch('/api/config')
			.then((res) => (res.ok ? res.json() : Promise.reject(new Error(res.statusText))))
			.then((cfg) => (Array.isArray(cfg?.languages) ? (cfg.languages as string[]) : []))
			.catch((err) => {
				console.error(`Could not load [languages] from /api/config: ${err} (MID-20261215-17)`);
				cached = null;
				return [];
			});
	}
	return cached;
}

/** The configured language matching the interface locale, else the first one. */
export function defaultLabelLang(langs: string[]): string {
	const ui = getLocale().toLowerCase();
	return langs.find((l) => l.toLowerCase() === ui) ?? langs[0] ?? ui;
}

export interface LabelLangOption {
	code: string;
	text: string;
}

function displayName(code: string, names: Intl.DisplayNames | null): string {
	if (!names) return code;
	try {
		const name = names.of(code);
		return name && name.toLowerCase() !== code.toLowerCase() ? `${name} (${code})` : code;
	} catch {
		return code;
	}
}

/**
 * Options for the label language pulldown. A label stored with a language outside
 * the configured list is kept as an extra option so editing never drops it.
 */
export function labelLangOptions(langs: string[], current?: string): LabelLangOption[] {
	let names: Intl.DisplayNames | null = null;
	try {
		names = new Intl.DisplayNames([getLocale() === 'zh-cn' ? 'zh-CN' : 'en'], {
			type: 'language'
		});
	} catch {
		names = null;
	}
	// The server stores tags normalized ("zh-cn" -> "zh-CN"), so a stored label
	// matches its configured language case-insensitively and keeps its own spelling.
	const cur = (current ?? '').trim();
	const codes = langs.map((c) => (cur && c.toLowerCase() === cur.toLowerCase() ? cur : c));
	if (cur && !codes.includes(cur)) codes.push(cur);
	return codes.map((code) => ({ code, text: displayName(code, names) }));
}
