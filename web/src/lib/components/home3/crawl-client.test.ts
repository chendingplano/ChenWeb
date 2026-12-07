import test from 'node:test';
import assert from 'node:assert/strict';
import {
	restoreCrawlState,
	crawlURLs,
	createCrawlJob,
	getCrawlConfig,
	getCrawlJob,
	listCrawlJobs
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
