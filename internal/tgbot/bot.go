// Package tgbot — Telegram-бот «вызов соперника в чат»: long-polling
// getUpdates, inline-выдача карточек игры (печатаешь @бот КОД в любом
// чате — друг получает игру и попадает прямо в комнату) и подсказка /start.
//
// apiBase настраивается из-за блокировки api.telegram.org на российских
// IP: в прод он указывает на Cloudflare-зеркало (см. -tg-api).
package tgbot

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const apiDefault = "https://api.telegram.org"

type Bot struct {
	token    string
	apiBase  string // зеркало API; пусто — официальный адрес
	gameName string // game_short_name из BotFather (/newgame); пусто — inline без карточек
	http     *http.Client
	offset   int64
}

func New(token, apiBase, gameName string) *Bot {
	if apiBase == "" {
		apiBase = apiDefault
	}
	return &Bot{
		token:    token,
		apiBase:  strings.TrimRight(apiBase, "/"),
		gameName: gameName,
		// long-polling getUpdates висит timeout секунд; запас по сети.
		http: &http.Client{Timeout: 40 * time.Second},
	}
}

func (b *Bot) call(method string, form url.Values) (json.RawMessage, error) {
	u := fmt.Sprintf("%s/bot%s/%s", b.apiBase, b.token, method)
	resp, err := b.http.PostForm(u, form)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var out struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
		Desc   string          `json:"description"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	if !out.OK {
		return nil, fmt.Errorf("%s: %s", method, out.Desc)
	}
	return out.Result, nil
}

func (b *Bot) SendText(chatID int64, text string) {
	_, _ = b.call("sendMessage", url.Values{
		"chat_id":    {fmt.Sprint(chatID)},
		"text":       {text},
		"parse_mode": {"HTML"},
	})
}

// SetScore обновляет нативную таблицу рекордов Telegram-игры
// (вкладка «Счёт» под карточкой).
func (b *Bot) SetScore(tgUserID int64, score int) {
	_, _ = b.call("setGameScore", url.Values{
		"user_id":              {fmt.Sprint(tgUserID)},
		"score":                {fmt.Sprint(score)},
		"force":                {"true"},
		"disable_edit_message": {"true"},
	})
}

// --- модели апдейтов (только нужные поля) ---

type update struct {
	UpdateID int64        `json:"update_id"`
	Message  *msgUpdate   `json:"message"`
	Inline   *inlineQuery `json:"inline_query"`
}

type msgUpdate struct {
	Chat struct {
		ID int64 `json:"id"`
	} `json:"chat"`
	Text string `json:"text"`
}

type inlineQuery struct {
	ID    string `json:"id"`
	Query string `json:"query"`
}

// RoomsFunc отдаёт публичные комнаты, ждущие соперника.
type RoomsFunc func() []RoomBrief

type RoomBrief struct {
	Code string
	Host string
}

const (
	gameURL   = "https://printlab3d.ru/sea/"
	iconURL   = gameURL + "img/icon-192.png"
	botHandle = "@SeaBattle74Bot"
)

// roomCodeRx — формат кода комнаты: 5 символов нашего алфавита
// (без I, O, 0, 1 — их путают при чтении с экрана).
var roomCodeRx = regexp.MustCompile(`^[ABCDEFGHJKLMNPQRSTUVWXYZ23456789]{5}$`)

func gameInvite(code string) map[string]any {
	return map[string]any{
		"type": "article", "id": "b" + code,
		"title":         "⚔️ Морской бой — войти в комнату " + code,
		"description":   "Тапни — попадёшь прямо в бой по коду " + code,
		"thumbnail_url": iconURL,
		"input_message_content": map[string]any{
			"message_text": fmt.Sprintf(
				"⚔️ Вызов на <b>морской бой</b>! Комната <code>%s</code> — войти: %s?room=%s",
				code, gameURL, code),
			"parse_mode": "HTML",
		},
	}
}

// inlineResults решает, что увидит пользователь, набрав @бот <query>.
func (b *Bot) inlineResults(query string, rooms []RoomBrief) []map[string]any {
	q := strings.ToUpper(strings.TrimSpace(query))
	switch {
	case q == "":
		out := make([]map[string]any, 0, len(rooms)+1)
		for _, r := range rooms {
			out = append(out, gameInvite(r.Code))
		}
		out = append(out, map[string]any{
			"type": "article", "id": "play",
			"title":         "⚓️ Морской бой — найти бой",
			"description":   "Играть: " + gameURL,
			"thumbnail_url": iconURL,
			"input_message_content": map[string]any{
				"message_text": "⚓️ Играть в морской бой: " + gameURL,
			},
		})
		return out
	case roomCodeRx.MatchString(q):
		return []map[string]any{gameInvite(q)}
	default:
		return nil
	}
}

// sendGameCard кидает карточку игры в переписку с ботом с bot_data=код:
// пересланная другом/в группу карточка открывает игру прямо в комнате.
func (b *Bot) sendGameCard(chatID int64, code string) {
	if b.gameName != "" {
		if _, err := b.call("sendGame", url.Values{
			"chat_id":         {fmt.Sprint(chatID)},
			"game_short_name": {b.gameName},
			"bot_data":        {code},
		}); err == nil {
			return
		}
	}
	b.SendText(chatID, fmt.Sprintf("⚔️ Комната <code>%s</code> — войти: %s?room=%s", code, gameURL, code))
}

// handleDM — личная переписка с ботом: /start — подсказка, код комнаты —
// карточка игры (её удобно переслать другу).
func (b *Bot) handleDM(u *msgUpdate) {
	t := strings.ToUpper(strings.TrimSpace(u.Text))
	switch {
	case strings.HasPrefix(t, "/"):
		b.SendText(u.Chat.ID,
			"⚓️ <b>Морской бой</b>\n\n"+
				"Играть: <a href=\""+gameURL+"\">"+gameURL+"</a>\n\n"+
				"Вызвать соперника:\n"+
				"1. напиши мне код комнаты (5 букв) — пришлю карточку игры, перешли её другу;\n"+
				"2. или в любом чате набери <b>"+botHandle+" КОД</b> — вызов появится в переписке.")
	case roomCodeRx.MatchString(t):
		b.sendGameCard(u.Chat.ID, t)
	default:
		b.SendText(u.Chat.ID, "Пришли код комнаты (5 букв) или напиши /start.")
	}
}

func (b *Bot) answer(inlineID string, results []map[string]any) {
	if results == nil {
		results = []map[string]any{}
	}
	data, err := json.Marshal(results)
	if err != nil {
		return
	}
	_, _ = b.call("answerInlineQuery", url.Values{
		"inline_query_id": {inlineID},
		"results":         {string(data)},
		"cache_time":      {"5"},
		"is_personal":     {"true"},
	})
}

// Run крутится до остановки процесса: опрашивает Telegram и раздаёт карточки.
func (b *Bot) Run(rooms RoomsFunc) {
	for {
		res, err := b.call("getUpdates", url.Values{
			"offset":          {fmt.Sprint(b.offset)},
			"timeout":         {"25"},
			"allowed_updates": {`["message","inline_query"]`},
		})
		if err != nil {
			log.Printf("tgbot: getUpdates: %v (повтор через 10 с)", err)
			time.Sleep(10 * time.Second)
			continue
		}
		var ups []update
		if err := json.Unmarshal(res, &ups); err != nil {
			log.Printf("tgbot: битый ответ getUpdates: %v", err)
			time.Sleep(time.Second)
			continue
		}
		for _, u := range ups {
			b.offset = u.UpdateID + 1
			switch {
			case u.Inline != nil:
				b.answer(u.Inline.ID, b.inlineResults(u.Inline.Query, rooms()))
			case u.Message != nil:
				b.handleDM(u.Message)
			}
		}
	}
}
