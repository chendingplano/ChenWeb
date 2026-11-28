/**
 * Builds the `listKbInputs` request payload scoped to the selected knowledge store.
 * Returns `null` when no knowledge store is selected so callers clear the list
 * instead of querying records across all stores.
 *
 * @param {Omit<import('$lib/services/kbService').ListKbInputsParams, 'page' | 'pageSize'>} filterParams
 * @param {number | null | undefined} activeStoreId
 * @param {number} page
 * @param {number} pageSize
 * @returns {import('$lib/services/kbService').ListKbInputsParams | null}
 */
export function resolveKbImportListParams(filterParams, activeStoreId, page, pageSize) {
	if (typeof activeStoreId !== 'number' || !Number.isInteger(activeStoreId) || activeStoreId <= 0) {
		return null;
	}
	return {
		...filterParams,
		knowledgeStoreId: activeStoreId,
		page,
		pageSize
	};
}
