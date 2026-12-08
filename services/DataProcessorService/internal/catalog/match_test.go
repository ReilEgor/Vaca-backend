package catalog

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNewCandidate(t *testing.T) {
	c := NewCandidate("golang, go, k8s , Postgres,.net, Figma,", "Senior developer", "м. Київ", 4000)

	assert.Equal(t, []string{"Go", "Kubernetes", "PostgreSQL", ".NET", "Figma"}, c.Skills)
	assert.Equal(t, LevelSenior, c.Level)
	assert.Equal(t, "Kyiv", c.City)
	assert.Equal(t, 4000, c.Salary)
	assert.False(t, c.Empty())

	assert.True(t, NewCandidate(" , ", "3 years", "", -1).Empty(), "nothing comparable")
	assert.Equal(t, "Berlin", NewCandidate("", "", " Berlin ", 0).City, "an unknown city is kept as written")
}

func TestScore(t *testing.T) {
	me := NewCandidate("Go, Docker", "middle", "Lviv", 3000)
	vacancy := Item{
		Skills: []string{"Docker", "Go"}, Experience: LevelMiddle, Location: "Львів", SalaryMax: 3500,
	}

	full := me.Score(vacancy)
	assert.Equal(t, 100, full.rank())
	assert.Equal(t, []string{"Docker", "Go"}, full.Matched)
	assert.Empty(t, full.Missing)

	// half of the skills: 30 of 60, the rest is a full match
	vacancy.Skills = []string{"Go", "Kafka"}
	half := me.Score(vacancy)
	assert.Equal(t, 70, half.rank())
	assert.Equal(t, []string{"Kafka"}, half.Missing)

	// nothing in common
	none := me.Score(Item{
		Skills: []string{"PHP"}, Experience: LevelLead, Location: "Kyiv", WorkFormat: FormatOffice, SalaryMax: 1500,
	})
	assert.Equal(t, 8, none.rank(), "only half of the expected salary")

	// the technologies cannot be compared: no percent, and the vacancy ranks below any match
	assert.Nil(t, me.Score(Item{Experience: LevelMiddle, Location: "Львів"}).Percent)
	assert.Less(t, me.Score(Item{}).rank(), none.rank())

	// a profile without technologies compares the rest, and the vacancy that says nothing gets half
	assert.Equal(t, 50, NewCandidate("", "middle", "Lviv", 3000).Score(Item{}).rank())

	// remote work suits any city
	assert.Equal(t, 100, NewCandidate("", "", "Lviv", 0).Score(Item{WorkFormat: FormatRemote, Location: "USA"}).rank())

	// parts the profile leaves empty do not count against the vacancy
	assert.Equal(t, 100, NewCandidate("go", "", "", 0).Score(Item{Skills: []string{"Go"}}).rank())

	assert.InEpsilon(t, overqualified, levelShare(LevelSenior, LevelMiddle), 1e-9)
	assert.InEpsilon(t, underqualified, levelShare(LevelMiddle, LevelSenior), 1e-9)
	assert.Zero(t, levelShare(LevelJunior, LevelSenior))
}

func TestAnnotate(t *testing.T) {
	items := []Item{{Skills: []string{"Go"}}}
	Candidate{}.annotate(items)
	assert.Nil(t, items[0].Match, "an empty profile gives no percent")

	NewCandidate("Go", "", "", 0).annotate(items)
	assert.Equal(t, 100, items[0].Match.rank())
}

func TestWorkFormat(t *testing.T) {
	remote := Item{WorkFormat: FormatRemote, Location: "Remote"}
	kyivOffice := Item{WorkFormat: FormatOffice, Location: "Київ"}
	kyivHybrid := Item{WorkFormat: FormatHybrid, Location: "Київ"}
	lvivOffice := Item{WorkFormat: FormatOffice, Location: "Львів"}

	wantsRemote := NewCandidate("", "", "Київ", 0).Prefer("Remote")
	assert.Equal(t, 100, wantsRemote.Score(remote).rank())
	assert.Equal(t, 50, wantsRemote.Score(kyivHybrid).rank())
	assert.Equal(t, 0, wantsRemote.Score(kyivOffice).rank(), "an office in the own city is not remote work")

	wantsOffice := NewCandidate("", "", "Київ", 0).Prefer("office")
	assert.Equal(t, 100, wantsOffice.Score(kyivOffice).rank())
	assert.Equal(t, 50, wantsOffice.Score(kyivHybrid).rank())
	assert.Equal(t, 50, wantsOffice.Score(remote).rank())
	assert.Equal(t, 0, wantsOffice.Score(lvivOffice).rank())

	anyCity := Candidate{}.Prefer("hybrid")
	assert.False(t, anyCity.Empty())
	assert.Equal(t, 100, anyCity.Score(kyivHybrid).rank(), "without a city only the format counts")
	assert.Equal(t, 50, anyCity.Score(lvivOffice).rank())
	assert.Empty(t, Candidate{}.Prefer("sometimes").Format, "an unknown format means any")
}
