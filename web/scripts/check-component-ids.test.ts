import { describe, expect, test } from 'bun:test';
import { checkIds, nextId, resolveImport, scanSource } from './check-component-ids';

const DIR = 'src/lib/components/home3';

function page(name: string, markup: string, imports: string[] = []) {
	const script = imports.map((spec, i) => `import C${i} from '${spec}';`).join('\n');
	return scanSource(`${DIR}/${name}`, `<script lang="ts">\n${script}\n</script>\n${markup}`);
}

describe('scanSource', () => {
	test('finds literal, malformed and dynamic IDs with lines, ignoring scripts', () => {
		const file = scanSource(
			`${DIR}/a.svelte`,
			[
				'<script>',
				"  const sel = '[data-cid=\"p-99\"]';",
				'</script>',
				'<div data-cid="p-1">',
				'  <Button data-cid="p-2">Go</Button>',
				'  <span data-cid="p-01"></span>',
				'  <span data-cid={id}></span>',
				'  {#if x}<i data-cid="r-3"></i>{/if}',
				'</div>'
			].join('\n')
		);
		expect(file.uses.map((u) => [u.line, u.raw, u.kind ?? null, u.literal])).toEqual([
			[4, 'p-1', 'p', true],
			[5, 'p-2', 'p', true],
			[6, 'p-01', null, true],
			[7, 'data-cid={id}', null, false],
			[8, 'r-3', 'r', true]
		]);
	});

	test('resolves .svelte imports', () => {
		expect(resolveImport(`${DIR}/a.svelte`, './b.svelte')).toBe(`${DIR}/b.svelte`);
		expect(resolveImport(`${DIR}/a.svelte`, '../shared-ui/c.svelte')).toBe('src/lib/components/shared-ui/c.svelte');
		expect(resolveImport(`${DIR}/a.svelte`, '$lib/page-tabs/PageTab.svelte')).toBe('src/lib/page-tabs/PageTab.svelte');
		expect(resolveImport(`${DIR}/a.svelte`, './a')).toBeNull();
		expect(resolveImport(`${DIR}/a.svelte`, 'bits-ui')).toBeNull();
	});
});

describe('checkIds', () => {
	test('a clean set passes', () => {
		const files = [
			page('deploy.svelte', '<div data-cid="p-1"></div><button data-cid="p-2"></button>', ['./monitor.svelte']),
			page('monitor.svelte', '<div data-cid="r-1"></div>'),
			page('other.svelte', '<div data-cid="p-1"></div>')
		];
		expect(checkIds(files)).toEqual([]);
	});

	test('dynamic and malformed values', () => {
		const errors = checkIds([page('a.svelte', '<div data-cid={x}></div><div data-cid="c-1"></div>')]);
		expect(errors).toHaveLength(2);
		expect(errors[0]).toContain(`${DIR}/a.svelte:4: data-cid must be a plain string`);
		expect(errors[1]).toContain('malformed ID "c-1"');
	});

	test('mixed kinds in one file', () => {
		expect(checkIds([page('a.svelte', '<div data-cid="p-1"></div><div data-cid="r-2"></div>')])).toEqual([
			`${DIR}/a.svelte: holds both p- and r- IDs; a file is either part of a page or a reusable component`
		]);
	});

	test('r- numbers are unique everywhere', () => {
		const errors = checkIds([page('x.svelte', '<div data-cid="r-7"></div>'), page('y.svelte', '<div data-cid="r-7"></div>')]);
		expect(errors).toEqual([`r-7 is used 2 times across reusable components: ${DIR}/x.svelte:4, ${DIR}/y.svelte:4`]);
	});

	test('p- numbers are unique within a page and its imported page files', () => {
		const sameFile = checkIds([page('a.svelte', '<div data-cid="p-3"></div>\n<div data-cid="p-3"></div>')]);
		expect(sameFile).toEqual([`p-3 is used 2 times in one page: ${DIR}/a.svelte:4, ${DIR}/a.svelte:5`]);

		const acrossFiles = checkIds([
			page('root.svelte', '<div data-cid="p-1"></div>', ['./part.svelte']),
			page('part.svelte', '<div data-cid="p-1"></div>')
		]);
		expect(acrossFiles).toEqual([`p-1 is used 2 times in one page: ${DIR}/root.svelte:4, ${DIR}/part.svelte:4`]);

		// Not followed into reusable components or unrelated pages.
		expect(
			checkIds([
				page('root.svelte', '<div data-cid="p-1"></div>', ['./monitor.svelte']),
				page('monitor.svelte', '<div data-cid="r-1"></div>'),
				page('elsewhere.svelte', '<div data-cid="p-1"></div>')
			])
		).toEqual([]);
	});
});

describe('nextId', () => {
	const files = [
		page('deploy.svelte', '<div data-cid="p-14"></div>', ['./deploy-part.svelte', './monitor.svelte']),
		page('deploy-part.svelte', '<div data-cid="p-9"></div>'),
		page('monitor.svelte', '<div data-cid="r-4"></div>'),
		page('other-monitor.svelte', '<div data-cid="r-11"></div>'),
		page('other.svelte', '<div data-cid="p-40"></div>'),
		page('blank.svelte', '<div></div>')
	];

	test('p- continues the page, from either end of an import', () => {
		expect(nextId(`${DIR}/deploy.svelte`, files)).toBe('p-15');
		expect(nextId(`${DIR}/deploy-part.svelte`, files)).toBe('p-15');
	});

	test('r- continues across all reusable components', () => {
		expect(nextId(`${DIR}/monitor.svelte`, files)).toBe('r-12');
	});

	test('a file without IDs starts at 1, or continues r- when asked', () => {
		expect(nextId(`${DIR}/blank.svelte`, files)).toBe('p-1');
		expect(nextId(`${DIR}/blank.svelte`, files, 'r')).toBe('r-12');
	});
});
