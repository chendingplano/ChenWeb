package topics

import "testing"

func TestParseTopicPropertiesDropsWeakDuplicateHints(t *testing.T) {
	// Scores as stored for "Topic" on the demo tenant: one real near-duplicate
	// and two unrelated security topics that only passed the semantic search.
	raw := []byte(`{"candidate_matches":[
		{"term_id":"topic:demo:151","pref_label":"Ontology Topic","score":0.7663},
		{"term_id":"topic:demo:101","pref_label":"Security Logs","score":0.5565},
		{"term_id":"topic:demo:102","pref_label":"System Security","score":0.554}]}`)
	var topic Topic
	parseTopicProperties(raw, &topic)
	if len(topic.CandidateMatches) != 1 || topic.CandidateMatches[0].TermID != "topic:demo:151" {
		t.Fatalf("want only topic:demo:151, got %+v", topic.CandidateMatches)
	}
}

func TestFilterDuplicateHintsKeepsCutOff(t *testing.T) {
	got := filterDuplicateHints([]TopicCandidate{
		{TermID: "a", Score: DuplicateHintMinScore},
		{TermID: "b", Score: DuplicateHintMinScore - 0.01},
	})
	if len(got) != 1 || got[0].TermID != "a" {
		t.Fatalf("want only a, got %+v", got)
	}
}
