// Client for /api/v1/files, the Chat Explorer's file service (openspec chat-file-explorer), and
// for /api/v1/system-admin/file-roots. Every refusal comes back as a FileApiError carrying the
// server's code, parameters and message ID, so the page can show it in the user's language.
import { randomId } from '$lib/random-id';

const BASE = '/api/v1/files';
const ROOTS = '/api/v1/system-admin/file-roots';

export type Space = 'cloud' | 'shared' | 'workspace' | 'research';
/** A file or folder: Cloud Files (root 0), a shared root, a workspace (root = its ID), or Research (root 0), and a relative path ('' = top). */
export type Loc = { space: Space; root: number; path: string };
export type Kind = 'text' | 'markdown' | 'pdf' | 'office' | 'typst' | 'image' | 'other' | '';

export type Item = {
	name: string;
	path: string;
	is_folder: boolean;
	size: number;
	modified: string;
	kind: Kind;
	has_draft: boolean;
	can_edit: boolean;
	assistant_path: string;
	not_synced?: string;
	lock?: LockView;
};

/** A lock on a shared file (openspec cloud-file-sync-service, file-locks). */
export type LockView = {
	id: number;
	space: Space;
	root: number;
	path: string;
	holder: string;
	holder_name: string;
	mine: boolean;
	expires_at: string;
	created_at: string;
};

/** An active lock as the System Admin locks page sees it. */
export type AdminLock = {
	id: number;
	root_id: number;
	root_name: string;
	path: string;
	holder: string;
	holder_name: string;
	expires_at: string;
	created_at: string;
};

/** One entry of the activity log (openspec cloud-file-sync-service, file-sync-history). */
export type HistoryEvent = {
	id: number;
	kind: string;
	source: 'explorer' | 'device' | 'assistant' | 'admin' | 'server' | 'watcher' | string;
	reason?: string;
	space?: Space;
	root?: number;
	root_name?: string;
	path?: string;
	old_path?: string;
	user_id?: string;
	user_name?: string;
	mine: boolean;
	device_id?: number;
	device_name?: string;
	locked_by?: string;
	locked_by_name?: string;
	assistant?: string;
	session_id?: string;
	attribution?: 'exact' | 'likely' | 'unknown' | string;
	at: string;
};
export type HistoryPage = { events: HistoryEvent[]; next_before?: number };

/** A shared folder at the Shared Files top level with whether it syncs to the user's computers. */
export type SharedFolder = Entry & { sync: boolean; read_only: boolean };

export type Listing = {
	location: Loc;
	items: Item[];
	total: number;
	truncated: boolean;
	level: string;
	can_edit: boolean;
	assistant_path: string;
};

export type Entry = { root_id: number; root_name: string; path: string; name: string; level: string };

export type Top = {
	cloud: { ready: boolean; code?: string; error?: string; loc?: string };
	shared: Entry[];
	research?: { diary: boolean; dev_plans: boolean };
	settings: {
		draft_seconds: number;
		edit_max_mb: number;
		upload_max_mb: number;
		trash_days: number;
		previews: boolean;
		sync?: boolean;
		lock_default_minutes?: number;
		lock_max_hours?: number;
	};
};

export type TextResult = {
	text: string;
	size: number;
	truncated: boolean;
	from_end: boolean;
	binary: boolean;
	fingerprint?: string;
	editable: boolean;
	line_ending: 'lf' | 'crlf';
	kind: Kind;
};

export type Draft = { body: string; base_fingerprint: string; editor_id: string; updated_at: string; file_exists: boolean };
export type SyncResult = { fingerprint: string; version_id: number; location: Loc };
export type Version = {
	id: number;
	fingerprint: string;
	size: number;
	source: 'explorer' | 'upload' | 'restore' | 'server' | 'device' | (string & {});
	user_id: string;
	user_name: string;
	kept: boolean;
	newest: boolean;
	created_at: string;
	updated_at: string;
};
export type TrashItem = {
	id: number;
	name: string;
	location: Loc;
	root_name: string;
	is_folder: boolean;
	kind?: Kind;
	file_count: number;
	size: number;
	deleted_by: string;
	deleted_by_name: string;
	deleted_at: string;
};
export type Grant = {
	id: number;
	root_id: number;
	path: string;
	principal_type: 'user' | 'role';
	principal: string;
	principal_name: string;
	access_level: 'view' | 'edit' | 'own';
	include_subfolders: boolean;
	inherited: boolean;
};
export type Person = { id: string; name: string; email: string };
export type TypstError = { file: string; line: number; column: number; message: string };
export type PathProblem = { path: string; code: string; error: string; loc: string };
export type DraftRef = { path: string; location: Loc };
/** A workspace: the folder a Chat session works in (openspec chat-workspaces). */
export type Workspace = {
	id: number;
	name: string;
	kind: 'server' | 'host';
	size_bytes: number;
	max_gb: number;
	over_limit: boolean;
	last_used_at?: string;
	created_at: string;
};
export type WorkspaceList = { workspaces: Workspace[]; max_per_user: number; ready: boolean };
/** A computer signed in to sync Cloud Files (openspec cloud-file-sync-service). */
export type Device = { id: number; name: string; os: string; created_at: string; last_seen_at: string };

