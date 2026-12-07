// Text for activity-log entries (openspec cloud-file-sync-service, file-sync-history), in the
// user's language: what happened, who did it and how.
import { m } from '$lib/paraglide/messages.js';
import type { HistoryEvent } from './explorer-api';

const kinds: Record<string, () => string> = {
	create: () => m.fexp_hk_create(),
	send: () => m.fexp_hk_send(),
	view: () => m.fexp_hk_view(),
	download: () => m.fexp_hk_download(),
	fetch: () => m.fexp_hk_fetch(),
	rename: () => m.fexp_hk_rename(),
	move: () => m.fexp_hk_move(),
	delete: () => m.fexp_hk_delete(),
	restore: () => m.fexp_hk_restore(),
	purge: () => m.fexp_hk_purge(),
	keep: () => m.fexp_hk_keep(),
	unkeep: () => m.fexp_hk_unkeep(),
	share: () => m.fexp_hk_share(),
	unshare: () => m.fexp_hk_unshare(),
	lock: () => m.fexp_hk_lock(),
	extend: () => m.fexp_hk_extend(),
	unlock: () => m.fexp_hk_unlock(),
	force_release: () => m.fexp_hk_force_release(),
	conflict: () => m.fexp_hk_conflict(),
	refused: () => m.fexp_hk_refused(),
	sign_in: () => m.fexp_hk_sign_in(),
	device_removed: () => m.fexp_hk_device_removed()
};

/** What happened, e.g. "Renamed". An unknown kind is shown as the server named it. */
export function historyKindText(kind: string): string {
	return kinds[kind]?.() ?? kind;
}

/** Who acted: "You", the person's name, or nobody named (a change found on disk in a shared folder). */
export function historyWho(ev: HistoryEvent): string {
	if (ev.mine) return m.fexp_history_you();
	return ev.user_name || ev.user_id || m.fexp_history_nobody();
}

/** How: the Explorer, a computer (named only when it is the user's own), a Chat assistant and how
 *  sure that is, an administrator, the server, or a change found on disk. */
export function historyHow(ev: HistoryEvent): string {
	switch (ev.source) {
		case 'explorer':
			return m.fexp_hs_explorer();
		case 'device':
			return ev.device_name ? m.fexp_hs_device_named({ name: ev.device_name }) : m.fexp_hs_device();
		case 'admin':
			return m.fexp_hs_admin();
		case 'server':
			return m.fexp_hs_server();
		case 'assistant':
		case 'watcher': {
			const who = ev.assistant ? m.fexp_hs_assistant({ name: ev.assistant }) : '';
			const session = ev.session_id ? ` · ${m.fexp_hs_session({ id: ev.session_id })}` : '';
			if (ev.attribution === 'exact' && who) return who + session;
			if (ev.attribution === 'likely' && who) return m.fexp_hs_likely({ who }) + session;
			if (ev.source === 'assistant' && who) return who + session;
			return m.fexp_hs_watcher();
		}
		default:
			return ev.source;
	}
}
