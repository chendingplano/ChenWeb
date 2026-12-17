import { expect, test } from 'bun:test';
import {
	CHAT_HARNESSES,
	DEFAULT_CHAT_AGENTS,
	GEMINI_AGENT,
	chatAgentForHarness,
	mergeChatAgents
} from './chatterService';
import { agentForHarness } from './harnessFrontendService';

test('Google Gemini has its own account route without changing the agent for existing Pi sessions', () => {
	expect(CHAT_HARNESSES[GEMINI_AGENT]).toBe('gemini');
	expect(agentForHarness('pi')).toBe('pi');
	expect(chatAgentForHarness('gemini')).toBe(GEMINI_AGENT);
	expect(chatAgentForHarness('pi')).toBe('pi');
});

test('DEFAULT_CHAT_AGENTS and mergeChatAgents include Google Gemini and all chat harnesses', () => {
	expect(DEFAULT_CHAT_AGENTS).toContain(GEMINI_AGENT);
	const merged = mergeChatAgents(['OpenClaw', 'Claude Code']);
	expect(merged).toContain(GEMINI_AGENT);
	for (const agent of Object.keys(CHAT_HARNESSES)) {
		expect(merged).toContain(agent);
	}
});
