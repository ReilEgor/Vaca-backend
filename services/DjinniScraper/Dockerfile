FROM golang:1.25-alpine AS builder

WORKDIR /app

COPY services/DjinniScraper/go.mod ./services/DjinniScraper/

COPY pkg/go.mod pkg/go.sum ./pkg/
COPY scraperkit/go.mod scraperkit/go.sum ./scraperkit/

WORKDIR /app/services/DjinniScraper
RUN go mod download

WORKDIR /app
COPY . .

RUN go build -o /djinni_scraper-app ./services/DjinniScraper/cmd

FROM alpine:3.22

RUN apk --no-cache add ca-certificates tzdata && adduser -D -u 10001 app
WORKDIR /app
COPY --from=builder /djinni_scraper-app .
USER app
CMD ["./djinni_scraper-app"]