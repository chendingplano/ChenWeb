import { expect, test } from 'bun:test';
import { CHAT_HARNESSES, GEMINI_AGENT } from './chatterService';
import { agentForHarness } from './harnessFrontendService';

test('Google Gemini has its own account route without changing the agent for existing Pi sessions', () => {
	expect(CHAT_HARNESSES[GEMINI_AGENT]).toBe('gemini');
	expect(agentForHarness('pi')).toBe('pi');
});
