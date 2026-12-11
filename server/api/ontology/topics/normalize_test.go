package topics

import "testing"

func TestNormalizeLabel(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"trim and collapse spaces", "  LLM   Observability \t ", "llm observability"},
		{"case folding", "Individual Income Tax", "individual income tax"},
		{"hyphen folding", "e-commerce", "e commerce"},
		{"hyphen matches space", "E Commerce", "e commerce"},
		{"fullwidth latin and digits", "ＬＬＭ　Ｏｂｓｅｒｖａｂｉｌｉｔｙ１２３", "llm observability123"},
		{"cjk preserved", "个人所得税", "个人所得税"},
		{"cjk mixed latin fullwidth", "ＡＩ　个人所得税—申报", "ai 个人所得税 申报"},
		{"diacritics folded", "Café Crème — Résumé", "cafe creme resume"},
		{"punctuation folded", "Tax: Individual (US/CN)", "tax individual us cn"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := NormalizeLabel(tc.in)
			if got != tc.want {
				t.Fatalf("NormalizeLabel(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestNormalizeLabelConfigurableOptions(t *testing.T) {
	opt := NormalizeOptions{
		FoldPunctuation: false,
		FoldHyphens:     false,
		FoldDiacritics:  false,
	}
	if got := NormalizeLabel("E-Commerce", opt); got != "e-commerce" {
		t.Fatalf("got %q, want e-commerce", got)
	}
}

func TestSelectDisplayLabelFallback(t *testing.T) {
	labels := []TopicLabel{
		{Label: "Personal Income Tax", Lang: "en", LabelRole: LabelRolePref},
		{Label: "个人所得税", Lang: "zh-Hans", LabelRole: LabelRolePref},
		{Label: "IIT", Lang: "en", LabelRole: LabelRoleAlt},
	}

	// Exact preferred lang
	got, ok := SelectDisplayLabel(labels, "zh-Hans", "en")
	if !ok || got.Label != "个人所得税" {
		t.Fatalf("exact lang: got %+v", got)
	}

	// Base lang fallback (zh -> zh-Hans)
	got, ok = SelectDisplayLabel(labels, "zh", "en")
	if !ok || got.Label != "个人所得税" {
		t.Fatalf("base lang: got %+v", got)
	}

	// Tenant default fallback (ja -> en)
	got, ok = SelectDisplayLabel(labels, "ja", "en")
	if !ok || got.Label != "Personal Income Tax" {
		t.Fatalf("tenant default: got %+v", got)
	}

	// Any available prefLabel when neither preferred nor tenant default exists
	onlyZH := []TopicLabel{{Label: "个人所得税", Lang: "zh", LabelRole: LabelRolePref}}
	got, ok = SelectDisplayLabel(onlyZH, "ja", "en")
	if !ok || got.Label != "个人所得税" {
		t.Fatalf("any available prefLabel: got %+v", got)
	}
}