/** One Cloud File driver download (openspec cloud-file-driver). */
export type DriverFile = {
	name: string;
	version: string;
	os: 'darwin' | 'linux' | 'windows';
	arch: 'amd64' | 'arm64';
	size: number;
	sha256: string;
	url: string;
};
export type DriverReleases = { published: boolean; files: DriverFile[] };

export type FileRoot = {
	id: number;
	name: string;
	folder: string;
	kind: 'user' | 'shared' | 'workspace' | 'host';
	for_new_users: boolean;
	users: number;
	created_at: string;
};

export class FileApiError extends Error {
	constructor(
		readonly status: number,
		readonly code: string,
		message: string,
		readonly loc: string,
		readonly params: Record<string, string> = {},
		readonly typstErrors: TypstError[] = []
	) {
		super(message);
	}
}

async function failure(res: Response): Promise<FileApiError> {
	const body = await res.json().catch(() => ({}));
	return new FileApiError(
		res.status,
		body.code ?? 'internal',
		body.error ?? `HTTP ${res.status}`,
		body.loc ?? '',
		body.params ?? {},
		body.errors ?? []
	);
}

async function call<T>(method: string, url: string, body?: unknown, fetchFn: typeof fetch = fetch): Promise<T> {
	const res = await fetchFn(url, {
		method,
		credentials: 'same-origin',
		cache: 'no-store',
		headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
		body: body === undefined ? undefined : JSON.stringify(body)
	});
	if (!res.ok) throw await failure(res);
	return (await res.json()) as T;
}

function query(loc: Loc, extra: Record<string, string> = {}): string {
	return new URLSearchParams({ space: loc.space, root: String(loc.root), path: loc.path, ...extra }).toString();
}

/** The address that serves a file's bytes. Path-style, so relative links in Markdown resolve. */
export function rawUrl(loc: Loc, download = false): string {
	const path = loc.path.split('/').map(encodeURIComponent).join('/');
	return `${BASE}/raw/${loc.space}/${loc.root}/${path}${download ? '?download=1' : ''}`;
}

/** The folder address Markdown images resolve against. */
export function rawFolderUrl(loc: Loc): string {
	const dir = loc.path.includes('/') ? loc.path.slice(0, loc.path.lastIndexOf('/')) : '';
	return rawUrl({ ...loc, path: dir }).replace(/\/?$/, '/');
}

export function pdfUrl(loc: Loc, version = ''): string {
	return `${BASE}/pdf?${query(loc, version ? { v: version } : {})}`;
}

/** The read-only content of a file in the trash. */
export function trashUrl(id: number, download = false): string {
	return `${BASE}/trash/${id}/content${download ? '?download=1' : ''}`;
}

/** A PDF of a deleted PDF or Office file. */
export function trashPdfUrl(id: number): string {
	return `${BASE}/trash/${id}/pdf`;
}

function researchVersionParams(loc?: Loc): Record<string, string> {
	if (loc?.space !== 'research') return {};
	const folder = loc.path.split('/')[0] ?? '';
	return { space: 'research', folder };
}

export function versionUrl(id: number, download = false, loc?: Loc): string {
	const params = new URLSearchParams(researchVersionParams(loc));
	if (download) params.set('download', '1');
	const qs = params.toString();
	return `${BASE}/versions/${id}/content${qs ? `?${qs}` : ''}`;
}

/** Fetches a PDF (for Office and Typst it is made on the server) as a Blob. */
export async function fetchPdf(url: string, init?: RequestInit, fetchFn: typeof fetch = fetch): Promise<Blob> {
	const res = await fetchFn(url, { credentials: 'same-origin', cache: 'no-store', ...init });
	if (!res.ok) throw await failure(res);
	return res.blob();
}

