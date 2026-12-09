import test from 'node:test';
import assert from 'node:assert/strict';
import {
	restoreCrawlState,
	crawlURLs,
	createCrawlJob,
	getCrawlConfig,
	getCrawlJob,
	listCrawlJobs,
	listCrawlSites,
	addCrawlSite,
	setCrawlSiteActive,
	NotCollectableError
} from './crawl-client';

test('preserves the crawl draft, selected job, outcome filter and scroll across remounts', () => {
	const state = {
		urls: 'https://example.org/a\nhttps://example.org/b',
		storeId: 12,
		selectedId: 81,
		outcome: 'failed',
		scrollTop: 100,
		jobsScrollTop: 20,
		detailScrollTop: 50
	};
	assert.deepEqual(restoreCrawlState(JSON.stringify(state)), state);
	assert.deepEqual(restoreCrawlState('{invalid'), restoreCrawlState(null));
	assert.deepEqual(
		restoreCrawlState(
			JSON.stringify({ urls: 12, storeId: -1, selectedId: '81', outcome: 'unknown', scrollTop: -8 })
		),
		restoreCrawlState(null)
	);
});

test('splits entered URLs by line without hiding duplicates before server validation', () => {
	assert.deepEqual(
		crawlURLs(' https://example.org/a \n\n https://example.org/a\r\nhttps://example.org/b '),
		['https://example.org/a', 'https://example.org/a', 'https://example.org/b']
	);
});

test('uses authenticated crawler endpoints and preserves backend error messages', async () => {
	const original = globalThis.fetch;
	const calls: { url: string; init?: RequestInit }[] = [];
	globalThis.fetch = (async (url: string | URL | Request, init?: RequestInit) => {
		calls.push({ url: String(url), init });
		if (calls.length === 1)
			return Response.json({ status: true, available: false, can_submit: true, max_urls: 200 });
		if (calls.length === 2) return Response.json({ status: true, jobs: [] });
		if (calls.length === 3)
			return Response.json({ status: true, job: { id: 81 }, urls: [], counts: {} });
		if (calls.length === 4) return Response.json({ status: true, job_id: 81 });
		return Response.json(
			{ status: false, error_msg: 'Crawler unavailable (MID-20261207-00)' },
			{ status: 503 }
		);
	}) as typeof fetch;
	try {
		assert.equal((await getCrawlConfig()).max_urls, 200);
		assert.deepEqual(await listCrawlJobs(), []);
		assert.equal((await getCrawlJob(81)).job.id, 81);
		assert.equal(await createCrawlJob(12, ['https://example.org/']), 81);
		assert.deepEqual(
			calls.map((c) => c.url),
			[
				'/api/v1/kb/crawl-config',
				'/api/v1/kb/crawl-jobs',
				'/api/v1/kb/crawl-jobs/81',
				'/api/v1/kb/crawl-jobs'
			]
		);
		assert.ok(calls.every((c) => c.init?.credentials === 'same-origin'));
		assert.equal(calls[3].init?.method, 'POST');
		assert.deepEqual(JSON.parse(String(calls[3].init?.body)), {
			knowledge_store_id: 12,
			urls: ['https://example.org/']
		});
		await assert.rejects(createCrawlJob(12, ['https://example.org/']), /Crawler unavailable/);
	} finally {
		globalThis.fetch = original;
	}
});

test('isolates saved drafts by authenticated user and disables storage without identity', async () => {
	const { crawlStateKey } = await import('./crawl-client');
	assert.notEqual(crawlStateKey('alice'), crawlStateKey('bob'));
	assert.notEqual(crawlStateKey('alice:bob'), crawlStateKey('alice%3Abob'));
	assert.equal(crawlStateKey(''), null);
	assert.equal(crawlStateKey('  '), null);
	assert.equal(crawlStateKey(undefined), null);
});

test('not-collectable sites are reported for confirmation and the site lists are managed', async () => {
	const original = globalThis.fetch;
	const calls: { url: string; init?: RequestInit }[] = [];
	const site = {
		id: 4,
		host: 'nytimes.com',
		restriction: 'not_collectable',
		reason: 'refused',
		note: '',
		origin: 'learned',
		learned_by: 'box',
		is_active: true,
		update_time: '2026-12-08T10:00:00Z'
	};
	globalThis.fetch = (async (url: string, init?: RequestInit) => {
		calls.push({ url, init });
		if (url === '/api/v1/kb/crawl-jobs' && !String(init?.body).includes('confirm_not_collectable'))
			return Response.json(
				{
					status: false,
					error_msg: 'confirm (MID-20261208-00)',
					not_collectable: [{ url: 'https://www.nytimes.com/a', host: 'nytimes.com', reason: 'refused', note: '', update_time: '' }]
				},
				{ status: 409 }
			);
		if (url === '/api/v1/kb/crawl-jobs') return Response.json({ status: true, job_id: 90 });
		if (url === '/api/v1/kb/crawl-sites' && !init?.method) return Response.json({ status: true, sites: [site] });
		return Response.json({ status: true, site: { ...site, is_active: false } });
	}) as typeof fetch;
	try {
		const asked = await createCrawlJob(12, ['https://www.nytimes.com/a']).catch((err) => err);
		assert.ok(asked instanceof NotCollectableError);
		assert.equal(asked.matches[0].url, 'https://www.nytimes.com/a');
		assert.equal(await createCrawlJob(12, ['https://www.nytimes.com/a'], true), 90);
		assert.equal(JSON.parse(String(calls[1].init?.body)).confirm_not_collectable, true);
		assert.equal((await listCrawlSites())[0].host, 'nytimes.com');
		await addCrawlSite('example.net', 'not_collectable', 'legal', 'licence');
		assert.deepEqual(JSON.parse(String(calls[3].init?.body)), {
			host: 'example.net',
			restriction: 'not_collectable',
			reason: 'legal',
			note: 'licence'
		});
		assert.equal((await setCrawlSiteActive(4, false)).is_active, false);
		assert.equal(calls[4].url, '/api/v1/kb/crawl-sites/4');
		assert.equal(calls[4].init?.method, 'PUT');
	} finally {
		globalThis.fetch = original;
	}
});
