package kbhandler

import (
	"context"

	"github.com/chendingplano/shared/go/api/idmanager"
)

const crawlJobIDSequence = "crawl_job"

type crawlIDManager interface {
	Provision(context.Context, idmanager.Sequence) error
	Next(context.Context, string) (int64, error)
}

// allocateCrawlJobID uses the shared ID manager so the ID can be used across tables.
func allocateCrawlJobID(ctx context.Context, ids crawlIDManager) (int64, error) {
	if err := ids.Provision(ctx, idmanager.Sequence{Name: crawlJobIDSequence, Desc: "SemOS crawl jobs"}); err != nil {
		return 0, err
	}
	return ids.Next(ctx, crawlJobIDSequence)
}
