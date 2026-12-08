package elasticsearch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/elastic/go-elasticsearch/v8/typedapi/types"

	"github.com/ReilEgor/Vaca/services/SearchService/internal/domain"
)

// catalogIndex holds the vacancies of the catalog. A change of the mapping needs a new name: the catalog
// fills a new index by itself, because DataProcessorService indexes every vacancy when it starts.
const catalogIndex = "catalog_v1"

// maxCatalogHits is the most identifiers one search returns (the default result window of Elasticsearch).
const maxCatalogHits = 10000

// synonyms are names of the same technology or role. They apply to the query only, so a change needs no
// new index: a search for "golang" finds the vacancies that say "Go", and the other way round.
var synonyms = []string{
	"golang, go",
	"javascript, js",
	"typescript, ts",
	"kubernetes, k8s",
	"postgresql, postgres, psql",
	"node.js, nodejs, node",
	"react, react.js, reactjs",
	"vue, vue.js, vuejs",
	"next.js, nextjs",
	"dotnet, .net",
	"python, py",
	"rabbitmq, rabbit",
	"elasticsearch, elastic",
	"qa, quality assurance, tester, тестувальник",
	"ml, machine learning",
	"ai, artificial intelligence",
	"devops, dev ops",
	"frontend, front end, фронтенд",
	"backend, back end, бекенд",
	"fullstack, full stack",
	"aws, amazon web services",
	"gcp, google cloud",
	"senior, sr",
	"junior, jr",
	"developer, розробник, програміст",
	"remote, віддалено, дистанційно",
}

// catalogSettings: the words are lower-cased, freed from accents and reduced to their stem (light English
// stemming: "developers" finds "developer"). The search analyzer also expands the synonyms.
func catalogSettings() map[string]any {
	text := map[string]any{"type": "text", "analyzer": "vaca_text", "search_analyzer": "vaca_search"}
	return map[string]any{
		"settings": map[string]any{
			"analysis": map[string]any{
				"filter": map[string]any{
					"vaca_synonyms": map[string]any{"type": "synonym_graph", "synonyms": synonyms},
					"vaca_stemmer":  map[string]any{"type": "stemmer", "language": "light_english"},
				},
				"analyzer": map[string]any{
					"vaca_text": map[string]any{
						"tokenizer": "standard", "filter": []string{"lowercase", "asciifolding", "vaca_stemmer"},
					},
					"vaca_search": map[string]any{
						"tokenizer": "standard",
						"filter":    []string{"lowercase", "asciifolding", "vaca_synonyms", "vaca_stemmer"},
					},
				},
			},
		},
		"mappings": map[string]any{
			"properties": map[string]any{
				"title": text, "company": text, "location": text, "description": text,
				"requirements": text, "about": text, "skills": text,
			},
		},
	}
}

// catalogFields are searched with these weights: the title and the technologies tell the most.
var catalogFields = []string{"title^3", "skills^3", "company^2", "requirements", "description", "about", "location"}

// catalogQuery matches all the words of the query, each in any field, with synonyms. A second, fuzzy
// clause forgives a typo ("pyton"); it reads the query without synonyms, because Elasticsearch cannot
// combine fuzziness with a multi-word synonym.
func catalogQuery(query string, limit int) map[string]any {
	return map[string]any{
		"size":    limit,
		"_source": false,
		"query": map[string]any{
			"bool": map[string]any{
				"should": []any{
					map[string]any{"multi_match": map[string]any{
						"query": query, "type": "cross_fields", "operator": "and", "fields": catalogFields,
					}},
					map[string]any{"multi_match": map[string]any{
						"query": query, "type": "best_fields", "operator": "and", "fuzziness": "AUTO",
						"prefix_length": 1, "analyzer": "vaca_text", "fields": catalogFields,
					}},
				},
				"minimum_should_match": 1,
			},
		},
	}
}

// catalog creates the index once.
type catalog struct {
	mu    sync.Mutex
	ready bool
}

func (e *ElasticRepository) ensureCatalog(ctx context.Context) error {
	e.catalog.mu.Lock()
	defer e.catalog.mu.Unlock()
	if e.catalog.ready {
		return nil
	}
	exists, err := e.client.Indices.Exists(catalogIndex).Do(ctx)
	if err != nil {
		return fmt.Errorf("check the catalog index: %w", err)
	}
	if !exists {
		body, marshalErr := json.Marshal(catalogSettings())
		if marshalErr != nil {
			return fmt.Errorf("marshal the catalog index: %w", marshalErr)
		}
		_, err = e.client.Indices.Create(catalogIndex).Raw(strings.NewReader(string(body))).Do(ctx)
		if err != nil && !alreadyExists(err) {
			return fmt.Errorf("create the catalog index: %w", err)
		}
		e.logger.Info("created the catalog index", "index", catalogIndex)
	}
	e.catalog.ready = true
	return nil
}

// alreadyExists tells that another replica created the index first.
func alreadyExists(err error) bool {
	var esErr *types.ElasticsearchError
	return errors.As(err, &esErr) && esErr.ErrorCause.Type == "resource_already_exists_exception"
}

// IndexCatalog implements domain.CatalogSearch.
func (e *ElasticRepository) IndexCatalog(ctx context.Context, documents []domain.CatalogDocument) error {
	if len(documents) == 0 {
		return nil
	}
	if err := e.ensureCatalog(ctx); err != nil {
		return err
	}
	bulk := e.client.Bulk().Index(catalogIndex)
	for _, d := range documents {
		id := strconv.FormatInt(d.ID, 10)
		if err := bulk.IndexOp(types.IndexOperation{Id_: &id}, d); err != nil {
			return fmt.Errorf("add vacancy %d to the bulk request: %w", d.ID, err)
		}
	}
	res, err := bulk.Do(ctx)
	if err != nil {
		return fmt.Errorf("%w: %w", domain.FailedBulkRequest, err)
	}
	if res.Errors {
		for _, item := range res.Items {
			for _, op := range item {
				if op.Error != nil {
					return fmt.Errorf("%w: %s", domain.FailedBulkRequest, *op.Error.Reason)
				}
			}
		}
		return domain.FailedBulkRequest
	}
	return nil
}

// SearchCatalog implements domain.CatalogSearch.
func (e *ElasticRepository) SearchCatalog(ctx context.Context, query string, limit int) ([]int64, error) {
	if err := e.ensureCatalog(ctx); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > maxCatalogHits {
		limit = maxCatalogHits
	}
	body, err := json.Marshal(catalogQuery(query, limit))
	if err != nil {
		return nil, fmt.Errorf("marshal the catalog query: %w", err)
	}
	res, err := e.client.Search().Index(catalogIndex).Raw(strings.NewReader(string(body))).Do(ctx)
	if err != nil {
		return nil, fmt.Errorf("search the catalog: %w", err)
	}
	ids := make([]int64, 0, len(res.Hits.Hits))
	for _, hit := range res.Hits.Hits {
		if hit.Id_ == nil {
			continue
		}
		id, parseErr := strconv.ParseInt(*hit.Id_, 10, 64)
		if parseErr != nil {
			continue
		}
		ids = append(ids, id)
	}
	return ids, nil
}
