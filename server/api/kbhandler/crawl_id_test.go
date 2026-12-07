package kbhandler

import (
	"context"
	"errors"
	"testing"

	"github.com/chendingplano/shared/go/api/idmanager"
)

type crawlTestIDs struct {
	provisionErr, nextErr error
	sequence              string
}

func (f *crawlTestIDs) Provision(_ context.Context, seq idmanager.Sequence) error {
	f.sequence = seq.Name
	return f.provisionErr
}
func (f *crawlTestIDs) Next(_ context.Context, name string) (int64, error) {
	if name != f.sequence {
		return 0, errors.New("wrong sequence")
	}
	return 38, f.nextErr
}

func TestAllocateCrawlJobID(t *testing.T) {
	fake := &crawlTestIDs{}
	id, err := allocateCrawlJobID(context.Background(), fake)
	if err != nil || id != 38 || fake.sequence != "crawl_job" {
		t.Fatalf("id=%d sequence=%q err=%v", id, fake.sequence, err)
	}
	fake.provisionErr = errors.New("unavailable")
	if _, err := allocateCrawlJobID(context.Background(), fake); err == nil {
		t.Fatal("ignored provision failure")
	}
}
