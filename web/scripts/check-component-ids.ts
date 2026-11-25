// Component ID check for the ChenWeb frontend (OpenSpec open-page-chat-tab).
//
// Component IDs let people point at parts of a page by name ("make p-1-12
// wider") instead of with a screenshot. In a Chat page tab, Show IDs puts a badge
// on each element that has one, and a message that mentions an ID tells the
// harness the exact source line.
//
// Rules for giving IDs:
//   - Write the ID as a plain attribute: data-cid="p-12" or data-cid="r-117".
//     Never an expression: the ID must be findable by text search.
//   - p-N: an element of a page. A page is one (view, child) pair of the
//     dashboard. p- numbers are unique within the page's own files.
//   - r-N: an element inside a reusable component, a feature-level component used
//     by more than one page (e.g. the System Monitor, which is a page of its own
//     and part of the Deployment page). r- numbers are unique across all
//     reusable components. A page gives no ID to the reusable components it uses.
//   - UI kit controls (src/lib/components/ui/: Button, Input, Select, ...) are not
//     reusable components: each use gets the page's p- ID, written on the control.
//   - A file holds either p- or r- IDs, never both.
//   - Numbers start at 1, never change, and are not reused after an element is
//     deleted. Get the next one with --next.
//   - A page with more than about 30 parts gives IDs only to large parts (panels,
//     forms, tables, main buttons). Menu items, the header and the footer get none.
//   - People see and type IDs with the code version in the middle (p-1-12). The
//     version is not written in source.
//
// Checks (all fail the run): a data-cid that is not a plain string, a malformed
// ID, a file with both p- and r- IDs, an r- number used twice anywhere, and a
// p- number used twice within a file plus the .svelte files it imports that hold
// p- IDs (followed recursively, stopping at the UI kit and at files with r- IDs).
//
// Usage (from web/):
//   bun scripts/check-component-ids.ts                     run the checks
//   bun scripts/check-component-ids.ts --next FILE         print the next free ID for FILE
//   bun scripts/check-component-ids.ts --next FILE --kind r   ... for a file without IDs yet
//                                                             that is a reusable component

import { readFileSync, readdirSync, statSync, existsSync } from 'node:fs';
import { join, posix, relative, resolve } from 'node:path';
import { parse } from 'svelte/compiler';

const ROOT = join(import.meta.dirname, '..');
const SRC = join(ROOT, 'src');
const ID = /^([pr])-([1-9][0-9]*)$/;
const UI_KIT = 'src/lib/components/ui/';

export type CidUse = { file: string; line: number; raw: string; kind?: 'p' | 'r'; n?: number; literal: boolean };
export type SourceFile = { file: string; uses: CidUse[]; imports: string[] };

type AstNode = Record<string, unknown> & { type?: string; start?: number };

/** The data-cid attributes and the .svelte imports of one file. `file` is relative to web/. */
export function scanSource(file: string, source: string): SourceFile {
	const ast = parse(source, { modern: true }) as unknown as {
		fragment: unknown;
		instance?: { content: { body: AstNode[] } };
		module?: { content: { body: AstNode[] } };
	};
	const lineOf = (pos: number) => source.slice(0, pos).split('\n').length;
	const uses: CidUse[] = [];

	const visit = (node: unknown): void => {
		if (Array.isArray(node)) {
			for (const n of node) visit(n);
			return;
		}
		if (!node || typeof node !== 'object') return;
		const n = node as AstNode;
		if (n.type === 'Attribute' && n.name === 'data-cid') {
			const parts = (Array.isArray(n.value) ? n.value : n.value && n.value !== true ? [n.value] : []) as AstNode[];
			const line = lineOf(Number(n.start ?? 0));
			const text = parts.length === 1 && parts[0].type === 'Text' ? String(parts[0].data) : null;
			if (text === null) {
				uses.push({ file, line, raw: source.slice(Number(n.start), Number(n.end)), literal: false });
			} else {
				const match = ID.exec(text);
				uses.push(
					match
						? { file, line, raw: text, kind: match[1] as 'p' | 'r', n: Number(match[2]), literal: true }
						: { file, line, raw: text, literal: true }
				);
			}
			return;
		}
		for (const [key, value] of Object.entries(n)) if (key !== 'metadata') visit(value);
	};
	visit(ast.fragment);

	const imports: string[] = [];
	for (const script of [ast.instance, ast.module]) {
		for (const statement of script?.content.body ?? []) {
			if (statement.type !== 'ImportDeclaration') continue;
			const spec = String((statement.source as { value: unknown }).value);
			const target = resolveImport(file, spec);
			if (target) imports.push(target);
		}
	}
	return { file, uses, imports };
}

/** A .svelte import as a path relative to web/, or null for packages and other files. */
export function resolveImport(from: string, spec: string): string | null {
	if (!spec.endsWith('.svelte')) return null;
	if (spec.startsWith('$lib/')) return `src/lib/${spec.slice('$lib/'.length)}`;
	if (spec.startsWith('./') || spec.startsWith('../')) return posix.join(posix.dirname(from), spec);
	return null;
}

const kinds = (f: SourceFile) => new Set(f.uses.flatMap((u) => (u.kind ? [u.kind] : [])));
const at = (u: CidUse) => `${u.file}:${u.line}`;

