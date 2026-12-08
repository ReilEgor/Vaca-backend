// Package catalog owns the vacancy table: normalization, deduplication, history, moderation and analytics.
package catalog

import (
	"crypto/sha256"
	"encoding/hex"
	"html"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	outPkg "github.com/ReilEgor/Vaca/pkg"
)

const (
	maxShortText = 255
	maxSalaryRaw = 100
	// minMonthlyUSD and maxMonthlyUSD drop numbers that are obviously not a monthly salary.
	minMonthlyUSD = 100
	maxMonthlyUSD = 100_000
)

var (
	tagPattern   = regexp.MustCompile(`<[^>]*>`)
	spacePattern = regexp.MustCompile(`[ \t\x{00a0}]+`)
	// goPattern is the language name with a capital letter that is not a part of a compound word.
	goPattern     = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_-])Go(?:$|[^\p{L}\p{N}_-])`)
	goIdiom       = regexp.MustCompile(`(?i)\bgo\s*/\s*no[- ]?go\b|\bgo to\b`)
	dotNetPattern = regexp.MustCompile(`(?i)\.net\b|\bdotnet\b`)
	amountPattern = regexp.MustCompile(`\d{1,3}(?:[ ,\x{00a0}]\d{3})+|\d+`)
)

// Rates converts salaries to one currency so they can be compared.
type Rates struct {
	UAHPerUSD float64
	EURToUSD  float64
}

// CleanText strips markup and entities and collapses spaces, keeping line breaks.
func CleanText(s string) string {
	s = html.UnescapeString(tagPattern.ReplaceAllString(s, " "))
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if line = strings.TrimSpace(spacePattern.ReplaceAllString(line, " ")); line != "" {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// Salary is a monthly range in US dollars; zeros mean unknown.
type Salary struct {
	Min int
	Max int
}

// ParseSalary reads texts such as "$3000–4500", "до 80 000 грн" or "4000 EUR".
func ParseSalary(s string, rates Rates) Salary {
	lower := strings.ToLower(s)
	rate := 1.0
	switch {
	case strings.Contains(lower, "грн") || strings.Contains(lower, "uah") || strings.Contains(lower, "₴"):
		rate = 1 / rates.UAHPerUSD
	case strings.Contains(lower, "eur") || strings.Contains(lower, "€"):
		rate = rates.EURToUSD
	}
	var values []int
	for _, m := range amountPattern.FindAllString(s, -1) {
		digits := strings.Map(func(r rune) rune {
			if unicode.IsDigit(r) {
				return r
			}
			return -1
		}, m)
		n, err := strconv.Atoi(digits)
		if err != nil {
			continue
		}
		usd := int(float64(n) * rate)
		if usd >= minMonthlyUSD && usd <= maxMonthlyUSD {
			values = append(values, usd)
		}
	}
	if len(values) == 0 {
		return Salary{}
	}
	return Salary{Min: slices.Min(values), Max: slices.Max(values)}
}

// words splits a text into lower-case tokens, keeping the characters of names like c++, c# and node.js.
func words(text string) map[string]bool {
	fields := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("+#.", r)
	})
	set := make(map[string]bool, len(fields))
	for _, f := range fields {
		set[strings.Trim(f, ".")] = true
	}
	return set
}

// skillDictionary maps a canonical skill to the tokens that name it.
var skillDictionary = map[string][]string{
	"Go":         {"golang"},
	"Java":       {"java"},
	"Kotlin":     {"kotlin"},
	"Python":     {"python"},
	"JavaScript": {"javascript", "js"},
	"TypeScript": {"typescript"},
	"React":      {"react", "react.js"},
	"Angular":    {"angular"},
	"Vue":        {"vue", "vue.js"},
	"Node.js":    {"node.js", "nodejs"},
	"C++":        {"c++"},
	"C#":         {"c#"},
	"PHP":        {"php"},
	"Ruby":       {"ruby"},
	"Rust":       {"rust"},
	"Swift":      {"swift"},
	"SQL":        {"sql"},
	"PostgreSQL": {"postgresql", "postgres"},
	"MySQL":      {"mysql"},
	"MongoDB":    {"mongodb"},
	"Redis":      {"redis"},
	"Kafka":      {"kafka"},
	"RabbitMQ":   {"rabbitmq"},
	"Docker":     {"docker"},
	"Kubernetes": {"kubernetes", "k8s"},
	"AWS":        {"aws"},
	"Azure":      {"azure"},
	"GCP":        {"gcp"},
	"Linux":      {"linux"},
	"gRPC":       {"grpc"},
	"GraphQL":    {"graphql"},
	"Terraform":  {"terraform"},
	"HTML": {
		"html",
		"html5",
	},
	"CSS":            {"css", "css3"},
	"Sass":           {"sass", "scss"},
	"Tailwind":       {"tailwind", "tailwindcss"},
	"jQuery":         {"jquery"},
	"Next.js":        {"next.js", "nextjs"},
	"Nuxt":           {"nuxt", "nuxt.js"},
	"Svelte":         {"svelte"},
	"NestJS":         {"nestjs", "nest.js"},
	"Django":         {"django"},
	"Flask":          {"flask"},
	"FastAPI":        {"fastapi"},
	"Laravel":        {"laravel"},
	"Symfony":        {"symfony"},
	"WordPress":      {"wordpress"},
	"Scala":          {"scala"},
	"Android":        {"android"},
	"iOS":            {"ios"},
	"Flutter":        {"flutter"},
	"Dart":           {"dart"},
	"Git":            {"git", "github", "gitlab"},
	"Jenkins":        {"jenkins"},
	"Ansible":        {"ansible"},
	"Nginx":          {"nginx"},
	"Prometheus":     {"prometheus"},
	"Grafana":        {"grafana"},
	"Bash":           {"bash"},
	"PowerShell":     {"powershell"},
	"Elasticsearch":  {"elasticsearch"},
	"ClickHouse":     {"clickhouse"},
	"Oracle":         {"oracle"},
	"MSSQL":          {"mssql"},
	"DynamoDB":       {"dynamodb"},
	"Firebase":       {"firebase"},
	"Hadoop":         {"hadoop"},
	"Airflow":        {"airflow"},
	"Pandas":         {"pandas"},
	"PyTorch":        {"pytorch"},
	"TensorFlow":     {"tensorflow"},
	"Selenium":       {"selenium"},
	"Cypress":        {"cypress"},
	"Playwright":     {"playwright"},
	"Postman":        {"postman"},
	"Jira":           {"jira"},
	"Figma":          {"figma"},
	"Photoshop":      {"photoshop"},
	"Salesforce":     {"salesforce"},
	"SAP":            {"sap"},
	"1C":             {"1c", "1с"}, // the second spelling has a Cyrillic letter
	"Spring":         {"springboot"},
	"CI/CD":          {},
	"REST API":       {},
	"Windows Server": {},
}

// skillPhrases finds the names that are written in several words, or whose single word means too much.
var skillPhrases = map[string]*regexp.Regexp{
	"Spring":         regexp.MustCompile(`(?i)\bspring[\s-]+(boot|framework|mvc|cloud|data|security)\b`),
	"CI/CD":          regexp.MustCompile(`(?i)\bci\s*/\s*cd\b`),
	"REST API":       regexp.MustCompile(`(?i)\brest(ful)?[\s-]+apis?\b`),
	"Windows Server": regexp.MustCompile(`(?i)\bwindows[\s-]+server\b`),
}

// CanonicalSkill returns the name under which the vacancies store a technology: "golang" and "go" become
// "Go". An unknown name is returned as it is.
func CanonicalSkill(name string) string {
	key := strings.ToLower(strings.TrimSpace(name))
	if key == "" {
		return ""
	}
	for canonical, aliases := range skillDictionary {
		if strings.ToLower(canonical) == key || slices.Contains(aliases, key) {
			return canonical
		}
	}
	if key == ".net" || key == "dotnet" {
		return ".NET"
	}
	return strings.TrimSpace(name)
}

// vacancySkills reads the technologies from the texts of a vacancy.
func vacancySkills(title, requirements, description string) []string {
	return Skills(title + "\n" + requirements + "\n" + description)
}

// Skills returns the known technologies mentioned in the text, sorted.
func Skills(text string) []string {
	tokens := words(text)
	out := []string{}
	for name, aliases := range skillDictionary {
		phrase := skillPhrases[name]
		if slices.ContainsFunc(aliases, func(a string) bool { return tokens[a] }) ||
			(phrase != nil && phrase.MatchString(text)) {
			out = append(out, name)
		}
	}
	// "go" and "net" are ordinary English words, so these names are matched as written.
	if !slices.Contains(out, "Go") && goPattern.MatchString(goIdiom.ReplaceAllString(text, " ")) {
		out = append(out, "Go")
	}
	if dotNetPattern.MatchString(text) {
		out = append(out, ".NET")
	}
	slices.Sort(out)
	return out
}

// Experience levels.
const (
	LevelJunior = "junior"
	LevelMiddle = "middle"
	LevelSenior = "senior"
	LevelLead   = "lead"
)

// Level guesses the seniority from the title; an empty string means unknown.
func Level(title string) string {
	t := words(title)
	for _, c := range []struct {
		level string
		marks []string
	}{
		{LevelLead, []string{"lead", "principal", "architect", "head", "тімлід"}},
		{LevelSenior, []string{"senior", "sr"}},
		{LevelMiddle, []string{"middle", "mid"}},
		{LevelJunior, []string{"junior", "jr", "trainee", "intern"}},
	} {
		if slices.ContainsFunc(c.marks, func(m string) bool { return t[m] }) {
			return c.level
		}
	}
	return ""
}

// Work formats.
const (
	FormatRemote = "remote"
	FormatHybrid = "hybrid"
	FormatOffice = "office"
)

// WorkFormat guesses how the job is done from the location and title.
func WorkFormat(location, title string) string {
	text := strings.ToLower(location + " " + title)
	switch {
	case strings.Contains(text, "hybrid") || strings.Contains(text, "гібрид"):
		return FormatHybrid
	case strings.Contains(text, "remote") || strings.Contains(text, "віддален"):
		return FormatRemote
	case strings.TrimSpace(location) != "":
		return FormatOffice
	default:
		return ""
	}
}

var cityNames = []struct {
	city    string
	aliases []string
}{
	{"Kyiv", []string{"київ", "киев", "kyiv", "kiev"}},
	{"Lviv", []string{"львів", "львов", "lviv"}},
	{"Kharkiv", []string{"харків", "харьков", "kharkiv"}},
	{"Dnipro", []string{"дніпро", "днепр", "dnipro"}},
	{"Odesa", []string{"одеса", "одесса", "odesa", "odessa"}},
	{"Vinnytsia", []string{"вінниця", "vinnytsia"}},
	{"Ivano-Frankivsk", []string{"івано-франківськ", "ivano-frankivsk"}},
	{"Rivne", []string{"рівне", "rivne"}},
	{"Ternopil", []string{"тернопіль", "ternopil"}},
	{"Lutsk", []string{"луцьк", "lutsk"}},
	{"Uzhhorod", []string{"ужгород", "uzhhorod"}},
	{"Chernivtsi", []string{"чернівці", "chernivtsi"}},
	{"Khmelnytskyi", []string{"хмельницький", "khmelnytskyi"}},
	{"Zhytomyr", []string{"житомир", "zhytomyr"}},
	{"Poltava", []string{"полтава", "poltava"}},
	{"Cherkasy", []string{"черкаси", "cherkasy"}},
	{"Zaporizhzhia", []string{"запоріжжя", "zaporizhzhia"}},
	{"Mykolaiv", []string{"миколаїв", "mykolaiv"}},
}

// City returns the canonical name of the first known city of a location, for the IT hub comparison.
func City(location string) string {
	lower := strings.ToLower(location)
	best, bestAt := "", len(lower)
	for _, c := range cityNames {
		for _, alias := range c.aliases {
			if i := strings.Index(lower, alias); i >= 0 && i < bestAt {
				best, bestAt = c.city, i
			}
		}
	}
	return best
}

// Source is the host of the vacancy link without "www." and "jobs.".
func Source(link string) string {
	u, err := url.Parse(link)
	if err != nil {
		return ""
	}
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	return strings.TrimPrefix(host, "jobs.")
}

// Vacancy is a normalized record.
type Vacancy struct {
	Title        string
	Company      string
	Location     string
	SalaryText   string
	Description  string
	Requirements string
	About        string
	URL          string

	Source     string
	City       string
	Salary     Salary
	Experience string
	WorkFormat string
	Skills     []string
	DedupHash  string
}

// Normalize cleans a scraped vacancy and derives the structured fields. ok is false for records without
// a title or a link, which cannot be shown or opened (missing data is skipped, ТЗ 4.1.4.4).
func Normalize(v outPkg.Vacancy, rates Rates) (n Vacancy, ok bool) {
	n = Vacancy{
		Title:        truncate(CleanText(v.Title), maxShortText),
		Company:      truncate(CleanText(v.Company), maxShortText),
		Location:     truncate(CleanText(v.Location), maxShortText),
		SalaryText:   truncate(CleanText(v.Salary), maxSalaryRaw),
		Description:  CleanText(v.Description),
		Requirements: CleanText(v.Requirements),
		About:        CleanText(v.About),
		URL:          strings.TrimSpace(v.Link),
	}
	if n.Title == "" || n.URL == "" {
		return n, false
	}
	n.Source = Source(n.URL)
	n.City = City(n.Location)
	n.Salary = ParseSalary(n.SalaryText, rates)
	n.Experience = Level(n.Title)
	n.WorkFormat = WorkFormat(n.Location, n.Title)
	n.Skills = vacancySkills(n.Title, n.Requirements, n.Description)
	n.DedupHash = Hash(n.Title, n.Company, n.Location)
	return n, true
}

// Hash identifies the same offer published under different links. Without a company it is empty,
// because the title alone is not enough to call two offers the same.
func Hash(title, company, location string) string {
	if company == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(strings.ToLower(strings.Join(
		[]string{strings.TrimSpace(title), strings.TrimSpace(company), strings.TrimSpace(location)}, "\x00"))))
	return hex.EncodeToString(sum[:])
}
