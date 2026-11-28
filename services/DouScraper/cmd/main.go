// Command main runs the DOU scraper.
package main

import (
	"github.com/ReilEgor/Vaca/scraperkit/app"
	"github.com/ReilEgor/Vaca/scraperkit/runner"

	"github.com/ReilEgor/Vaca/services/DouScraper/internal/dou"
)

func main() {
	source := app.Source{Name: "dou.ua", URL: "https://dou.ua", BaseURL: dou.BaseURL, Queue: "dou_tasks"}
	app.Main(source, func(limits app.Limits) runner.Site {
		return dou.NewSite(limits.Options, limits.MaxVacancies)
	})
}
