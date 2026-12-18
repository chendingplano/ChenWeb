import { describe, expect, test } from 'bun:test';
import { BLANK_IMAGE, describeCaptureError, fitWithin, inView, withoutControlCharacters, MAX_PICTURE_SIDE, skipBrokenImage } from './page-capture';

describe('fitWithin', () => {
	test('scales the longer side down to the limit and keeps the shape', () => {
		expect(fitWithin(3840, 2026)).toEqual({ width: MAX_PICTURE_SIDE, height: 844 });
		expect(fitWithin(1000, 3000)).toEqual({ width: 533, height: 1600 });
	});
	test('leaves small pictures alone', () => {
		expect(fitWithin(800, 600)).toEqual({ width: 800, height: 600 });
	});
});

describe('describeCaptureError', () => {
	test('names the image that failed to load, shortened', () => {
		const src = `data:image/png;base64,PCFET0NUWVBFIGh0bWw+${'A'.repeat(500)}`;
		const text = describeCaptureError({ type: 'error', target: { tagName: 'IMG', src } });
		expect(text).toContain('an image failed to load');
		expect(text).toContain('data:image/png;base64,PCFET0NUWVBF');
		expect(text).toContain(`${src.length} characters`);
		expect(text.length).toBeLessThan(300);
	});
	test('passes other errors through as their message', () => {
		expect(describeCaptureError(new Error('too big'))).toBe('too big');
		expect(describeCaptureError('odd')).toBe('odd');
	});
});

describe('skipBrokenImage', () => {
	test('replaces the image with a blank one so the rest of the picture is still drawn', () => {
		const img = { tagName: 'IMG', src: 'data:image/png;base64,PCFET0NUWVBF' };
		expect(skipBrokenImage({ type: 'error', target: img } as unknown as Event)).toContain('data:image/png;base64,PCFET0NUWVBF');
		expect(img.src).toBe(BLANK_IMAGE);
	});
});

describe('inView', () => {
	test('a box partly inside the window is in view; one wholly outside is not', () => {
		expect(inView({ top: -50, left: 0, bottom: 10, right: 100 }, 800, 600)).toBe(true);
		expect(inView({ top: -500, left: 0, bottom: -10, right: 100 }, 800, 600)).toBe(false);
		expect(inView({ top: 700, left: 0, bottom: 900, right: 100 }, 800, 600)).toBe(false);
		expect(inView({ top: 0, left: 900, bottom: 10, right: 1000 }, 800, 600)).toBe(false);
	});
});

describe('withoutControlCharacters', () => {
	test('takes out terminal colour codes and other characters XML does not allow, and keeps the rest', () => {
		expect(withoutControlCharacters('\u001b[32mok\u001b[39m\tdone\nnext')).toBe('[32mok[39m\tdone\nnext');
		expect(withoutControlCharacters('plain 文字')).toBe('plain 文字');
	});
});
