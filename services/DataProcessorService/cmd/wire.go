//go:build wireinject
// +build wireinject

package main

import (
	"context"
	"log/slog"

	"github.com/ReilEgor/Vaca/services/DataProcessorService/internal/broker/rabbitmq"
	"github.com/ReilEgor/Vaca/services/DataProcessorService/internal/config"
	"github.com/ReilEgor/Vaca/services/DataProcessorService/internal/domain"
	"github.com/ReilEgor/Vaca/services/DataProcessorService/internal/catalog"
	"github.com/ReilEgor/Vaca/services/DataProcessorService/internal/transport/searchClient"
	"github.com/ReilEgor/Vaca/services/DataProcessorService/internal/transport/stateClient"
	"github.com/ReilEgor/Vaca/services/DataProcessorService/internal/usecase"
	"github.com/google/wire"
)

var UsecaseSet = wire.NewSet(
	usecase.NewDataProcessorInteractor,
	wire.Bind(new(domain.DataProcessorUsecase), new(*usecase.DataProcessorInteractor)),
)

var BrokerSet = wire.NewSet(
	rabbitmq.NewRabbitMQConn,
	rabbitmq.NewRabbitMQChannel,
	rabbitmq.NewTaskSubscriber,
	rabbitmq.NewDataPublisher,
	wire.Bind(new(domain.DataPublisher), new(*rabbitmq.DataPublisher)),
	wire.Bind(new(domain.DataSubscriber), new(*rabbitmq.DataSubscriber)),
)

var RepositorySet = wire.NewSet(
	newPool,
	newRates,
	catalog.NewStore,
	wire.Bind(new(domain.VacancyRepository), new(*catalog.Store)),
)

var SearchClientSet = wire.NewSet(
	searchClient.NewSearchClient,
	wire.Bind(new(domain.SearchRepository), new(*searchClient.SearchClient)),
)

var StateClientSet = wire.NewSet(
	stateClient.NewStateClient,
	wire.Bind(new(domain.StateRepository), new(*stateClient.StateClient)),
)

type App struct {
	Logic      domain.DataProcessorUsecase
	Repository domain.VacancyRepository
	Subscriber domain.DataSubscriber
	SearchRepo domain.SearchRepository
	Catalog    *catalog.Store
}

func InitializeApp(
	ctx context.Context,
	dsn string,
	rabbitURL config.RabbitURL,
	qSubscriberName config.SubscriberQueueName,
	logger *slog.Logger,
	stateClientAddr config.StateClientAddr,
	searchClientAddr config.SearchClientAddr,
	qPublisherName config.PublisherQueueName,
) (*App, func(), error) {
	wire.Build(
		SearchClientSet,
		StateClientSet,
		RepositorySet,
		UsecaseSet,
		BrokerSet,
		wire.Struct(new(App), "*"),
	)
	return nil, nil, nil
}
