package searchClient

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	outPkg "github.com/ReilEgor/Vaca/pkg"
	"github.com/ReilEgor/Vaca/services/DataProcessorService/internal/catalog"
	"github.com/ReilEgor/Vaca/services/DataProcessorService/internal/config"
	elastic "github.com/ReilEgor/Vaca/services/SearchService/api/proto/gen/elastic"
	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

// matchTimeout keeps a slow index from holding the search page: the catalog then searches by itself.
const matchTimeout = 2 * time.Second

type SearchClient struct {
	client elastic.SearchServiceClient
	logger *slog.Logger
}

func NewSearchClient(addr config.SearchClientAddr) *SearchClient {
	conn, err := grpc.NewClient(string(addr), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil
	}
	logger := slog.With(slog.String("component", "redisStatusRepository"))
	client := elastic.NewSearchServiceClient(conn)
	return &SearchClient{client: client, logger: logger}
}

func mapModelToProto(vacancies *outPkg.ScrapeResult) *elastic.ScrapeResult {
	resultVac := make([]*elastic.Vacancy, len(vacancies.Vacancies))
	for i, v := range vacancies.Vacancies {
		resultVac[i] = &elastic.Vacancy{
			Id:           v.ID.String(),
			Title:        v.Title,
			Description:  v.Description,
			Link:         v.Link,
			Company:      v.Company,
			Salary:       v.Salary,
			Location:     v.Location,
			Requirements: v.Requirements,
			About:        v.About,
		}
	}
	if len(resultVac) > 0 {
		return &elastic.ScrapeResult{
			TaskId:    resultVac[0].Id,
			Vacancies: resultVac,
		}
	}

	return nil
}

func mapProtoToModel(vacancies []*elastic.Vacancy) []*outPkg.Vacancy {
	resultVac := make([]*outPkg.Vacancy, len(vacancies))
	for i, v := range vacancies {
		id, err := uuid.Parse(v.Id)
		if err != nil {
			return nil
		}
		resultVac[i] = &outPkg.Vacancy{
			ID:           id,
			Title:        v.Title,
			Description:  v.Description,
			Link:         v.Link,
			Company:      v.Company,
			Salary:       v.Salary,
			Location:     v.Location,
			Requirements: v.Requirements,
			About:        v.About,
		}
	}
	if len(resultVac) > 0 {
		return resultVac
	}

	return nil
}

func (c *SearchClient) SetVacancies(ctx context.Context, vacancies outPkg.ScrapeResult) error {
	req := elastic.SetVacanciesRequest{
		Result: mapModelToProto(&vacancies),
	}
	_, err := c.client.SetVacancies(ctx, &req)
	if err != nil {
		return err
	}
	return nil
}

// Index implements catalog.Searcher.
func (c *SearchClient) Index(ctx context.Context, documents []catalog.SearchDocument) error {
	req := &elastic.IndexCatalogRequest{Documents: make([]*elastic.CatalogDocument, 0, len(documents))}
	for _, d := range documents {
		req.Documents = append(req.Documents, &elastic.CatalogDocument{
			Id: d.ID, Title: d.Title, Company: d.Company, Location: d.Location, Description: d.Description,
			Requirements: d.Requirements, About: d.About, Skills: d.Skills,
		})
	}
	if _, err := c.client.IndexCatalog(ctx, req); err != nil {
		return fmt.Errorf("index catalog: %w", err)
	}
	return nil
}

// Match implements catalog.Searcher.
func (c *SearchClient) Match(ctx context.Context, query string, limit int) ([]int64, error) {
	ctx, cancel := context.WithTimeout(ctx, matchTimeout)
	defer cancel()
	resp, err := c.client.SearchCatalog(ctx, &elastic.SearchCatalogRequest{Query: query, Limit: int32(limit)}) //nolint:gosec // the catalog limits it.
	if err != nil {
		return nil, fmt.Errorf("search catalog: %w", err)
	}
	return resp.GetIds(), nil
}

func (c *SearchClient) GetVacancies(ctx context.Context, filter outPkg.VacancyFilter) ([]*outPkg.Vacancy, error) {
	req := elastic.GetVacanciesRequest{
		Filter: &elastic.VacancyFilter{
			Query:        filter.Query,
			Location:     filter.Location,
			Requirements: filter.Requirements,
			Limit:        int32(filter.Limit),
			Offset:       int32(filter.Offset),
		},
	}
	resp, err := c.client.GetVacancies(ctx, &req)
	if err != nil {
		return nil, err
	}
	if resp == nil {
		return nil, nil
	}
	vacancies := mapProtoToModel(resp.Vacancies)
	return vacancies, nil
}
