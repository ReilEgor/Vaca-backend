package dou

import (
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"
	"github.com/ReilEgor/Vaca/scraperkit/fetch"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func document(t *testing.T, page string) *goquery.Document {
	t.Helper()
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(page))
	require.NoError(t, err)
	return doc
}

// The markup below repeats the structure of jobs.dou.ua with invented content.
const listPage = `<h1>2 вакансії</h1><div id="vacancyListId"><ul class="lt">
<li class="l-vacancy __hot">
	<div class="date">27 листопада</div>
	<div class="title">
		<a class="vt" href="https://jobs.dou.ua/companies/acme/vacancies/1/"
			>Go Developer</a>&nbsp;<strong>в&nbsp;<a class="company"
			href="https://jobs.dou.ua/companies/acme/vacancies/"><img alt="" src="x.png">&nbsp;Acme</a></strong>
		<span class="salary">$2500–3000</span>
		<span class="cities bi bi-geo-alt-fill"> Київ, віддалено</span>
	</div>
	<div class="sh-info">
		Short text.
	</div>
</li>
<li class="l-vacancy"><div class="title"><a class="vt" href="/companies/b/vacancies/2/">QA</a></div></li>
</ul><div class="more-btn"><a>Більше вакансій</a></div></div>
<script>window.CSRF_TOKEN = "token-1"
window.XHR_VS_URL = "https://jobs.dou.ua/vacancies/xhr-load/?category=Golang";</script>`

func TestParseList(t *testing.T) {
	list := ParseList(document(t, listPage), listPage)

	require.Len(t, list.Cards, 2)
	assert.Equal(t, Card{
		Title: "Go Developer", Link: "https://jobs.dou.ua/companies/acme/vacancies/1/", Company: "Acme",
		Salary: "$2500–3000", Location: "Київ, віддалено", Summary: "Short text.",
	}, list.Cards[0])
	assert.Empty(t, list.Cards[1].Salary)
	assert.Equal(t, "token-1", list.Token)
	assert.Equal(t, "https://jobs.dou.ua/vacancies/xhr-load/?category=Golang", list.MoreURL)
	assert.True(t, list.HasMore)
}

func TestParseDetail(t *testing.T) {
	tests := map[string]struct {
		body                  string
		description, reqs, ab string
	}{
		"bold paragraphs as headings": {
			body: `<p>Intro.</p><p><b>Обов'язки:</b></p><ul><li>build</li></ul>
				<p><b>Вимоги:</b></p><ul><li>Go</li><li><strong>SQL</strong></li></ul>
				<p><b>Умови:</b></p><p>Remote work.</p>`,
			description: "Intro.\nОбов'язки:\n• build",
			reqs:        "• Go\n• SQL",
			ab:          "Remote work.",
		},
		"sub-headings stay inside a section opened by an h-tag": {
			body: `<h3>Requirements (Must Have)</h3><p><strong>Backend:</strong></p><p>Java 21</p>
				<h3>Responsibilities</h3><p>Ship.</p>`,
			description: "Responsibilities\nShip.",
			reqs:        "Backend:\nJava 21",
		},
		"lines separated by br": {
			body:        `<p>Intro<br>Requirements:<br>- Go<br></p><p><b>Nice to have:</b></p><p>Rust</p>`,
			description: "Intro\nNice to have:\nRust",
			reqs:        "- Go",
		},
		"known headings without any markup": {
			body: `<p>Requirements</p><p>Go and SQL.</p><p>What we offer</p><p>Remote work, benefits.</p>`,
			reqs: "Go and SQL.",
			ab:   "Remote work, benefits.",
		},
		"emoji around a bold heading": {
			body: `<p>🛠️ <b>What We’re Looking For</b></p><p>Go.</p>`,
			reqs: "Go.",
		},
		"no headings at all": {
			body:        `<p>Just a <strong>long</strong> text about the requirements of life.</p>`,
			description: "Just a long text about the requirements of life.",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			page := `<div class="l-vacancy __hot"><h1 class="g-h2">Go Developer</h1><div class="sh-info">
				<span class="place"> Львів, віддалено</span><span class="salary">від&nbsp;$1200</span></div>
				<div class="b-typo vacancy-section">` + tt.body + `</div></div>`

			d := ParseDetail(document(t, page))

			assert.Equal(t, "Go Developer", d.Title)
			assert.Equal(t, "від $1200", d.Salary)
			assert.Equal(t, "Львів, віддалено", d.Location)
			assert.Equal(t, tt.description, d.Description)
			assert.Equal(t, tt.reqs, d.Requirements)
			assert.Equal(t, tt.ab, d.About)
		})
	}
}

func TestResolveKeepsToTheSource(t *testing.T) {
	client, err := NewClient(fetch.Options{}, nil)
	require.NoError(t, err)

	link, err := client.Resolve("/companies/a/vacancies/1/?from=list#x", false)
	require.NoError(t, err)
	assert.Equal(t, "https://jobs.dou.ua/companies/a/vacancies/1/", link)

	for _, foreign := range []string{"https://evil.example/1", "http://jobs.dou.ua/1", "//evil.example/1"} {
		_, err := client.Resolve(foreign, false)
		require.ErrorIs(t, err, fetch.ErrForeignHost, foreign)
	}
	assert.Equal(t, "https://jobs.dou.ua/vacancies/", client.SearchURL(nil))
	assert.Equal(
		t,
		"https://jobs.dou.ua/vacancies/?search=c%2B%2B+developer",
		client.SearchURL([]string{"c++", "developer"}),
	)
}