export const filesApi = {
	top: () => call<Top>('GET', `${BASE}/top`),
	list: (loc: Loc) => call<Listing>('GET', `${BASE}/list?${query(loc)}`),
	text: (loc: Loc) => call<TextResult>('GET', `${BASE}/text?${query(loc)}`),
	count: (loc: Loc) => call<{ files: number }>('GET', `${BASE}/count?${query(loc)}`),
	makeFolder: (loc: Loc, name: string) => call<Item>('POST', `${BASE}/folder`, { ...loc, name }),
	makeFile: (loc: Loc, name: string) => call<Item>('POST', `${BASE}/file`, { ...loc, name }),
	rename: (loc: Loc, name: string) => call<Item>('POST', `${BASE}/rename`, { ...loc, name }),
	remove: (loc: Loc) => call<{ ok: boolean }>('POST', `${BASE}/delete`, loc),
	trash: () => call<{ items: TrashItem[] }>('GET', `${BASE}/trash`),
	restore: (id: number) => call<TrashItem>('POST', `${BASE}/trash/${id}/restore`),
	getDraft: (loc: Loc) => call<{ draft: Draft | null }>('GET', `${BASE}/draft?${query(loc)}`),
	saveDraft: (loc: Loc, body: string, base: string, editorId: string, takeOver = false) =>
		call<{ draft: Draft }>('PUT', `${BASE}/draft`, { ...loc, body, base_fingerprint: base, editor_id: editorId, take_over: takeOver }),
	discardDraft: (loc: Loc) => call<{ ok: boolean }>('DELETE', `${BASE}/draft?${query(loc)}`),
	sync: (loc: Loc, body: string, base: string, mode: 'normal' | 'replace' | 'keep_both' = 'normal') =>
		call<SyncResult>('POST', `${BASE}/sync`, { ...loc, body, base_fingerprint: base, mode }),
	versions: (loc: Loc) => call<{ versions: Version[] }>('GET', `${BASE}/versions?${query(loc)}`),
	restoreVersion: (id: number, loc?: Loc) => {
		const qs = new URLSearchParams(researchVersionParams(loc)).toString();
		return call<SyncResult>('POST', `${BASE}/versions/${id}/restore${qs ? `?${qs}` : ''}`);
	},
	keepVersion: (id: number, kept: boolean, loc?: Loc) => {
		const qs = new URLSearchParams(researchVersionParams(loc)).toString();
		return call<{ ok: boolean }>('POST', `${BASE}/versions/${id}/keep${qs ? `?${qs}` : ''}`, { kept });
	},
	grants: (loc: Loc) => call<{ grants: Grant[] }>('GET', `${BASE}/grants?${query(loc)}`),
	addGrant: (loc: Loc, principalType: 'user' | 'role', principal: string, level: string, includeSubfolders: boolean) =>
		call<Grant>('POST', `${BASE}/grants`, {
			...loc,
			principal_type: principalType,
			principal,
			access_level: level,
			include_subfolders: includeSubfolders
		}),
	removeGrant: (id: number) => call<{ ok: boolean }>('DELETE', `${BASE}/grants/${id}`),
	people: (q: string) => call<{ people: Person[] }>('GET', `${BASE}/people?q=${encodeURIComponent(q)}`),
	roles: () => call<{ roles: string[] }>('GET', `${BASE}/roles`),
	workspaces: () => call<WorkspaceList>('GET', `${BASE}/workspaces`),
	createWorkspace: (name: string) => call<Workspace>('POST', `${BASE}/workspaces`, { name }),
	renameWorkspace: (id: number, name: string) => call<Workspace>('PUT', `${BASE}/workspaces/${id}`, { name }),
	deleteWorkspace: (id: number) => call<{ ok: boolean }>('DELETE', `${BASE}/workspaces/${id}`),
	devices: () => call<Device[]>('GET', `${BASE}/devices`),
	removeDevice: (id: number) => call<{ ok: boolean }>('DELETE', `${BASE}/devices/${id}`),
	/** Approves a sync program's sign-in; returns the address on this computer to send the browser to. */
	driverReleases: () => call<DriverReleases>('GET', '/api/v1/sync/driver/releases'),
	/** port 0 and state '' = code mode: the answer carries the code instead of a redirect. */
	approveDevice: (port: number, state: string, challenge: string) =>
		call<{ redirect?: string; code?: string }>('POST', `${BASE}/devices/approve`, { port, state, challenge }),
	sharedFolders: () => call<SharedFolder[]>('GET', `${BASE}/shared-folders`),
	setSharedFolder: (root: number, path: string, sync: boolean) =>
		call<SharedFolder>('PUT', `${BASE}/shared-folders`, { root, path, sync }),
	/** minutes 0 = the server's default lock length. */
	lock: (loc: Loc, minutes = 0) => call<LockView>('POST', `${BASE}/lock`, { ...loc, minutes }),
	extendLock: (loc: Loc, minutes = 0) => call<LockView>('POST', `${BASE}/lock/extend`, { ...loc, minutes }),
	unlock: (loc: Loc) => call<{ ok: boolean }>('POST', `${BASE}/unlock`, loc),
	fileHistory: (loc: Loc, before = 0) =>
		call<HistoryPage>('GET', `${BASE}/history/file?${query(loc, before ? { before: String(before) } : {})}`),
	/** workspaceId names the Chat tab's workspace, so a walled session also gets warnings for paths its assistant cannot reach. */
	checkPaths: (paths: string[], workspaceId?: number) =>
		call<{ problems: PathProblem[]; drafts: DraftRef[]; warnings?: PathProblem[] }>('POST', `${BASE}/check-paths`, { paths, workspace_id: workspaceId }),
	typstPreview: (loc: Loc, body: string) =>
		fetchPdf(`${BASE}/typst-preview`, {
			method: 'POST',
			headers: { 'Content-Type': 'application/json' },
			body: JSON.stringify({ ...loc, body })
		}),

	/** Uploads one file; replace overwrites a file of the same name (its content is kept as a version). */
	async upload(loc: Loc, file: File, replace = false): Promise<Item> {
		const form = new FormData();
		form.append('space', loc.space);
		form.append('root', String(loc.root));
		form.append('path', loc.path);
		form.append('replace', replace ? '1' : '0');
		form.append('file', file, file.name);
		const res = await fetch(`${BASE}/upload`, { method: 'POST', credentials: 'same-origin', body: form });
		if (!res.ok) throw await failure(res);
		return res.json();
	},

	/** Syncs a draft as the tab closes. The browser sends it even while the page unloads. */
	beaconSync(loc: Loc, body: string | null, base: string, editorId: string): boolean {
		const payload: Record<string, unknown> = { ...loc, editor_id: editorId, base_fingerprint: base };
		if (body !== null && new Blob([body]).size <= 60_000) payload.body = body;
		// Browsers refuse a beacon whose content type is not a "simple" one such as text/plain; the
		// server reads the body as JSON whatever the type says.
		return navigator.sendBeacon(`${BASE}/draft/sync`, new Blob([JSON.stringify(payload)], { type: 'text/plain;charset=UTF-8' }));
	}
};

