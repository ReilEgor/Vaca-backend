package sections

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// The HTML variant is covered by the parser tests of the DOU scraper.
func TestSplitText(t *testing.T) {
	desc, reqs, company := SplitText(`Ми шукаємо розробника.
Обов’язки
- будувати сервіси
Вимоги
• Go
• SQL
Буде плюсом
Kafka
Що ми пропонуємо
Віддалену роботу`)

	assert.Equal(t, "Ми шукаємо розробника.\nОбов’язки\n• будувати сервіси", desc)
	assert.Equal(t, "• Go\n• SQL\nБуде плюсом\nKafka", reqs)
	assert.Equal(t, "Віддалену роботу", company)
}

func TestSplitTextLongerRequirementsTitles(t *testing.T) {
	for _, title := range []string{"🎯 What we’re looking for", "Наші очікування від кандидата", "WHO WE ARE LOOKING FOR 😎"} {
		_, reqs, _ := SplitText("Intro\n" + title + "\nGo")
		assert.Equal(t, "Go", reqs, title)
	}
	for _, line := range []string{"досвід роботи, вимоги клієнтів", "ми шукаємо людину далі", "Ensure games meet licensing requirements."} {
		desc, reqs, _ := SplitText(line + "\nGo")
		assert.Empty(t, reqs, line)
		assert.Equal(t, line+"\nGo", desc)
	}
}
