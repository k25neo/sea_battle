package tgbot

import (
	"strings"
	"testing"
)

func TestInlineResults(t *testing.T) {
	b := New("t", "", "sea_battle_by_x")
	rooms := []RoomBrief{{Code: "ABC23", Host: "А"}, {Code: "ZZ99K", Host: "Б"}}

	// Пустой запрос — все ожидающие + общий вход.
	got := b.inlineResults("", rooms)
	if len(got) != 3 {
		t.Fatalf("пустой запрос: ждал 3 результата, получил %d", len(got))
	}

	// Код комнаты — точечный вызов.
	got = b.inlineResults(" abc23 ", rooms)
	if len(got) != 1 || got[0]["title"] != "⚔️ Морской бой — войти в комнату ABC23" {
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
