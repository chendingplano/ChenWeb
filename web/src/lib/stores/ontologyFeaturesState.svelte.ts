export type FeatureViewMode = 'table' | 'board';
export type FeatureDetailTab = 'overview' | 'documents' | 'modules' | 'links' | 'relations' | 'history';

export interface OntologyFeaturesUIState {
	search: string;
	statusFilter: string;
	typeFilter: string;
	includeAbandoned: boolean;
	viewMode: FeatureViewMode;
	selectedFeatureId: string | null;
	activeTab: FeatureDetailTab;
	detailWidth: number;
}

// Module-scoped Svelte 5 state preserves filters, selected feature, active tab,
// and detail panel width across menu navigation within the same browser session.
export const ontologyFeaturesState = $state<OntologyFeaturesUIState>({
	search: '',
	statusFilter: '',
	typeFilter: '',
	includeAbandoned: false,
	viewMode: 'table',
	selectedFeatureId: null,
	activeTab: 'overview',
	detailWidth: 460
});
