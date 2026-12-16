// Agent doc windows (openspec send-page-and-page-actions): agent docs opened in
// movable windows on whatever page the chat is on, by the agent's open_agent_doc
// action or by a link inside another doc window.
import type { AgentDoc } from '$lib/components/home3/AgentDocDetail.svelte';

/** An agent doc's document ID: YYYYMMDD-NN-<type>, as the server checks it. */
export const DOCUMENT_ID = /^[0-9]{8}-[0-9]{2,}-[a-z0-9][a-z0-9_-]{0,63}$/;

export type DocWindow = { doc: AgentDoc; z: number; offset: number };
export type OpenResult = { ok: boolean; message: string };

class AgentDocWindows {
	list = $state<DocWindow[]>([]);
	#top = 0;
	#opened = 0;

	/** Opens a doc by document ID, or brings its window to the front. The message is for the agent. */
	async open(documentId: string, fetchFn: typeof fetch = fetch): Promise<OpenResult> {
		const id = documentId.trim();
		if (!DOCUMENT_ID.test(id)) {
			return { ok: false, message: `"${id}" is not a document ID; expected YYYYMMDD-NN-<type>, for example 20261125-01-devdoc (MID-20261216-21)` };
		}
		const open = this.list.find((w) => w.doc.document_id === id);
		if (open) {
			this.front(open.doc.id);
			return { ok: true, message: `Agent doc ${id} was already open; brought its window to the front (MID-20261216-26)` };
		}
		let res: Response;
		try {
			res = await fetchFn(`/api/v1/research/diaries/by-document-id/${encodeURIComponent(id)}`, { credentials: 'same-origin' });
		} catch (error) {
			return { ok: false, message: `Could not load agent doc ${id}: ${error instanceof Error ? error.message : String(error)} (MID-20261216-32)` };
		}
		if (res.status === 404) return { ok: false, message: `No agent doc ${id} (MID-20261216-34)` };
		if (!res.ok) {
			const body = await res.json().catch(() => ({}));
			return { ok: false, message: `Could not load agent doc ${id}: ${String(body.error ?? res.statusText)} (MID-20261216-37)` };
		}
		const doc = (await res.json()) as AgentDoc;
		this.list = [...this.list, { doc, z: ++this.#top, offset: this.#opened++ % 8 }];
		return { ok: true, message: `Opened agent doc ${id} ("${doc.title}") in a window on the page (MID-20261216-41)` };
	}

	front(docId: number) {
		this.list = this.list.map((w) => (w.doc.id === docId ? { ...w, z: ++this.#top } : w));
	}

	close(docId: number) {
		this.list = this.list.filter((w) => w.doc.id !== docId);
	}

	/** Shows a restored version in its window. */
	replace(doc: AgentDoc) {
		this.list = this.list.map((w) => (w.doc.id === doc.id ? { ...w, doc } : w));
	}
}

export const agentDocWindows = new AgentDocWindows();
