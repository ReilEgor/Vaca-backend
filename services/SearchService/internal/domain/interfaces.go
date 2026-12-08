package domain

import (
	"context"

	outPkg "github.com/ReilEgor/Vaca/pkg"
	search "github.com/ReilEgor/Vaca/services/SearchService/api/proto/gen/elastic"
)

//go:generate mockery --name SearchRepository --output ../mocks/domain --outpkg domain --case=underscore
type SearchRepository interface {
	SetVacancies(ctx context.Context, vacancies outPkg.ScrapeResult) error
	GetVacancies(ctx context.Context, filter outPkg.VacancyFilter) ([]*outPkg.Vacancy, error)
	CatalogSearch
}

type SearchUsecase interface {
	SetVacancies(ctx context.Context, vacancies outPkg.ScrapeResult) error
	GetVacancies(ctx context.Context, filter outPkg.VacancyFilter) ([]*outPkg.Vacancy, error)
	CatalogSearch
}

// CatalogDocument is a vacancy of the catalog of DataProcessorService as it is searched.
type CatalogDocument struct {
	ID           int64    `json:"-"`
	Title        string   `json:"title"`
	Company      string   `json:"company"`
	Location     string   `json:"location"`
	Description  string   `json:"description"`
	Requirements string   `json:"requirements"`
	About        string   `json:"about"`
	Skills       []string `json:"skills"`
}

// CatalogSearch is the full-text search of the catalog. It returns identifiers only: the catalog keeps
// the data, the moderation status and the filters.
type CatalogSearch interface {
	IndexCatalog(ctx context.Context, documents []CatalogDocument) error
	SearchCatalog(ctx context.Context, query string, limit int) ([]int64, error)
}

type SearchHandler interface {
	SetVacancies(ctx context.Context, req *search.SetVacanciesRequest) (*search.SetVacanciesResponse, error)
	GetVacancies(ctx context.Context, req *search.GetVacanciesRequest) (*search.GetVacanciesResponse, error)
}
