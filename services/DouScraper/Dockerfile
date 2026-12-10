FROM golang:1.25-alpine AS builder

WORKDIR /app

COPY services/DouScraper/go.mod ./services/DouScraper/

COPY pkg/go.mod pkg/go.sum ./pkg/
COPY scraperkit/go.mod scraperkit/go.sum ./scraperkit/

WORKDIR /app/services/DouScraper
RUN go mod download

WORKDIR /app
COPY . .

RUN go build -o /dou_scraper-app ./services/DouScraper/cmd

FROM alpine:3.22

RUN apk --no-cache add ca-certificates tzdata && adduser -D -u 10001 app
WORKDIR /app
COPY --from=builder /dou_scraper-app .
USER app
CMD ["./dou_scraper-app"]