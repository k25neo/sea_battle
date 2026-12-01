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
	// Тап по кнопке (web_app) открывает игру в комнате.
	rm, _ := got[0]["reply_markup"].(map[string]any)
	row := rm["inline_keyboard"].([][]map[string]any)[0]
	web, _ := row[0]["web_app"].(map[string]any)
	if web["url"] != gameURL+"?room=ABC23" {
		t.Errorf("в кнопке нет ссылки на комнату: %+v", row[0])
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

func TestGameLink(t *testing.T) {
	// С известным username — t.me-ссылка (открывает игру внутри Telegram).
	tg := New("t", "", "")
	tg.username = "SeaBattle74Bot"
	if u := tg.gameLink("abc23"); u != "https://t.me/SeaBattle74Bot?startapp=ABC23" {
		t.Errorf("по коду: %s", u)
	}
	for _, junk := range []string{"", "PLAY", "sea_battle", "абв"} {
		if u := tg.gameLink(junk); u != "https://t.me/SeaBattle74Bot?startapp" {
			t.Errorf("data=%q: %s, ждал ссылку без кода", junk, u)
		}
	}
	// С зарегистрированной игрой — нативная game-ссылка (открывает игру
	// внутри Telegram без привязки mini app; код доезжает по regJoin-почте).
	game := New("t", "", "sea_battle")
	game.username = "SeaBattle74Bot"
	for _, data := range []string{"abc23", "", "PLAY"} {
		if u := game.gameLink(data); u != "https://t.me/SeaBattle74Bot?game=sea_battle" {
			t.Errorf("data=%q: %s, ждал game-ссылку", data, u)
		}
	}
	// Без username (getMe не прошёл) — старый поведение: прямой https.
	plain := New("t", "", "")
	if u := plain.gameLink("abc23"); u != gameURL+"?room=ABC23" {
		t.Errorf("откат по коду: %s", u)
	}
	for _, junk := range []string{"", "PLAY", "абв"} {
		if u := plain.gameLink(junk); u != gameURL {
			t.Errorf("data=%q: %s, ждал общий URL", junk, u)
		}
	}
}

func TestCommandName(t *testing.T) {
	cases := []struct {
		text, name, arg string
	}{
		{"/seabattle", "seabattle", ""},
		{"/seabattle abc23", "seabattle", "ABC23"},
		{"/SeaBattle@SeaBattle74Bot", "SeaBattle", ""}, // форма /команда@имя_бота
		{"/rating", "rating", ""},
		{"/Rating@SeaBattle74Bot", "Rating", ""},
		{"/start", "start", ""},
		{"привет", "", ""},
		{"", "", ""},
	}
	for _, c := range cases {
		name, arg := commandName(c.text)
		if name != c.name || arg != c.arg {
			t.Errorf("commandName(%q) = %q,%q; ждал %q,%q", c.text, name, arg, c.name, c.arg)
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
