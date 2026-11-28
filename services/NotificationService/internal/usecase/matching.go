package usecase

import (
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	outPkg "github.com/ReilEgor/Vaca/pkg"

	"github.com/ReilEgor/Vaca/services/NotificationService/internal/domain"
)

const dailyDeliveryHour = 9

// Matches reports whether a vacancy satisfies a filter: every word of the keyword occurs in the title,
// description or requirements, the location contains the requested one and, if a minimal salary is set,
// the salary of the vacancy is known and reaches it.
func Matches(f domain.Filter, v outPkg.Vacancy) bool {
	text := strings.ToLower(v.Title + " " + v.Description + " " + v.Requirements)
	words := strings.Fields(strings.ToLower(f.Keyword))
	if len(words) == 0 {
		return false
	}
	for _, w := range words {
		if !containsWord(text, w) {
			return false
		}
	}
	if f.Location != "" && !strings.Contains(strings.ToLower(v.Location), strings.ToLower(f.Location)) {
		return false
	}
	return f.MinSalary <= 0 || MaxSalary(v.Salary) >= f.MinSalary
}

// containsWord finds w bounded by non-alphanumeric characters, so "go" does not match "google".
func containsWord(text, w string) bool {
	for from := 0; ; {
		i := strings.Index(text[from:], w)
		if i < 0 {
			return false
		}
		start := from + i
		end := start + len(w)
		before := start == 0 || !isAlnum(lastRune(text[:start]))
		after := end == len(text) || !isAlnum(firstRune(text[end:]))
		if before && after {
			return true
		}
		from = start + 1
	}
}

func isAlnum(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

func firstRune(s string) rune {
	for _, r := range s {
		return r
	}
	return 0
}

func lastRune(s string) rune {
	r := []rune(s)
	if len(r) == 0 {
		return 0
	}
	return r[len(r)-1]
}

// MaxSalary extracts the highest number of a salary text such as "$3 000–4 000"; 0 means unknown.
// Spaces and commas between digit groups are treated as thousands separators.
func MaxSalary(s string) int {
	var best int
	var digits []rune
	runes := []rune(s)
	flush := func() {
		if n, err := strconv.Atoi(string(digits)); err == nil && n > best {
			best = n
		}
		digits = digits[:0]
	}
	for i, r := range runes {
		switch {
		case unicode.IsDigit(r):
			digits = append(digits, r)
		case len(digits) > 0 && isGroupSeparator(r) && isGroup(runes[i+1:]):
			// keep collecting the same number
		default:
			flush()
		}
	}
	flush()
	return best
}

func isGroupSeparator(r rune) bool { return r == ',' || unicode.IsSpace(r) }

// isGroup reports whether s starts with exactly three digits.
func isGroup(s []rune) bool {
	const group = 3
	if len(s) < group {
		return false
	}
	for _, r := range s[:group] {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return len(s) == group || !unicode.IsDigit(s[group])
}

// deliveryTime tells when a message may go out under the settings; ok is false when it must be dropped.
func deliveryTime(s domain.Settings, t domain.Type, now time.Time) (at time.Time, ok bool) {
	if !slices.Contains(s.Types, t) {
		return time.Time{}, false
	}
	at = now
	switch s.Frequency {
	case "hourly":
		at = now.Truncate(time.Hour).Add(time.Hour)
	case "daily":
		y, m, d := now.UTC().Date()
		at = time.Date(y, m, d, dailyDeliveryHour, 0, 0, 0, time.UTC)
		if !at.After(now) {
			at = at.AddDate(0, 0, 1)
		}
	}
	if s.Muted {
		if s.MutedUntil == nil {
			return time.Time{}, false // muted without a deadline
		}
		if s.MutedUntil.After(at) {
			at = *s.MutedUntil
		}
	}
	return at, true
}