export const fileLocksAdminApi = {
	list: () => call<AdminLock[]>('GET', '/api/v1/system-admin/file-locks'),
	release: (id: number) => call<{ ok: boolean }>('POST', `/api/v1/system-admin/file-locks/${id}/release`)
};

export const fileRootsApi = {
	list: () => call<{ roots: FileRoot[]; store_dir: string }>('GET', ROOTS),
	create: (root: { name: string; folder: string; kind: string; for_new_users: boolean; first_owner: string }) =>
		call<FileRoot>('POST', ROOTS, root),
	update: (id: number, root: { name: string; folder: string; for_new_users: boolean }) => call<FileRoot>('PUT', `${ROOTS}/${id}`, root),
	remove: (id: number) => call<{ ok: boolean }>('DELETE', `${ROOTS}/${id}`)
};

/** A stable key for a location, for selections and maps. */
export function locKey(loc: Loc): string {
	return `${loc.space}:${loc.root}:${loc.path}`;
}

export function joinPath(dir: string, name: string): string {
	return dir ? `${dir}/${name}` : name;
}

export function parentPath(path: string): string {
	return path.includes('/') ? path.slice(0, path.lastIndexOf('/')) : '';
}

export function baseName(path: string): string {
	return path.slice(path.lastIndexOf('/') + 1);
}

/** A random ID for one open editor (see random-id.ts for why not crypto.randomUUID). */
export const newEditorId = randomId;
