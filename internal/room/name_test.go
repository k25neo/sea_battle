package room

import "testing"

func TestSanitizeName(t *testing.T) {
	cases := []struct{ in, want string }{
		{"Владимир Журавлев", "Владимир Журавлев"}, // имя из Telegram — с пробелом
		{"  Иван   Петров  ", "Иван Петров"},       // схлопнули и обрезали
		{"Фёдор\tСкуратов", "Фёдор Скуратов"},      // табуляция → пробел, «ё» жива
		{"Alice O'Connor", "Alice OConnor"},        // апостроф вырезается
		{"ваня1337", "ваня1337"},
		{"🤖🤖🤖", "Игрок"}, // один мусор → нейтральное имя
		{"   ", "Игрок"}, // только пробелы
		{"ОченьДлинноеИмяКотороеНеПоместитсяВЛимит", "ОченьДлинноеИмяКотороеНе"}, // 24 руны
	}
	for _, c := range cases {
		if got := sanitizeName(c.in); got != c.want {
			t.Errorf("sanitizeName(%q) = %q, ждал %q", c.in, got, c.want)
		}
	}
}