/** A file and the .svelte files it imports that hold p- IDs, recursively. */
function pageFiles(start: string, byFile: Map<string, SourceFile>): SourceFile[] {
	const seen = new Set<string>();
	const out: SourceFile[] = [];
	const walk = (file: string) => {
		if (seen.has(file)) return;
		seen.add(file);
		const f = byFile.get(file);
		if (!f) return;
		out.push(f);
		for (const target of f.imports) {
			const t = byFile.get(target);
			if (t && !target.startsWith(UI_KIT) && kinds(t).has('p') && !kinds(t).has('r')) walk(target);
		}
	};
	walk(start);
	return out;
}

/** Every rule violation, as one message per problem. */
export function checkIds(files: SourceFile[]): string[] {
	const errors: string[] = [];
	const byFile = new Map(files.map((f) => [f.file, f]));
	for (const f of files) {
		for (const u of f.uses) {
			if (!u.literal) errors.push(`${at(u)}: data-cid must be a plain string such as "p-12", not ${u.raw}`);
			else if (!u.kind) errors.push(`${at(u)}: malformed ID "${u.raw}"; use p-<number> or r-<number> (no leading zeros)`);
		}
		if (kinds(f).size > 1) errors.push(`${f.file}: holds both p- and r- IDs; a file is either part of a page or a reusable component`);
	}

	const duplicates = (uses: CidUse[], kind: 'p' | 'r', what: string) => {
		const byN = new Map<number, CidUse[]>();
		for (const u of uses) if (u.kind === kind && u.n) byN.set(u.n, [...(byN.get(u.n) ?? []), u]);
		for (const [n, group] of byN) {
			if (group.length < 2) continue;
			const message = `${kind}-${n} is used ${group.length} times ${what}: ${group.map(at).join(', ')}`;
			if (!errors.includes(message)) errors.push(message);
		}
	};
	duplicates(
		files.flatMap((f) => f.uses),
		'r',
		'across reusable components'
	);
	for (const f of files) {
		if (!kinds(f).has('p')) continue;
		duplicates(
			pageFiles(f.file, byFile).flatMap((p) => p.uses),
			'p',
			'in one page'
		);
	}
	return errors;
}

/** The next free ID for a file: r- after the largest r- anywhere, p- after the largest p- in its page. */
export function nextId(file: string, files: SourceFile[], kindIfNone: 'p' | 'r' = 'p'): string {
	const byFile = new Map(files.map((f) => [f.file, f]));
	const own = byFile.get(file);
	const kind = own && kinds(own).size === 1 ? [...kinds(own)][0] : kindIfNone;
	const max = (uses: CidUse[]) => Math.max(0, ...uses.flatMap((u) => (u.kind === kind && u.n ? [u.n] : [])));
	if (kind === 'r') return `r-${max(files.flatMap((f) => f.uses)) + 1}`;

	// p-: the files of the page this file belongs to, in either import direction.
	const group = new Set<string>([file]);
	let grew = true;
	while (grew) {
		grew = false;
		for (const f of files) {
			if (group.has(f.file) || !kinds(f).has('p') || kinds(f).has('r') || f.file.startsWith(UI_KIT)) continue;
			const imports = f.imports.some((t) => group.has(t));
			const imported = [...group].some((g) => byFile.get(g)?.imports.includes(f.file));
			if (imports || imported) {
				group.add(f.file);
				grew = true;
			}
		}
	}
	return `p-${max([...group].flatMap((g) => byFile.get(g)?.uses ?? [])) + 1}`;
}

function svelteFiles(dir: string): string[] {
	return readdirSync(dir).flatMap((name) => {
		const path = join(dir, name);
		if (statSync(path).isDirectory()) return svelteFiles(path);
		return name.endsWith('.svelte') ? [path] : [];
	});
}

function loadAll(): SourceFile[] {
	return svelteFiles(SRC).map((path) => scanSource(relative(ROOT, path).split('\\').join('/'), readFileSync(path, 'utf8')));
}

function main(args: string[]): number {
	const files = loadAll();
	const nextAt = args.indexOf('--next');
	if (nextAt >= 0) {
		const target = args[nextAt + 1];
		if (!target) {
			console.error('usage: bun scripts/check-component-ids.ts --next FILE [--kind p|r]');
			return 2;
		}
		const file = relative(ROOT, resolve(process.cwd(), target)).split('\\').join('/');
		if (!existsSync(join(ROOT, file))) {
			console.error(`no such file: ${file}`);
			return 2;
		}
		const kindAt = args.indexOf('--kind');
		const kind = kindAt >= 0 ? args[kindAt + 1] : 'p';
		if (kind !== 'p' && kind !== 'r') {
			console.error('--kind must be p or r');
			return 2;
		}
		console.log(nextId(file, files, kind));
		return 0;
	}
	const errors = checkIds(files);
	if (errors.length) {
		console.error(`component IDs: ${errors.length} problem(s)`);
		for (const e of errors) console.error(`  ${e}`);
		return 1;
	}
	const count = files.reduce((sum, f) => sum + f.uses.length, 0);
	const withIds = files.filter((f) => f.uses.length).length;
	console.log(`component IDs: ok (${count} in ${withIds} files)`);
	return 0;
}

if (import.meta.main) process.exit(main(process.argv.slice(2)));
