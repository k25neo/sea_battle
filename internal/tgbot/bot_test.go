package tgbot

import (
	"strings"
	"testing"
)

func TestInlineResults(t *testing.T) {
	b := New("t", "", "sea_battle")
	rooms := []RoomBrief{{Code: "ABC23", Host: "А"}, {Code: "ZZ99K", Host: "Б"}}

	// Зарегистрированная игра — нативные карточки со списком ожидающих + общий вход.
	got := b.inlineResults("", rooms)
	if len(got) != 3 {
		t.Fatalf("пустой запрос: ждал 3 результата, получил %d", len(got))
	}
	for _, r := range got {
		if r["type"] != "game" || r["game_short_name"] != "sea_battle" {
			t.Fatalf("не нативная карточка: %+v", r)
		}
	}
	// Тап по кнопке несёт код комнаты в data.
	rm, _ := got[0]["reply_markup"].(map[string]any)
	row := rm["inline_keyboard"].([][]map[string]any)[0]
	if row[0]["data"] != "ABC23" {
		t.Errorf("в кнопке нет кода комнаты: %+v", row[0])
	}

	// Код комнаты — точечный вызов.
	got = b.inlineResults(" abc23 ", rooms)
	if len(got) != 1 || got[0]["type"] != "game" {
		t.Fatalf("по коду: %+v", got)
	}

	// Мусор/чужие слова — пусто (Telegram покажет «ничего не найдено»).
	if got := b.inlineResults("привет", rooms); got != nil {
		t.Errorf("на мусор ждал nil, получил %+v", got)
	}
	if got := b.inlineResults("AB", rooms); got != nil {
		t.Errorf("короткий код должен давать nil")
	}
	// Коды с I/O/0/1 в нашем алфавите не встречаются — не принимаем.
	if got := b.inlineResults("ABIO0", rooms); got != nil {
		t.Errorf("код с запретными буквами принят: %+v", got)
	}

	// Без зарегистрированной игры — текстовые приглашения.
	plain := New("t", "", "")
	if got := plain.inlineResults("ABC23", rooms); len(got) != 1 || got[0]["type"] != "article" {
		t.Errorf("без игры ждал article: %+v", got)
	}
}

func TestGameURLFor(t *testing.T) {
	if u := gameURLFor("abc23"); u != gameURL+"?room=ABC23" {
		t.Errorf("по коду: %s", u)
	}
	for _, junk := range []string{"", "PLAY", "sea_battle", "абв"} {
		if u := gameURLFor(junk); u != gameURL {
			t.Errorf("data=%q: %s, ждал общий URL", junk, u)
		}
	}
}

func TestParseSeabattle(t *testing.T) {
	cases := []struct {
		text string
		ok   bool
		arg  string
	}{
		{"/seabattle", true, ""},
		{"/seabattle abc23", true, "ABC23"},
		{"/SeaBattle@SeaBattle74Bot", true, ""}, // форма /команда@имя_бота
		{"/seabattle@seabattle74bot ZZ99K", true, "ZZ99K"},
		{"/start", false, ""},
		{"привет", false, ""},
		{"", false, ""},
		{"/seabattlex", false, ""},
	}
	for _, c := range cases {
		ok, arg := parseSeabattle(c.text)
		if ok != c.ok || arg != c.arg {
			t.Errorf("parseSeabattle(%q) = %v,%q; ждал %v,%q", c.text, ok, arg, c.ok, c.arg)
		}
	}
}

func TestGameInviteCarriesCode(t *testing.T) {
	res := gameInvite("ABCDE")
	imc, ok := res["input_message_content"].(map[string]any)
	if !ok {
		t.Fatal("нет input_message_content")
	}
	text, _ := imc["message_text"].(string)
	if !strings.Contains(text, "?room=ABCDE") {
		t.Errorf("в тексте нет ссылки с кодом: %q", text)
	}
}
