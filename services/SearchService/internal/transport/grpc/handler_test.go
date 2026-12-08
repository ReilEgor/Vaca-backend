package grpc

import (
	"context"
	"testing"

	search "github.com/ReilEgor/Vaca/services/SearchService/api/proto/gen/elastic"
)

// A run that found nothing is sent without a result; it used to crash the service.
func TestSetVacanciesWithoutResult(t *testing.T) {
	h := NewSearchHandler(nil)
	for _, req := range []*search.SetVacanciesRequest{{}, {Result: &search.ScrapeResult{TaskId: "x"}}} {
		if _, err := h.SetVacancies(context.Background(), req); err != nil {
			t.Fatalf("SetVacancies(%v) = %v, want no error", req, err)
		}
	}
}
