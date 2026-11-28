// Command main runs the Djinni scraper.
package main

import (
	"github.com/ReilEgor/Vaca/scraperkit/app"
	"github.com/ReilEgor/Vaca/scraperkit/runner"

	"github.com/ReilEgor/Vaca/services/DjinniScraper/internal/djinni"
)

func main() {
	source := app.Source{Name: "djinni.co", URL: "https://djinni.co", BaseURL: djinni.BaseURL, Queue: "djinni_tasks"}
	app.Main(source, func(limits app.Limits) runner.Site {
		return djinni.NewSite(limits.Options, limits.MaxVacancies)
	})
}
