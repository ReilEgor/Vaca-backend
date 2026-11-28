module github.com/ReilEgor/Vaca/services/DjinniScraper

go 1.25.0

require (
	github.com/PuerkitoBio/goquery v1.11.0
	github.com/ReilEgor/Vaca/pkg v0.0.0-20260203223439-869310cf3627
	github.com/ReilEgor/Vaca/scraperkit v0.0.0
	github.com/stretchr/testify v1.11.1
)

require (
	github.com/ReilEgor/Vaca/services/StateService v0.0.0-20260221184149-934a47c55987 // indirect
	github.com/andybalholm/cascadia v1.3.3 // indirect
	github.com/beorn7/perks v1.0.1 // indirect
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	github.com/davecgh/go-spew v1.1.1 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/joho/godotenv v1.5.1 // indirect
	github.com/munnerz/goautoneg v0.0.0-20191010083416-a7dc8b61c822 // indirect
	github.com/pmezard/go-difflib v1.0.0 // indirect
	github.com/prometheus/client_golang v1.23.2 // indirect
	github.com/prometheus/client_model v0.6.2 // indirect
	github.com/prometheus/common v0.66.1 // indirect
	github.com/prometheus/procfs v0.16.1 // indirect
	github.com/rabbitmq/amqp091-go v1.10.0 // indirect
	go.yaml.in/yaml/v2 v2.4.2 // indirect
	golang.org/x/net v0.49.0 // indirect
	golang.org/x/sys v0.40.0 // indirect
	golang.org/x/text v0.33.0 // indirect
	google.golang.org/genproto/googleapis/rpc v0.0.0-20251202230838-ff82c1b0f217 // indirect
	google.golang.org/grpc v1.79.1 // indirect
	google.golang.org/protobuf v1.36.11 // indirect
	gopkg.in/yaml.v3 v3.0.1 // indirect
)

replace github.com/ReilEgor/Vaca/pkg => ../../pkg

replace github.com/ReilEgor/Vaca/scraperkit => ../../scraperkit
