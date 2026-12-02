import { browser } from '$app/environment';
import { tick } from 'svelte';
import {
	getLocale,
	setLocale,
	overwriteGetLocale,
	overwriteSetLocale,
	type Locale
} from '$lib/paraglide/runtime';

let locale = $state<Locale>();

// Paraglide messages read getLocale() inside Svelte render effects. Making that
// getter reactive updates mounted components without discarding their UI state.
export function initializeClientLocale() {
	if (!browser || locale !== undefined) return;
	locale = getLocale();
	const persistLocale = setLocale;
	overwriteGetLocale(() => locale!);
	overwriteSetLocale(async (next) => {
		// Translation changes text heights. Preserve every scrolling pane before
		// the browser's scroll anchoring moves it to follow the resized content.
		const positions = Array.from(document.querySelectorAll('*'))
			.filter((element) => element.scrollHeight > element.clientHeight || element.scrollWidth > element.clientWidth)
			.map((element) => ({ element, top: element.scrollTop, left: element.scrollLeft }));
		await persistLocale(next, { reload: false });
		locale = next;
		document.documentElement.lang = next;
		await tick();
		for (const { element, top, left } of positions) {
			element.scrollTop = top;
			element.scrollLeft = left;
		}
	});
	document.documentElement.lang = locale;
}
