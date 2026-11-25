import { describe, expect, test } from 'bun:test';
import { parseOpenPage } from './open-page-command';

const origin = 'http://localhost:8080';

describe('parseOpenPage', () => {
	test('is not the command', () => {
		expect(parseOpenPage('hello', origin)).toBeNull();
		expect(parseOpenPage('/open-pages development', origin)).toBeNull();
		expect(parseOpenPage('please /open-page development', origin)).toBeNull();
	});

	test('bare name gets a leading slash and is its own tab name', () => {
		expect(parseOpenPage('/open-page development', origin)).toEqual({
			kind: 'open',
			address: '/development',
			title: 'development'
		});
	});

	test('site-relative address with a tab name containing spaces', () => {
		expect(
			parseOpenPage('/open-page development?view=system-admin&child=sysadmin-system-deployment Deploy page', origin)
		).toEqual({
			kind: 'open',
			address: '/development?view=system-admin&child=sysadmin-system-deployment',
			title: 'Deploy page'
		});
		expect(parseOpenPage('  /open-page /home3?view=tools   My  tab  ', origin)).toEqual({
			kind: 'open',
			address: '/home3?view=tools',
			title: 'My  tab'
		});
	});

	test('full address on the same site', () => {
		expect(parseOpenPage('/open-page http://localhost:8080/development?view=chat#top', origin)).toEqual({
			kind: 'open',
			address: '/development?view=chat#top',
			title: 'http://localhost:8080/development?view=chat#top'
		});
	});

	test('other sites are refused', () => {
		for (const path of ['https://example.com/x', '//example.com/x', 'http://localhost:9090/x', '/\\example.com/x']) {
			expect(parseOpenPage(`/open-page ${path}`, origin)).toEqual({ kind: 'error', error: 'other-site' });
		}
		expect(parseOpenPage('/open-page javascript:alert(1)', origin)).toEqual({ kind: 'error', error: 'other-site' });
	});

	test('missing path shows the usage', () => {
		expect(parseOpenPage('/open-page', origin)).toEqual({ kind: 'error', error: 'usage' });
		expect(parseOpenPage('/open-page   ', origin)).toEqual({ kind: 'error', error: 'usage' });
	});
});
