package catalog

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	outPkg "github.com/ReilEgor/Vaca/pkg"
)

var rates = Rates{UAHPerUSD: 40, EURToUSD: 1.1}

func TestCleanText(t *testing.T) {
	assert.Equal(t, "Go & SQL\nremote", CleanText("  <p>Go &amp;   SQL</p>\n\n<br/>remote "))
}

func TestParseSalary(t *testing.T) {
	for in, want := range map[string]Salary{
		"":                 {},
		"negotiable":       {},
		"$3000–4500":       {3000, 4500},
		"до 80 000 грн":    {2000, 2000},
		"4000 EUR":         {4400, 4400},
		"$5,000":           {5000, 5000},
		"13 salaries, 50$": {},
		// the forms jobs.dou.ua uses
		"$11700–16700": {11700, 16700},
		"від $1200":    {1200, 1200},
		"до $2600":     {2600, 2600},
	} {
		assert.Equal(t, want, ParseSalary(in, rates), in)
	}
}

func TestClassifiers(t *testing.T) {
	assert.Equal(t, []string{"C#", "C++", "Go", "Node.js"}, Skills("golang, C++ / C# and Node.js."))
	assert.Equal(t, []string{".NET"}, Skills("ASP.NET developer"))
	assert.Empty(t, Skills("our net profit is good"))
	assert.Equal(t, []string{"CI/CD", "CSS", "HTML", "REST API", "Spring"},
		Skills("HTML/CSS, Spring Boot, CI / CD and RESTful APIs"))
	assert.Empty(t, Skills("join us this spring and take a rest, we express our values"))
	for _, text := range []string{"Backend on Go", "Python/Go developer", "(Go)", "Go, gRPC", "GOLANG"} {
		assert.Contains(t, Skills(text), "Go", text)
	}
	for _, text := range []string{
		"a go/no-go decision", "Go/No-Go meeting", "Go-to-market strategy", "see how far we can go.",
		"first to go public", "Go to our website",
	} {
		assert.NotContains(t, Skills(text), "Go", text)
	}

	for title, want := range map[string]string{
		"Senior Go dev": LevelSenior, "Team Lead": LevelLead, "Middle QA": LevelMiddle,
		"Trainee": LevelJunior, "Developer": "",
	} {
		assert.Equal(t, want, Level(title), title)
	}
	assert.Equal(t, FormatRemote, WorkFormat("віддалено", ""))
	assert.Equal(t, FormatHybrid, WorkFormat("Київ, hybrid", ""))
	assert.Equal(t, FormatOffice, WorkFormat("Lviv", ""))
	assert.Empty(t, WorkFormat("", "dev"))
	assert.Equal(t, "Kyiv", City("Київ, Львів"))
	assert.Equal(t, "Lviv", City("Lviv or Kyiv"))
	assert.Empty(t, City("remote"))
	assert.Equal(t, "dou.ua", Source("https://jobs.dou.ua/companies/x/vacancies/1/"))
	assert.Empty(t, Source("::bad"))
}

func TestNormalize(t *testing.T) {
	v, ok := Normalize(outPkg.Vacancy{
		Title: " <b>Senior Golang</b> ", Company: "Acme", Location: "Київ", Salary: "$4000",
		Link: "https://jobs.dou.ua/v/1",
	}, rates)
	require.True(t, ok)
	assert.Equal(t, "Senior Golang", v.Title)
	assert.Equal(t, []string{"Go"}, v.Skills)
	assert.Equal(t, "Kyiv", v.City)
	assert.NotEmpty(t, v.DedupHash)
	assert.Equal(t, v.DedupHash, Hash("senior golang", "ACME", "київ"))
	assert.Empty(t, Hash("t", "", "l"), "no company, no content based deduplication")

	_, ok = Normalize(outPkg.Vacancy{Title: "x"}, rates)
	assert.False(t, ok)
	long, ok := Normalize(
		outPkg.Vacancy{Title: string(make([]rune, 0)) + "x", Link: "l", Salary: string(make([]byte, 300))},
		rates,
	)
	require.True(t, ok)
	assert.LessOrEqual(t, len([]rune(long.SalaryText)), maxSalaryRaw)
}

func TestCanonicalSkill(t *testing.T) {
	for in, want := range map[string]string{
		"golang": "Go", "go": "Go", " GO ": "Go", "k8s": "Kubernetes", "postgres": "PostgreSQL",
		"js": "JavaScript", "dotnet": ".NET", "Rust": "Rust", "something": "something", "": "",
	} {
		assert.Equal(t, want, CanonicalSkill(in), in)
	}
}
