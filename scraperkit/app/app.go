// Package app is the common body of a scraper service: configuration, registration, tasks and schedule.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/joho/godotenv"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	outPkg "github.com/ReilEgor/Vaca/pkg"
	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/ReilEgor/Vaca/scraperkit/broker"
	"github.com/ReilEgor/Vaca/scraperkit/fetch"
	"github.com/ReilEgor/Vaca/scraperkit/runner"
	"github.com/ReilEgor/Vaca/scraperkit/stateclient"
)

const (
	metricsAddress = ":8080"
	retryDelay     = 2 * time.Second
	defaultMax     = 100
)

// Source describes the site a service reads.
type Source struct {
	// Name is the host of the source; tasks arrive with the routing key "scraper.<name>".
	Name    string
	URL     string
	BaseURL string
	Queue   string
}

// Limits tell the site how much to read and how fast.
type Limits struct {
	fetch.Options
	// MaxVacancies is how many of the newest offers one run reads.
	MaxVacancies int
}

// Main runs the service and ends the process with a failure code when it cannot work.
func Main(source Source, site func(Limits) runner.Site) {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if err := godotenv.Load(); err != nil {
		slog.Warn("no .env file found, using system environment variables")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, source, site)
	stop()
	if err != nil {
		slog.Error("the scraper stopped", slog.Any("error", err))
		os.Exit(1)
	}
}

// run reads RABBIT_URL, STATE_SERVICE_ADDRESS, SCRAPE_INTERVAL, SCRAPE_QUERIES, SCRAPE_MAX_VACANCIES
// and SCRAPE_PAGE_DELAY.
func run(ctx context.Context, source Source, site func(Limits) runner.Site) (err error) {
	conn, err := amqp.Dial(os.Getenv("RABBIT_URL"))
	if err != nil {
		return fmt.Errorf("connect to rabbitmq: %w", err)
	}
	defer func() {
		if closeErr := conn.Close(); closeErr != nil && !errors.Is(closeErr, amqp.ErrClosed) {
			slog.Warn("closing rabbitmq failed", slog.Any("error", closeErr))
		}
	}()
	ch, err := conn.Channel()
	if err != nil {
		return fmt.Errorf("open channel: %w", err)
	}

	err = stateclient.Register(ctx, os.Getenv("STATE_SERVICE_ADDRESS"),
		outPkg.Source{ID: uuid.New(), Name: source.Name, URL: source.URL})
	if err != nil {
		return fmt.Errorf("announce the scraper: %w", err)
	}

	limits := Limits{
		Options: fetch.Options{
			BaseURL: source.BaseURL, PageDelay: duration("SCRAPE_PAGE_DELAY", time.Second), RetryDelay: retryDelay,
		},
		MaxVacancies: number("SCRAPE_MAX_VACANCIES", defaultMax),
	}
	scraper := runner.New(source.Name, site(limits), broker.NewPublisher(ch, outPkg.RabbitMQVacancyQueue))

	go serveMetrics()
	go scraper.Schedule(ctx, duration("SCRAPE_INTERVAL", 0), runner.ParseQueries(os.Getenv("SCRAPE_QUERIES")))

	binding := broker.Binding{
		Queue: source.Queue, RoutingKey: "scraper." + source.Name, Exchange: outPkg.RabbitMQExchangeName,
	}
	if err := broker.Listen(ctx, ch, binding, scraper); err != nil {
		return fmt.Errorf("listen for tasks: %w", err)
	}
	return nil
}

func serveMetrics() {
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.Handler())
	server := &http.Server{Addr: metricsAddress, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	if err := server.ListenAndServe(); err != nil {
		slog.Error("prometheus server failed", slog.Any("error", err))
	}
}

func duration(key string, fallback time.Duration) time.Duration {
	raw := os.Getenv(key)
	if raw == "" {
		return fallback
	}
	value, err := time.ParseDuration(raw)
	if err != nil {
		slog.Warn("invalid duration, using the default", slog.String("variable", key), slog.Any("error", err))
		return fallback
	}
	return value
}

func number(key string, fallback int) int {
	raw := os.Getenv(key)
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value <= 0 {
		slog.Warn("invalid number, using the default", slog.String("variable", key))
		return fallback
	}
	return value
}
