package priceshandler

import (
	"errors"
	"testing"
)

func validDef() PriceDef {
	return PriceDef{PriceDefName: " deepseek-pricing ", PriceType: "llm", Items: []Item{
		{ItemName: " input-cache-hit-peak ", ItemType: "input", Cache: "hit", TimeSpan: "peak",
			Unit: "million-tokens", Currency: " cn ", Value: " 0.04 "},
		{ItemName: "output-off", ItemType: "output", TimeSpan: "off-peak",
			Unit: "million-tokens", Currency: "CN", Value: "4.00"},
	}}
}

func TestValidatePriceDef(t *testing.T) {
	p := validDef()
	if err := validate(&p); err != nil {
		t.Fatal(err)
	}
	if p.PriceDefName != "deepseek-pricing" || p.Items[0].ItemName != "input-cache-hit-peak" ||
		p.Items[0].Currency != "CN" || p.Items[0].Value != "0.04" {
		t.Fatalf("fields were not normalized: %+v", p)
	}
}

func TestValidatePriceDefRejects(t *testing.T) {
	cases := map[string]func(*PriceDef){
		"empty name":     func(p *PriceDef) { p.PriceDefName = " " },
		"bad type":       func(p *PriceDef) { p.PriceType = "other" },
		"no items":       func(p *PriceDef) { p.Items = nil },
		"duplicate item": func(p *PriceDef) { p.Items[1].ItemName = "input-cache-hit-peak" },
		"bad item type":  func(p *PriceDef) { p.Items[0].ItemType = "both" },
		"bad cache":      func(p *PriceDef) { p.Items[0].Cache = "partial" },
		"bad time span":  func(p *PriceDef) { p.Items[0].TimeSpan = "night" },
		"no currency":    func(p *PriceDef) { p.Items[0].Currency = "" },
		"negative value": func(p *PriceDef) { p.Items[0].Value = "-1" },
		"not a number":   func(p *PriceDef) { p.Items[0].Value = "abc" },
		"exponent":       func(p *PriceDef) { p.Items[0].Value = "1e3" },
		"NaN":            func(p *PriceDef) { p.Items[0].Value = "NaN" },
	}
	for name, mutate := range cases {
		p := validDef()
		mutate(&p)
		if err := validate(&p); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: got %v, want ErrInvalid", name, err)
		}
	}
}

func assistantDef() PriceDef {
	return PriceDef{PriceDefName: "codex-gpt", PriceType: "llm", Assistant: " codex ", Model: " model-x ", Items: []Item{
		{ItemName: "input", ItemType: "input", Unit: "million-tokens", Currency: "usd", Value: "2.5"},
		{ItemName: "input-cached", ItemType: "input", Cache: "hit", Unit: "million-tokens", Currency: "USD", Value: "0.25"},
		{ItemName: "cache-write", ItemType: "input", Cache: "write", Unit: "million-tokens", Currency: "USD", Value: "3"},
		{ItemName: "output", ItemType: "output", Unit: "million-tokens", Currency: "USD", Value: "10"},
	}}
}

func TestAssistantPriceIsValidatedAndNormalized(t *testing.T) {
	p := assistantDef()
	if err := validate(&p); err != nil {
		t.Fatal(err)
	}
	if p.Assistant != "codex" || p.Model != "model-x" || p.Items[0].Currency != "USD" {
		t.Fatalf("not normalized: %+v", p)
	}
	if p.Items[0].Cache != "miss" {
		t.Fatalf("a blank cache on an input item is stored as a miss: %q", p.Items[0].Cache)
	}
}

func TestGeminiAssistantPrice(t *testing.T) {
	p := assistantDef()
	p.Assistant = "gemini"
	p.Model = "agy:example"
	if err := validate(&p); err != nil {
		t.Fatal(err)
	}
}

func TestAssistantPriceRejects(t *testing.T) {
	cases := map[string]func(*PriceDef){
		"unknown assistant":       func(p *PriceDef) { p.Assistant = "other" },
		"model without assistant": func(p *PriceDef) { p.Assistant = "" },
		"no model":                func(p *PriceDef) { p.Model = " " },
		"service price":           func(p *PriceDef) { p.PriceType = "service" },
		"not dollars":             func(p *PriceDef) { p.Items[0].Currency = "CN" },
		"not per million tokens":  func(p *PriceDef) { p.Items[0].Unit = "token" },
		"time span":               func(p *PriceDef) { p.Items[0].TimeSpan = "peak" },
		"no input price":          func(p *PriceDef) { p.Items = []Item{p.Items[3]} },
		"no output price":         func(p *PriceDef) { p.Items = p.Items[:3] },
		"cache write as output":   func(p *PriceDef) { p.Items[3].Cache = "write" },
		"output with a cache hit": func(p *PriceDef) { p.Items[3].Cache = "hit" },
		"input only with a cache": func(p *PriceDef) { p.Items = []Item{p.Items[1], p.Items[3]} },
	}
	for name, mutate := range cases {
		p := assistantDef()
		if name == "model without assistant" {
			p.Assistant = ""
		}
		mutate(&p)
		if err := validate(&p); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: got %v, want ErrInvalid", name, err)
		}
	}
	// an ordinary definition may not name a model
	p := validDef()
	p.Model = "x"
	if err := validate(&p); !errors.Is(err, ErrInvalid) {
		t.Errorf("a model on an ordinary price: %v", err)
	}
}

func TestAssistantPricesAreReadFromTheItems(t *testing.T) {
	ok := assistantDef()
	_ = validate(&ok)
	ordinary := validDef()
	_ = validate(&ordinary)
	got := assistantPricesOf([]PriceDef{ordinary, ok})
	if len(got) != 1 {
		t.Fatalf("only the assistant price counts: %+v", got)
	}
	want := AssistantPrice{Assistant: "codex", Model: "model-x", Input: 2.5, CachedInput: 0.25, Output: 10, CacheWrite: 3}
	if got[0] != want {
		t.Fatalf("got %+v, want %+v", got[0], want)
	}
}
