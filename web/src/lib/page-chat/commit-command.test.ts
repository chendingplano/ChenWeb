import { describe, expect, test } from 'bun:test';
import {
	buildCommitPrompt,
	parseCommitCommand,
	sessionMayHaveCodeChanges
} from './commit-command';

describe('parseCommitCommand', () => {
	test('matches /commit with or without extra text', () => {
		expect(parseCommitCommand('/commit')).toEqual({ extraText: '' });
		expect(parseCommitCommand('  /commit  ')).toEqual({ extraText: '' });
		expect(parseCommitCommand('/commit only frontend files')).toEqual({
			extraText: 'only frontend files'
		});
	});

	test('ignores non-matching commands or regular messages', () => {
		expect(parseCommitCommand('/commits')).toBeNull();
		expect(parseCommitCommand('/send-page /commit')).toBeNull();
		expect(parseCommitCommand('please commit the changes')).toBeNull();
	});
});

describe('sessionMayHaveCodeChanges', () => {
	test('returns false when there is no harness session or no turns/tools', () => {
		expect(sessionMayHaveCodeChanges(undefined)).toBe(false);
		expect(sessionMayHaveCodeChanges({})).toBe(false);
		expect(sessionMayHaveCodeChanges({ harness: 'claude' })).toBe(false);
		expect(
			sessionMayHaveCodeChanges({
				harness: 'claude',
				harnessSessionId: 's1',
				items: [
					{ kind: 'user', id: 'u1', text: 'hello' },
					{ kind: 'assistant', id: 'a1', text: 'hi' }
				]
			})
		).toBe(false);
	});

	test('returns true when tools were run or a resumed session has no loaded items yet', () => {
		expect(
			sessionMayHaveCodeChanges({
				harness: 'claude',
				harnessSessionId: 's1',
				items: []
			})
		).toBe(true);
		expect(
			sessionMayHaveCodeChanges({
				harness: 'claude',
				items: [{ kind: 'tool', id: 't1', name: 'Edit', input: {} }]
			})
		).toBe(true);
		expect(
			sessionMayHaveCodeChanges({
				harness: 'codex',
				items: [{ kind: 'tool', id: 't2', name: 'Shell', input: {} }]
			})
		).toBe(true);
	});
});

describe('buildCommitPrompt', () => {
	test('builds commit prompt with no-op guard and optional extra text', () => {
		expect(buildCommitPrompt()).toContain('If no code was changed, do nothing');
		expect(buildCommitPrompt('use jj')).toContain('Additional instructions: use jj');
	});
});
