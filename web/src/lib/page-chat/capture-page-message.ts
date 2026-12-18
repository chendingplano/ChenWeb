// The page a /send-page message carries (openspec send-page-and-page-actions): a
// picture when it can be made, and the description the agent reads. Shared by the
// desktop chat and the Chat page composer.
import type { Occurrence, SentPage } from '$lib/page-tabs/component-ids';
import {
	collectOccurrences,
	frameAddress,
	mainContentSource,
	pageOutline,
	pageSelection,
	undrawnRegions,
	viewChildOf,
	NOT_PAGE
} from '$lib/page-tabs/page-dom';
import { capturePage, describeCaptureError, type PagePicture } from '$lib/page-chat/page-capture';
import { openedPageWindows } from '$lib/page-chat/opened-page-windows.svelte';

export type CapturedPage = {
	address: string;
	view: string | null;
	child: string | null;
	occurrences: Occurrence[];
	page: Omit<SentPage, 'picture'>;
	picture: PagePicture | null;
};

/** Captures the page for /send-page: a picture (when it can be made) and a description. */
export async function capturePageForMessage(
	getActivePageFrame?: () => HTMLIFrameElement | null
): Promise<CapturedPage> {
	let picture: PagePicture | null = null;
	try {
		picture = await capturePage(document);
	} catch (error) {
		console.warn(`page picture failed: ${describeCaptureError(error)} (MID-20261216-66)`, error);
	}
	const activeFrame = getActivePageFrame ? getActivePageFrame() : openedPageWindows.topIframe();
	let targetDoc: Document = document;
	let address = location.pathname + location.search + location.hash;
	if (activeFrame) {
		try {
			const frameDoc = activeFrame.contentDocument;
			const addr = frameAddress(activeFrame);
			if (frameDoc?.body && addr) {
				targetDoc = frameDoc;
				address = addr;
			}
		} catch {
			// Cross-origin frame: fall back to parent document metadata.
		}
	}
	const { view, child } = viewChildOf(address);
	const occurrences = collectOccurrences(targetDoc)
		.filter((occurrence) => !occurrence.element.closest(NOT_PAGE))
		.map(({ cid, tag, text, source }) => ({ cid, tag, text, source }));
	return {
		address,
		view,
		child,
		occurrences,
		page: {
			title: targetDoc.title,
			mainSource: mainContentSource(targetDoc),
			selection: pageSelection(targetDoc),
			outline: pageOutline(targetDoc),
			undrawn: undrawnRegions(targetDoc)
		},
		picture
	};
}
