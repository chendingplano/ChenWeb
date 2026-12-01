package priceshandler

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"os"
	"strings"
	"testing"

	_ "github.com/lib/pq"
)

// TestAssistantPriceAgainstPostgres runs Save, List and AssistantPrices on the real tables. It runs
// only with PRICES_TEST_PG=1 and the database given by the standard PG* variables; it makes
// definitions of its own and removes them.
func TestAssistantPriceAgainstPostgres(t *testing.T) {
	if os.Getenv("PRICES_TEST_PG") != "1" {
		t.Skip("PRICES_TEST_PG=1 not set")
	}
	db, err := sql.Open("postgres", "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ctx := context.Background()
	if err := db.PingContext(ctx); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	suffix := hex.EncodeToString(b)
	model := "it-model-" + suffix
	t.Cleanup(func() {
		_, _ = db.Exec(`DELETE FROM public.price_defs WHERE price_def_name LIKE $1`, "it-price-"+suffix+"%")
	})

	def := assistantDef()
	def.PriceDefName, def.Model = "it-price-"+suffix, model
	id, err := Save(ctx, db, 0, def)
	if err != nil {
		t.Fatal(err)
	}
	prices, err := AssistantPrices(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, p := range prices {
		if p.Model == model {
			found = true
			if p.Assistant != "codex" || p.Input != 2.5 || p.CachedInput != 0.25 || p.CacheWrite != 3 || p.Output != 10 {
				t.Fatalf("price read back wrongly: %+v", p)
			}
		}
	}
	if !found {
		t.Fatal("the assistant price is not listed")
	}

	// one price for each assistant and model, whatever the case of the model name
	other := assistantDef()
	other.PriceDefName, other.Model = "it-price-"+suffix+"-b", strings.ToUpper(model)
	if _, err := Save(ctx, db, 0, other); err == nil || !strings.Contains(err.Error(), "price_defs_assistant_model_unique") {
		t.Fatalf("a second price for the same model must be refused by the table: %v", err)
	}
	// another assistant may use the same model name
	other.Assistant = "claude-code"
	if _, err := Save(ctx, db, 0, other); err != nil {
		t.Fatalf("the same model name under another assistant: %v", err)
	}
	// an edit keeps one definition and changes the price
	def.Items[0].Value = "4"
	if _, err := Save(ctx, db, id, def); err != nil {
		t.Fatal(err)
	}
	prices, _ = AssistantPrices(ctx, db)
	for _, p := range prices {
		if p.Model == model && p.Assistant == "codex" && p.Input != 4 {
			t.Fatalf("the edit did not change the price: %+v", p)
		}
	}
}
