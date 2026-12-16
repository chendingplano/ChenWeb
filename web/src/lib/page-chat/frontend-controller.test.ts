import { beforeEach, describe, expect, test } from 'bun:test';
import {
	executeAppAction,
	formatControlSummary,
	getAppControls,
	getAppState,
	getRegisteredApps,
	registerAppControls,
	resetFrontendController
} from './frontend-controller';

beforeEach(() => {
	resetFrontendController();
});

describe('SemOS Frontend Controller', () => {
	test('registers controls and removes them on unregister', () => {
		const unregister = registerAppControls(
			'agent_docs',
			[
				{
					app: 'agent_docs',
					name: 'set_filters',
					description: 'Filter Agent Docs',
					inputSchema: { type: 'object', properties: { time: { type: 'string', enum: ['all', 'today'] } } },
					safety: 'read_only',
					execute: () => ({ ok: true, message: 'Filtered (MID-20261217-25)' })
				}
			],
			() => ({ listCollapsed: false })
		);

		expect(getRegisteredApps()).toEqual(['agent_docs']);
		expect(getAppControls('agent_docs')).toHaveLength(1);
		expect(getAppState('agent_docs')).toEqual({ listCollapsed: false });

		unregister();
		expect(getRegisteredApps()).toEqual([]);
		expect(getAppControls('agent_docs')).toEqual([]);
		expect(getAppState('agent_docs')).toBeNull();
	});

	test('executes a registered read_only control', async () => {
		let received: Record<string, unknown> | null = null;
		registerAppControls('agent_docs', [
			{
				app: 'agent_docs',
				name: 'set_filters',
				description: 'Filter Agent Docs',
				inputSchema: { type: 'object', properties: { time: { type: 'string' } } },
				safety: 'read_only',
				execute: (args) => {
					received = args;
					return { ok: true, message: 'Filtered to today (MID-20261217-52)' };
				}
			}
		]);

		const result = await executeAppAction('agent_docs', 'set_filters', { time: 'today' });
		expect(result).toEqual({ ok: true, message: 'Filtered to today (MID-20261217-52)' });
		expect(received).toEqual({ time: 'today' });
	});

	test('refuses unregistered app or unknown action', async () => {
		const missingApp = await executeAppAction('agent_docs', 'set_filters', {});
		expect(missingApp.ok).toBe(false);
		expect(missingApp.message).toContain('not open or has no registered controls');

		registerAppControls('agent_docs', [
			{
				app: 'agent_docs',
				name: 'reset_filters',
				description: 'Reset',
				inputSchema: { type: 'object', properties: {} },
				safety: 'read_only',
				execute: () => ({ ok: true, message: 'Reset (MID-20261217-73)' })
			}
		]);

		const missingAction = await executeAppAction('agent_docs', 'delete_all', {});
		expect(missingAction.ok).toBe(false);
		expect(missingAction.message).toContain('no control "delete_all"');
		expect(missingAction.message).toContain('reset_filters');
	});

	test('blocks mutating controls unless explicitly approved', async () => {
		let ran = false;
		registerAppControls('agent_docs', [
			{
				app: 'agent_docs',
				name: 'delete_doc',
				description: 'Delete a doc',
				inputSchema: { type: 'object', properties: { document_id: { type: 'string' } }, required: ['document_id'] },
				safety: 'mutating',
				execute: () => {
					ran = true;
					return { ok: true, message: 'Deleted (MID-20261217-94)' };
				}
			}
		]);

		const blocked = await executeAppAction('agent_docs', 'delete_doc', { document_id: '20261217-01-design' });
		expect(blocked.ok).toBe(false);
		expect(blocked.message).toContain('requires user approval');
		expect(ran).toBe(false);

		const allowed = await executeAppAction(
			'agent_docs',
			'delete_doc',
			{ document_id: '20261217-01-design' },
			{ approved: true }
		);
		expect(allowed.ok).toBe(true);
		expect(ran).toBe(true);
	});

	test('formats concise control summaries for page context', () => {
		const line = formatControlSummary({
			app: 'agent_docs',
			name: 'set_filters',
			description: 'Filter documents',
			inputSchema: {
				type: 'object',
				properties: {
					time: { type: 'string', enum: ['all', 'today'] },
					query: { type: 'string' }
				},
				required: ['time']
			},
			safety: 'read_only'
		});
		expect(line).toBe('agent_docs.set_filters({ time: "all"|"today", query?: string }) — Filter documents');
	});
});
