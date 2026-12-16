import { describe, expect, test } from 'bun:test';
import { runPageAction, samePath, type PageActionDeps } from './page-actions';

const origin = 'http://macmini.example:8080';

function deps(log: string[]): PageActionDeps {
	return {
		origin,
		openAgentDoc: async (id) => (log.push(`open ${id}`), { ok: true, message: `Opened agent doc ${id}` }),
		goTo: (path) => log.push(`go ${path}`),
		reload: () => log.push('reload'),
		highlight: (id) => (log.push(`highlight ${id}`), { ok: true, message: `Highlighted ${id}` }),
		runAppAction: async (app, action, args) => {
			log.push(`app:${app}.${action}:${JSON.stringify(args)}`);
			return { ok: true, message: `Ran ${app}.${action} (MID-20261217-15)` };
		}
	};
}

describe('samePath', () => {
	test('accepts only same-site paths that start with one slash', () => {
		expect(samePath('/development?view=research&child=research-diary', origin)).toBe('/development?view=research&child=research-diary');
		expect(samePath('/semos/desktop#x', origin)).toBe('/semos/desktop#x');
		for (const bad of ['https://example.com', '//example.com/x', 'development', '/\\example.com', '/a b', '', 'javascript:alert(1)']) {
			expect(samePath(bad, origin)).toBeNull();
		}
	});
});

describe('runPageAction', () => {
	test('open_agent_doc passes the document ID to the window store', async () => {
		const log: string[] = [];
		const result = await runPageAction('open_agent_doc', { document_id: '20261125-01-devdoc' }, deps(log));
		expect(result).toMatchObject({ ok: true, message: 'Opened agent doc 20261125-01-devdoc' });
		expect(log).toEqual(['open 20261125-01-devdoc']);
	});

	test('open_page answers first and navigates only when asked to', async () => {
		const log: string[] = [];
		const result = await runPageAction('open_page', { path: '/semos/desktop' }, deps(log));
		expect(result.ok).toBe(true);
		expect(log).toEqual([]);
		result.after?.();
		expect(log).toEqual(['go /semos/desktop']);
	});

	test('open_page refuses other sites', async () => {
		const log: string[] = [];
		const result = await runPageAction('open_page', { path: 'https://example.com' }, deps(log));
		expect(result.ok).toBe(false);
		expect(result.message).toContain('Only ChenWeb paths');
		expect(result.after).toBeUndefined();
	});

	test('reload_page reloads after answering', async () => {
		const log: string[] = [];
		const result = await runPageAction('reload_page', {}, deps(log));
		expect(result.ok).toBe(true);
		result.after?.();
		expect(log).toEqual(['reload']);
	});

	test('run_app_action forwards app, action, and args to the controller', async () => {
		const log: string[] = [];
		const result = await runPageAction(
			'run_app_action',
			{ app: 'agent_docs', action: 'set_filters', args: { time: 'today' } },
			deps(log)
		);
		expect(result.ok).toBe(true);
		expect(log).toEqual(['app:agent_docs.set_filters:{"time":"today"}']);
	});

	test('unknown actions are refused', async () => {
		const result = await runPageAction('delete_everything', {}, deps([]));
		expect(result.ok).toBe(false);
		expect(result.message).toContain('Unknown page action "delete_everything"');
	});
});
