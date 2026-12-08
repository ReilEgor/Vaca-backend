package usecase

import (
	"context"
	"fmt"
	"log/slog"

	outPkg "github.com/ReilEgor/Vaca/pkg"
	"github.com/ReilEgor/Vaca/services/SearchService/internal/domain"
)

type SearchInteractor struct {
	logger *slog.Logger
	repo   domain.SearchRepository
}

func NewSearchUsecase(repo domain.SearchRepository) *SearchInteractor {
	return &SearchInteractor{
		logger: slog.With(slog.String("component", "search_uc")),
		repo:   repo,
	}
}

func (u *SearchInteractor) SetVacancies(ctx context.Context, vacancies outPkg.ScrapeResult) error {
	u.logger.Debug("SetVacancies")
	err := u.repo.SetVacancies(ctx, vacancies)
	if err != nil {
		return err
	}
	return nil
}

// IndexCatalog adds or replaces the given vacancies of the catalog.
func (u *SearchInteractor) IndexCatalog(ctx context.Context, documents []domain.CatalogDocument) error {
	if err := u.repo.IndexCatalog(ctx, documents); err != nil {
		return fmt.Errorf("index catalog: %w", err)
	}
	return nil
}

// SearchCatalog returns the identifiers of the matching vacancies, the best first.
func (u *SearchInteractor) SearchCatalog(ctx context.Context, query string, limit int) ([]int64, error) {
	ids, err := u.repo.SearchCatalog(ctx, query, limit)
	if err != nil {
		return nil, fmt.Errorf("search catalog: %w", err)
	}
	return ids, nil
}

func (u *SearchInteractor) GetVacancies(ctx context.Context, filter outPkg.VacancyFilter) ([]*outPkg.Vacancy, error) {
	u.logger.Debug("GetVacancies")
	vacancies, err := u.repo.GetVacancies(ctx, filter)
	if err != nil {
		return nil, err
	}
	return vacancies, nil
}
