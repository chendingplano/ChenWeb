import { describe, expect, it } from 'bun:test';
import { skillPrefix, toHarnessSkillSyntax } from './harnessFrontendService';

describe('toHarnessSkillSyntax', () => {
	it('rewrites a leading $skill to /skill for Claude Code', () => {
		expect(toHarnessSkillSyntax('claude-code', '$triage-prod-alerts kb.inputs id=983')).toBe(
			'/triage-prod-alerts kb.inputs id=983'
		);
	});
	it('leaves Codex messages alone', () => {
		expect(toHarnessSkillSyntax('codex', '$docx make it')).toBe('$docx make it');
	});
	it('leaves a $ later in the message alone', () => {
		expect(toHarnessSkillSyntax('claude-code', 'price is $5')).toBe('price is $5');
	});
	it('uses the right prefix per harness', () => {
		expect(skillPrefix('claude-code')).toBe('/');
		expect(skillPrefix('codex')).toBe('$');
	});
});
