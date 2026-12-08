package catalog

import (
	"math"
	"slices"
	"strings"
)

// Weights of the parts of a match. The technologies decide most of it.
const (
	weightSkills     = 60
	weightExperience = 15
	weightSalary     = 15
	weightLocation   = 10

	// unknownShare is given when the vacancy does not say: neither for nor against.
	unknownShare = 0.5
	// overqualified and underqualified are the shares for a level one step away.
	overqualified  = 0.75
	underqualified = 0.4
)

// Candidate is what the profile of a user says (FR-8); empty fields are not compared.
type Candidate struct {
	Skills []string
	Level  string
	City   string
	// Format is the work format the candidate wants: remote, hybrid, office or any (empty).
	Format string
	// Salary is the expected monthly salary in US dollars.
	Salary int
}

// NewCandidate brings the free text of a profile to the terms the vacancies use.
func NewCandidate(stack, experience, location string, salary int) Candidate {
	c := Candidate{Level: Level(experience), City: City(location), Salary: max(salary, 0)}
	if c.City == "" {
		c.City = strings.TrimSpace(location)
	}
	for _, name := range strings.Split(stack, ",") {
		if name = canonicalSkill(name); name != "" && !slices.Contains(c.Skills, name) {
			c.Skills = append(c.Skills, name)
		}
	}
	return c
}

// canonicalSkill turns "golang" or "k8s" into the name the vacancies are tagged with. Unlike in a
// vacancy text, here "go" can only mean the language.
func canonicalSkill(name string) string {
	name = strings.TrimSpace(name)
	lower := strings.ToLower(name)
	switch lower {
	case "go":
		return "Go"
	case ".net", "dotnet":
		return ".NET"
	}
	for canonical, aliases := range skillDictionary {
		if strings.EqualFold(canonical, name) || slices.Contains(aliases, lower) {
			return canonical
		}
	}
	return name
}

// Prefer sets the wanted work format; an unknown value means any.
func (c Candidate) Prefer(format string) Candidate {
	switch format = strings.ToLower(strings.TrimSpace(format)); format {
	case FormatRemote, FormatHybrid, FormatOffice:
		c.Format = format
	default:
		c.Format = ""
	}
	return c
}

// Empty reports whether there is nothing to compare with.
func (c Candidate) Empty() bool {
	return len(c.Skills) == 0 && c.Level == "" && c.City == "" && c.Format == "" && c.Salary == 0
}

// Match says how well a vacancy suits the candidate (FR-15).
type Match struct {
	// Percent is nil when the technologies cannot be compared: the candidate has some, the vacancy names none.
	Percent *int     `json:"percent"`
	Matched []string `json:"matched_skills"`
	Missing []string `json:"missing_skills"`
}

// Score compares the profile with the requirements of the vacancy. Only the parts the candidate has
// filled in take part, so the percent is relative to what is known about them.
func (c Candidate) Score(v Item) Match {
	m := Match{Matched: []string{}, Missing: []string{}}
	for _, skill := range v.Skills {
		if slices.ContainsFunc(c.Skills, func(own string) bool { return strings.EqualFold(own, skill) }) {
			m.Matched = append(m.Matched, skill)
		} else {
			m.Missing = append(m.Missing, skill)
		}
	}

	// Without this a vacancy that says nothing would outrank one that shares some of the technologies.
	if len(c.Skills) > 0 && len(v.Skills) == 0 {
		return m
	}

	var got, total float64
	add := func(weight, share float64) {
		got += weight * share
		total += weight
	}
	if len(c.Skills) > 0 {
		add(weightSkills, float64(len(m.Matched))/float64(len(v.Skills)))
	}
	if c.Level != "" {
		add(weightExperience, levelShare(c.Level, v.Experience))
	}
	if c.Salary > 0 {
		add(weightSalary, c.salaryShare(v))
	}
	if c.City != "" || c.Format != "" {
		add(weightLocation, c.placeShare(v))
	}
	if total > 0 {
		percent := int(math.Round(got / total * 100))
		m.Percent = &percent
	}
	return m
}

func levelShare(own, wanted string) float64 {
	levels := []string{LevelJunior, LevelMiddle, LevelSenior, LevelLead}
	have, need := slices.Index(levels, own), slices.Index(levels, wanted)
	switch {
	case need < 0:
		return unknownShare
	case have == need:
		return 1
	case have == need+1:
		return overqualified
	case have == need-1:
		return underqualified
	default:
		return 0
	}
}

func (c Candidate) salaryShare(v Item) float64 {
	offered := max(v.SalaryMin, v.SalaryMax)
	if offered == 0 {
		return unknownShare
	}
	return min(float64(offered)/float64(c.Salary), 1)
}

// placeShare compares where and how the job is done. The work format is part of the place: a remote job
// suits any city, and someone who wants to work remotely is not helped by an office in their city.
func (c Candidate) placeShare(v Item) float64 {
	switch {
	case c.Format == "":
		return c.locationShare(v)
	case c.Format == FormatRemote || c.City == "":
		return c.formatShare(v)
	default:
		return c.locationShare(v) * c.formatShare(v)
	}
}

// formatShare is full for the wanted format, none for an office job when remote work is wanted and half
// otherwise: a hybrid or remote job is a compromise for the others.
func (c Candidate) formatShare(v Item) float64 {
	switch {
	case v.WorkFormat == c.Format:
		return 1
	case c.Format == FormatRemote && v.WorkFormat == FormatOffice:
		return 0
	default:
		return unknownShare
	}
}

func (c Candidate) locationShare(v Item) float64 {
	switch {
	case v.WorkFormat == FormatRemote:
		return 1
	case v.Location == "":
		return unknownShare
	case strings.Contains(strings.ToLower(v.Location), strings.ToLower(c.City)) || City(v.Location) == c.City:
		return 1
	default:
		return 0
	}
}

// rank orders the vacancies by the match; those without a percent come last.
func (m Match) rank() int {
	if m.Percent == nil {
		return -1
	}
	return *m.Percent
}

// annotate adds the match to the vacancies.
func (c Candidate) annotate(items []Item) {
	if c.Empty() {
		return
	}
	for i := range items {
		m := c.Score(items[i])
		items[i].Match = &m
	}
}
