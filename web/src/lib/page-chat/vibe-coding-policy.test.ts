import { describe, expect, test } from 'bun:test';
import {
	evaluateCodeModifyAccess,
	looksLikeCodeModifyRequest,
	type VibeCodingPolicy
} from './vibe-coding-policy';

describe('looksLikeCodeModifyRequest', () => {
	test('detects UI/code modification requests in English and Chinese', () => {
		expect(
			looksLikeCodeModifyRequest(
				"You should see an app labeled 'Applications'. This is currently not an app but a dialog. If I click an item in it, it will close. Add a sticky icon to change the dialog as an App."
			)
		).toBe(true);
		expect(looksLikeCodeModifyRequest('Update AppsDialog.svelte to keep it open')).toBe(true);
		expect(looksLikeCodeModifyRequest('Please modify the code to fix the bug')).toBe(true);
		expect(looksLikeCodeModifyRequest('请修改代码，给弹窗加一个固定图标')).toBe(true);
	});

	test('does not flag normal desktop app operations or slash commands', () => {
		expect(looksLikeCodeModifyRequest('what are the agent docs created today?')).toBe(false);
		expect(looksLikeCodeModifyRequest('please open 20261217-01-openspec')).toBe(false);
		expect(looksLikeCodeModifyRequest('summarize this document')).toBe(false);
		expect(looksLikeCodeModifyRequest('/help')).toBe(false);
	});
});

describe('evaluateCodeModifyAccess', () => {
	const devAdmin: VibeCodingPolicy = { isProduction: false, isAdmin: true, canVibeCode: true };
	const prodAdmin: VibeCodingPolicy = { isProduction: true, isAdmin: true, canVibeCode: false };
	const devUser: VibeCodingPolicy = { isProduction: false, isAdmin: false, canVibeCode: false };
	const req = 'Add a sticky icon to change the dialog as an App.';

	test('allows authorized admin in development', () => {
		expect(evaluateCodeModifyAccess(req, devAdmin)).toBe('allow');
	});

	test('rejects all code modification requests on production systems', () => {
		expect(evaluateCodeModifyAccess(req, prodAdmin)).toBe('reject_production');
	});

	test('rejects unauthorized users in development', () => {
		expect(evaluateCodeModifyAccess(req, devUser)).toBe('reject_unauthorized');
	});

	test('allows normal app queries regardless of production or role', () => {
		expect(evaluateCodeModifyAccess('what are the agent docs created today?', prodAdmin)).toBe(
			'not_code_modify'
		);
		expect(evaluateCodeModifyAccess('what are the agent docs created today?', devUser)).toBe(
			'not_code_modify'
		);
	});
});
