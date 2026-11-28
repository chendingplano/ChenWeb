import test from 'node:test';
import assert from 'node:assert/strict';

import { resolveKbImportListParams } from './kb-import-filters.js';

/** @type {Omit<import('$lib/services/kbService').ListKbInputsParams, 'page' | 'pageSize'>} */
const baseFilters = {
	docType: 'all',
	parseState: 'all',
	fileName: '',
	startTime: '',
	endTime: ''
};

test('returns null when no knowledge store is selected', () => {
	assert.equal(resolveKbImportListParams(baseFilters, null, 1, 50), null);
	assert.equal(resolveKbImportListParams(baseFilters, undefined, 1, 50), null);
	assert.equal(resolveKbImportListParams(baseFilters, 0, 1, 50), null);
	assert.equal(resolveKbImportListParams(baseFilters, -3, 1, 50), null);
});

test('attaches knowledgeStoreId when a valid knowledge store is selected', () => {
	assert.deepEqual(resolveKbImportListParams(baseFilters, 42, 2, 25), {
		...baseFilters,
		knowledgeStoreId: 42,
		page: 2,
		pageSize: 25
	});
});
