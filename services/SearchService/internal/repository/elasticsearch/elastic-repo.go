package elasticsearch

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	outPkg "github.com/ReilEgor/Vaca/pkg"
	"github.com/ReilEgor/Vaca/services/SearchService/internal/domain"
	elastic "github.com/elastic/go-elasticsearch/v8"
	"github.com/elastic/go-elasticsearch/v8/typedapi/types"
	"github.com/elastic/go-elasticsearch/v8/typedapi/types/enums/operator"
)

type ElasticRepository struct {
	client  *elastic.TypedClient
	logger  *slog.Logger
	catalog catalog
}

func NewElasticRepository(client *elastic.TypedClient) domain.SearchRepository {
	return &ElasticRepository{client: client, logger: slog.With(slog.String("component", "elasticRepository"))}
}

func (e *ElasticRepository) SetVacancies(ctx context.Context, vacancies outPkg.ScrapeResult) error {
	err := e.indexBatch(ctx, vacancies)
	return err
}

func (e *ElasticRepository) GetVacancies(ctx context.Context, filter outPkg.VacancyFilter) ([]*outPkg.Vacancy, error) {
	vacancies, err := e.search(ctx, filter)
	return vacancies, err
}

func (e *ElasticRepository) index(ctx context.Context, v outPkg.Vacancy, taskID string) error {
	document := struct {
		TaskID       string `json:"task_id"`
		Title        string `json:"title"`
		Company      string `json:"company"`
		Location     string `json:"location"`
		Salary       string `json:"salary"`
		Description  string `json:"description"`
		About        string `json:"about"`
		Requirements string `json:"requirements"`
		Link         string `json:"link"`
	}{
		TaskID:       taskID,
		Title:        v.Title,
		Company:      v.Company,
		Location:     v.Location,
		Salary:       v.Salary,
		Description:  v.Description,
		About:        v.About,
		Requirements: v.Requirements,
		Link:         v.Link,
	}
	_, err := e.client.Index("vacancies").
		Id(taskID).
		Request(document).
		Do(ctx)
	if err != nil {
		return err
	}
	return nil
}

func (e *ElasticRepository) indexBatch(ctx context.Context, vacancies outPkg.ScrapeResult) error {
	if len(vacancies.Vacancies) == 0 {
		e.logger.Info("no vacancies to index, skipping bulk request", slog.String("task_id", vacancies.TaskID.String()))
		return nil
	}
	bulk := e.client.Bulk().Index("vacancies")

	for _, v := range vacancies.Vacancies {
		doc := struct {
			TaskID       string `json:"task_id"`
			Title        string `json:"title"`
			Company      string `json:"company"`
			Location     string `json:"location"`
			Salary       string `json:"salary"`
			Description  string `json:"description"`
			About        string `json:"about"`
			Requirements string `json:"requirements"`
			Link         string `json:"link"`
		}{
			TaskID:       vacancies.TaskID.String(),
			Title:        v.Title,
			Company:      v.Company,
			Location:     v.Location,
			Salary:       v.Salary,
			Description:  v.Description,
			About:        v.About,
			Requirements: v.Requirements,
			Link:         v.Link,
		}

		err := bulk.IndexOp(types.IndexOperation{Id_: &v.Link}, doc)
		if err != nil {
			e.logger.Error("failed to add vacancy to bulk operation",
				slog.String("url", v.Link),
				slog.Any("err", err))
			continue
		}
	}

	res, err := bulk.Do(ctx)
	if err != nil {
		e.logger.Info(domain.FailedBulkRequest.Error(), slog.Any("error", err))
		return fmt.Errorf("%w:%v", domain.FailedBulkRequest, err)
	}

	if res.Errors {
		e.logger.Warn("bulk operation finished with some errors")
	}

	e.logger.Debug("successfully indexed batch of vacancies",
		slog.Int("count", len(vacancies.Vacancies)),
		slog.String("task_id", vacancies.TaskID.String()))

	return nil
}

func (e *ElasticRepository) search(ctx context.Context, filter outPkg.VacancyFilter) ([]*outPkg.Vacancy, error) {
	var mustConditions []types.Query

	if filter.Query != "" {
		mustConditions = append(mustConditions, types.Query{
			Match: map[string]types.MatchQuery{
				"description": {
					Query:     filter.Query,
					Operator:  &operator.And,
					Fuzziness: "AUTO",
				},
			},
		})
	}

	if filter.Location != "" {
		mustConditions = append(mustConditions, types.Query{
			Match: map[string]types.MatchQuery{
				"location": {
					Query:     filter.Location,
					Fuzziness: "AUTO",
				},
			},
		})
	}

	searchQuery := &types.Query{
		Bool: &types.BoolQuery{
			Must: mustConditions,
		},
	}

	res, err := e.client.Search().
		Index("vacancies").
		Query(searchQuery).
		From(filter.Offset).
		Size(filter.Limit).
		Do(ctx)
	if err != nil {
		return nil, fmt.Errorf("search error: %w", err)
	}

	return e.mapHitsToVacancies(res.Hits.Hits), nil
}

func (e *ElasticRepository) mapHitsToVacancies(hits []types.Hit) []*outPkg.Vacancy {
	vacancies := make([]*outPkg.Vacancy, 0, len(hits))

	for _, hit := range hits {
		v := new(outPkg.Vacancy)
		if err := json.Unmarshal(hit.Source_, v); err != nil {
			e.logger.Error("unmarshal error", slog.Any("error", err))
			continue
		}

		vacancies = append(vacancies, v)
	}
	return vacancies
}
