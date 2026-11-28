// The menu text of a harness permission mode, shared by the chat toolbars.
import { m } from '$lib/paraglide/messages.js';
import type { HarnessPermissionMode } from '$lib/services/harnessFrontendService';

export function modeText(mode: HarnessPermissionMode): { label: string; description: string } {
	switch (mode) {
		case 'acceptEdits': return { label: m.wpi_chat_mode_accept_edits(), description: m.wpi_chat_mode_accept_edits_hint() };
		case 'plan': return { label: m.wpi_chat_mode_plan(), description: m.wpi_chat_mode_plan_hint() };
		case 'auto': return { label: m.wpi_chat_mode_auto(), description: m.wpi_chat_mode_auto_hint() };
		default: return { label: m.wpi_chat_mode_default(), description: m.wpi_chat_mode_default_hint() };
	}
}
