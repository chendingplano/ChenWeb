import { m } from '$lib/paraglide/messages.js';
import { FileApiError } from './explorer-api';

type P = Record<string, string>;

// Server refusal codes shown in the user's language. A code not listed falls back to the server's
// English text. Each message keeps the server's message ID.
const byCode: Record<string, (p: P) => string> = {
	name_empty: () => m.fexp_err_name_empty(),
	name_bad_char: (p) => m.fexp_err_name_bad_char({ char: p.char ?? '?' }),
	name_too_long: (p) => m.fexp_err_name_too_long({ count: p.count ?? '', max: p.max ?? '' }),
	name_dot_start: () => m.fexp_err_name_dot_start(),
	name_bad_end: () => m.fexp_err_name_bad_end(),
	name_reserved: (p) => m.fexp_err_name_reserved({ name: p.name ?? '' }),
	path_too_long: (p) => m.fexp_err_path_too_long({ count: p.count ?? '', max: p.max ?? '' }),
	name_taken: (p) => m.fexp_err_name_taken({ name: p.name ?? '' }),
	upload_exists: (p) => m.fexp_err_upload_exists({ name: p.name ?? '' }),
	upload_too_large: (p) => m.fexp_err_upload_too_large({ max: p.max ?? '' }),
	edit_too_large: (p) => m.fexp_err_edit_too_large({ max: p.max ?? '' }),
	not_found: () => m.fexp_err_not_found(),
	not_allowed: () => m.fexp_err_not_allowed(),
	not_owner: () => m.fexp_err_not_owner(),
	changed_meanwhile: () => m.fexp_err_changed_meanwhile(),
	draft_elsewhere: () => m.fexp_err_draft_elsewhere(),
	file_gone: () => m.fexp_err_file_gone(),
	restore_taken: (p) => m.fexp_err_restore_taken({ name: p.name ?? '' }),
	last_owner: () => m.fexp_err_last_owner(),
	role_unknown: (p) => m.fexp_err_role_unknown({ role: p.role ?? '' }),
	not_set_up: () => m.fexp_err_not_set_up(),
	cloud_not_set_up: () => m.fexp_err_cloud_not_set_up(),
	office_unavailable: () => m.fexp_err_office_unavailable(),
	typst_unavailable: () => m.fexp_err_typst_unavailable(),
	convert_timeout: (p) => m.fexp_err_convert_timeout({ seconds: p.seconds ?? '' }),
	convert_failed: () => m.fexp_err_convert_failed(),
	preview_off: () => m.fexp_err_preview_off(),
	typst_failed: () => m.fexp_err_typst_failed(),
	sign_in: () => m.fexp_err_sign_in(),
	top_fixed: () => m.fexp_err_top_fixed(),
	cloud_private: () => m.fexp_err_cloud_private(),
	query_short: () => m.fexp_err_query_short(),
	path_hidden: () => m.fexp_err_path_hidden(),
	path_invalid: () => m.fexp_err_path_invalid(),
	path_outside: () => m.fexp_err_path_outside(),
	admin_only: () => m.fexp_err_admin_only(),
	folder_relative: () => m.fexp_err_folder_relative(),
	folder_missing: () => m.fexp_err_folder_missing(),
	folder_overlaps: (p) => m.fexp_err_folder_overlaps({ name: p.name ?? '' }),
	folder_store: () => m.fexp_err_folder_store(),
	root_name_missing: () => m.fexp_err_root_name_missing(),
	root_name_taken: (p) => m.fexp_err_root_name_taken({ name: p.name ?? '' }),
	root_in_use: () => m.fexp_err_root_in_use(),
	root_new_users_needed: () => m.fexp_err_root_new_users_needed(),
	first_owner_missing: () => m.fexp_err_first_owner_missing(),
	workspace_limit: (p) => m.fexp_err_workspace_limit({ max: p.max ?? '' }),
	workspaces_not_set_up: () => m.fexp_err_workspaces_not_set_up(),
	workspace_too_large: (p) => m.fexp_err_workspace_too_large({ max: p.max ?? '' }),
	host_workspace_fixed: () => m.fexp_err_host_workspace_fixed(),
	root_from_config: () => m.fexp_err_root_from_config(),
	sync_off: () => m.fexp_err_sync_off(),
	device_port_invalid: () => m.fexp_err_device_request_invalid(),
	device_state_invalid: () => m.fexp_err_device_request_invalid(),
	device_challenge_invalid: () => m.fexp_err_device_request_invalid(),
	device_not_found: () => m.fexp_err_device_not_found(),
	lock_shared_only: () => m.fexp_err_lock_shared_only(),
	lock_file_only: () => m.fexp_err_lock_file_only(),
	lock_time_invalid: () => m.fexp_err_lock_time_invalid(),
	lock_too_long: (p) => m.fexp_err_lock_too_long({ max: p.max_hours ?? '' }),
	not_locked: () => m.fexp_err_not_locked(),
	no_pdf: () => m.fexp_err_no_pdf(),
	locked: (p) =>
		m.fexp_err_locked({ name: p.name ?? '', holder: p.holder ?? '', until: p.until ? new Date(p.until).toLocaleString() : '' })
};

/** A refusal from the file service as text for the user, ending with its message ID. */
export function fileErrorText(error: unknown): string {
	if (error instanceof FileApiError) {
		const text = byCode[error.code]?.(error.params);
		if (text) return error.loc ? `${text} (${error.loc})` : text;
		return error.message;
	}
	return error instanceof Error ? error.message : String(error);
}

/** A refusal code and message pair from the send-time check, in the user's language. */
export function codeText(code: string, fallback: string, loc: string): string {
	const text = byCode[code]?.({});
	return text ? `${text} (${loc})` : fallback;
}
