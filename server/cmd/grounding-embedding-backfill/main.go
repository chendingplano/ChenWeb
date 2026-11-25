// Command grounding-embedding-backfill embeds the knowledge-base objects, keyword
// concepts and ontology terms that the Product Review "Resolve Ungrounded" search
// matches by meaning. Objects are stored in kb.object_nodes.embedding; concepts
// and terms in kb.grounding_embeddings. It talks straight to the project
// database, so it needs no logged-in session.
//
// Usage (run under mise so PG_* / EMBEDDING_MODEL_NAME / SEARCH_SEMANTIC_ENABLED
// are set, and from inside the repo so .models.toml resolves):
//
//	mise exec -- go run ./server/cmd/grounding-embedding-backfill                  # fill missing
//	mise exec -- go run ./server/cmd/grounding-embedding-backfill --reembed-all    # rebuild every vector
//	mise exec -- go run ./server/cmd/grounding-embedding-backfill --kinds term     # one kind
package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"

	_ "github.com/lib/pq"

	docprocessing "github.com/chendingplano/deepdoc/server/api/doc-processing"
	productreviews "github.com/chendingplano/deepdoc/server/api/product-reviews"
)

func main() {
	log.SetFlags(0)
	kinds := flag.String("kinds", "object,concept,term", "comma-separated kinds to embed")
	reembed := flag.Bool("reembed-all", false, "re-embed every row, not just the ones with no vector")
	limit := flag.Int("limit", 0, "rows per kind (0 = all)")
	workers := flag.Int("workers", 4, "concurrent embedding calls")
	flag.Parse()

	db := connect()
	defer db.Close()
	failed := 0
	for _, kind := range strings.Split(*kinds, ",") {
		kind = strings.TrimSpace(kind)
		res, err := productreviews.BackfillGroundingEmbeddings(context.Background(), db, docprocessing.EmbedSearchQuery, kind, *reembed, *limit, *workers)
		if err != nil {
			log.Fatalf("%s: %v", kind, err)
		}
		fmt.Printf("%s: scanned=%d embedded=%d failed=%d remaining=%d\n", kind, res.Scanned, res.Embedded, res.Failed, res.Remaining)
		failed += res.Failed
	}
	if failed > 0 {
		os.Exit(1)
	}
}

func connect() *sql.DB {
	dbName := os.Getenv("PG_DB_NAME")
	if dbName == "" {
		log.Fatal("PG_DB_NAME must be set")
	}
	user := "cding"
	for _, key := range []string{"PG_USER_NAME", "PG_USER"} {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			user = v
			break
		}
	}
	host, port := os.Getenv("PG_HOST"), os.Getenv("PG_PORT")
	if host == "" {
		host = "/tmp"
	}
	if port == "" {
		port = "5432"
	}
	db, err := sql.Open("postgres", fmt.Sprintf("host=%s port=%s user=%s dbname=%s sslmode=disable", host, port, user, dbName))
	if err != nil || db.Ping() != nil {
		log.Fatalf("connect to %s failed", dbName)
	}
	fmt.Printf("connected to %s\n", dbName)
	return db
}
