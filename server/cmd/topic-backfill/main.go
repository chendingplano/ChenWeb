// Command topic-backfill previews one document's missing labels or applies a reviewed preview.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"os"

	docprocessing "github.com/chendingplano/deepdoc/server/api/doc-processing"
	"github.com/chendingplano/deepdoc/server/cmd/config"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/databaseutil"
	"github.com/chendingplano/shared/go/api/loggerutil"
)

func main() {
	id := flag.Int64("record-id", 0, "document to process")
	output := flag.String("preview", "", "new private preview file")
	input := flag.String("apply", "", "reviewed preview file")
	limit := flag.Int("limit", 20, "maximum passages to preview")
	flag.Parse()
	if *id <= 0 || (*output == "") == (*input == "") || *limit <= 0 {
		flag.Usage()
		os.Exit(2)
	}
	logger := loggerutil.CreateDefaultLogger("20261212-843")
	ctx := context.WithValue(context.Background(), ApiTypes.CallFlowKey, "topic-backfill")
	err := config.LoadConfig(ctx, logger, "config.toml")
	if err == nil {
		err = databaseutil.InitDB(ctx, ApiTypes.CommonConfig)
	}
	if err == nil {
		var owner string
		err = ApiTypes.ProjectDBHandle.QueryRowContext(ctx, `SELECT user_id FROM kb.inputs WHERE id=$1 AND btrim(user_id)<>''`, *id).Scan(&owner)
		ctx = docprocessing.WithLLMUserID(ctx, owner)
	}
	var items []docprocessing.TopicPreview
	if err == nil && *output != "" {
		items, err = docprocessing.PreviewTopicLabels(ctx, *id, *limit)
		if err == nil {
			var f *os.File
			f, err = os.OpenFile(*output, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if err == nil {
				err = json.NewEncoder(f).Encode(items)
				if closeErr := f.Close(); err == nil {
					err = closeErr
				}
			}
		}
	} else if err == nil {
		var data []byte
		data, err = os.ReadFile(*input)
		if err == nil {
			err = json.Unmarshal(data, &items)
		}
		if err == nil {
			err = docprocessing.ApplyTopicLabels(ctx, *id, items, logger)
		}
	}
	if err != nil {
		logger.Error("Topic backfill failed (MID-20261212-62)", "loc", "MID-20261212-62", "error", err)
		os.Exit(1)
	}
	logger.Info("Topic backfill completed (MID-20261212-65)", "loc", "MID-20261212-65", "record_id", *id, "preview", *output != "", "items", len(items))
}
