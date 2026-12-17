import { describe, expect, test } from 'bun:test';
import {
	OPEN_PAGE_COMMAND,
	parseOpenPageCommand,
	resolveOpenPageUrl
} from './open-page-command';

describe('parseOpenPageCommand', () => {
	test('parses /open-page with optional open verb', () => {
		expect(OPEN_PAGE_COMMAND).toBe('/open-page');
		expect(parseOpenPageCommand('/open-page open ChenWeb/development')).toEqual({
			rawTarget: 'ChenWeb/development'
		});
		expect(parseOpenPageCommand('/open-page OPEN /development')).toEqual({
			rawTarget: '/development'
		});
		expect(parseOpenPageCommand('/open-page ChenWeb/development')).toEqual({
			rawTarget: 'ChenWeb/development'
		});
		expect(parseOpenPageCommand('  /open-page   /semos/workspace  ')).toEqual({
			rawTarget: '/semos/workspace'
		});
	});

	test('returns empty rawTarget when no url is provided', () => {
		expect(parseOpenPageCommand('/open-page')).toEqual({ rawTarget: '' });
		expect(parseOpenPageCommand('/open-page open')).toEqual({ rawTarget: '' });
		expect(parseOpenPageCommand('/open-page open   ')).toEqual({ rawTarget: '' });
	});

	test('ignores non-matching messages', () => {
		expect(parseOpenPageCommand('/open-pages /development')).toBeNull();
		expect(parseOpenPageCommand('please /open-page /development')).toBeNull();
		expect(parseOpenPageCommand('/send-page /open-page /development')).toBeNull();
	});
});

describe('resolveOpenPageUrl', () => {
	const origin = 'http://macmini.deepdocs.me:8080';

	test('resolves ChenWeb shorthand paths to same-origin paths', () => {
		expect(resolveOpenPageUrl('ChenWeb/development', origin)).toEqual({
			ok: true,
			url: '/development',
			displayUrl: '/development',
			sameOrigin: true
		});
		expect(resolveOpenPageUrl('chenweb/development?view=admin&child=system-monitor', origin)).toEqual({
			ok: true,
			url: '/development?view=admin&child=system-monitor',
			displayUrl: '/development?view=admin&child=system-monitor',
			sameOrigin: true
		});
		expect(resolveOpenPageUrl('ChenWeb', origin)).toEqual({
			ok: true,
			url: '/',
			displayUrl: '/',
			sameOrigin: true
		});
	});

	test('resolves root-relative and bare relative paths', () => {
		expect(resolveOpenPageUrl('/development', origin)).toEqual({
			ok: true,
			url: '/development',
			displayUrl: '/development',
			sameOrigin: true
		});
		expect(resolveOpenPageUrl('development', origin)).toEqual({
			ok: true,
			url: '/development',
			displayUrl: '/development',
			sameOrigin: true
		});
		expect(resolveOpenPageUrl("'ChenWeb/semos/doc-viewer'", origin)).toEqual({
			ok: true,
			url: '/semos/doc-viewer',
			displayUrl: '/semos/doc-viewer',
			sameOrigin: true
		});
	});

	test('resolves full and host-prefixed URLs', () => {
		expect(resolveOpenPageUrl('http://macmini.deepdocs.me:8080/development?view=admin', origin)).toEqual({
			ok: true,
			url: '/development?view=admin',
			displayUrl: '/development?view=admin',
			sameOrigin: true
		});
		expect(resolveOpenPageUrl('macmini.deepdocs.me:8080/development', origin)).toEqual({
			ok: true,
			url: '/development',
			displayUrl: '/development',
			sameOrigin: true
		});
		expect(resolveOpenPageUrl('https://example.com/docs', origin)).toEqual({
			ok: true,
			url: 'https://example.com/docs',
			displayUrl: 'https://example.com/docs',
			sameOrigin: false
		});
	});

	test('rejects missing or unsafe URLs', () => {
		expect(resolveOpenPageUrl('', origin)).toEqual({ ok: false, reason: 'missing_url' });
		expect(resolveOpenPageUrl('   ', origin)).toEqual({ ok: false, reason: 'missing_url' });
		expect(resolveOpenPageUrl('javascript:alert(1)', origin)).toEqual({
			ok: false,
			reason: 'invalid_url'
		});
		expect(resolveOpenPageUrl('data:text/html,<h1>hi</h1>', origin)).toEqual({
			ok: false,
			reason: 'invalid_url'
		});
	});
});
