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
	"sync"
	"time"
)

const apiDefault = "https://api.telegram.org"

type Bot struct {
	token    string
	apiBase  string // зеркало API; пусто — официальный адрес
	gameName string // game_short_name из BotFather (/newgame); пусто — inline без карточек
	username string // username бота из getMe (для t.me-ссылок на mini app)
	http     *http.Client
	offset   int64

	createRoom func(chatID int64) string // завести комнату от имени группы, вернуть код
	roomOpen   func(code string) bool
	statsFn    func(chatID, tgID int64) string // текст топа группы для /rating
	regJoin    func(tgID int64, code string)   // «тапнул Игрок N — жди его в комнате»

	mu    sync.Mutex
	cards map[string]cardRef // код комнаты -> posted invite (для правок)
}

type cardRef struct {
	chat int64
	msg  int64
}

func New(token, apiBase, gameName string) *Bot {
	if apiBase == "" {
		apiBase = apiDefault
	}
	return &Bot{
		token:    token,
		apiBase:  strings.TrimRight(apiBase, "/"),
		gameName: gameName,
		cards:    make(map[string]cardRef),
		// long-polling getUpdates висит timeout секунд; запас по сети.
		http: &http.Client{Timeout: 40 * time.Second},
	}
}

// SetOps подключает игровые операции: создание комнат и проверка открытости.
func (b *Bot) SetOps(create func(chatID int64) string, open func(string) bool) {
	b.createRoom, b.roomOpen = create, open
}

// SetStats подключает формирование рейтинга группы для /rating.
func (b *Bot) SetStats(fn func(chatID, tgID int64) string) { b.statsFn = fn }

// SetRegJoin подключает запись «этот tg id тапнул invoke в комнату»: код
// дойдёт до игры по запросу страницы, а не через ссылку.
func (b *Bot) SetRegJoin(fn func(tgID int64, code string)) { b.regJoin = fn }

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
	Callback *callback    `json:"callback_query"`
}

// callback — нажатие кнопки «Играть» на карточке игры: data несёт код
// комнаты. Ответ answerCallbackQuery(url) открывает игру внутри Telegram,
// а код мы попутно записываем «в запас»: страница игры запросит его по tg id
// (startapp-параметры ботам с играми-мини-приложениями не всегда доступны).
type callback struct {
	ID   string `json:"id"`
	Data string `json:"data"`
	// GameShortName заполнен, когда тапнули нативную кнопку PLAY игровой
	// карточки: на такой callback Telegram принимает game_url — он открывает
	// игру внутри приложения.
	GameShortName string `json:"game_short_name"`
	From          struct {
		ID int64 `json:"id"`
	} `json:"from"`
}

type msgUpdate struct {
	Chat struct {
		ID   int64  `json:"id"`
		Type string `json:"type"` // private | group | supergroup
	} `json:"chat"`
	From struct {
		ID        int64  `json:"id"`
		FirstName string `json:"first_name"`
	} `json:"from"`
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

// gameCard — нативная карточка игры для inline: под обложкой кнопка web_app
// с кодом комнаты; нативная PLAY ведёт в меню игры (answerGame).
func (b *Bot) gameCard(code string) map[string]any {
	return map[string]any{
		"type": "game", "id": "b" + code,
		"game_short_name": b.gameName,
		"reply_markup":    playButton(code),
	}
}

// playButton — кнопка входа. web_app: Telegram открывает страницу ВНУТРИ
// приложения (initData прилагается — есть tg id и имя) и для любого сообщения
// с любой ссылкой. Обычная url-кнопка и ответ answerCallbackQuery(url) уходят
// в системный браузер (а t.me из РФ ещё и недоступен) — их не используем.
func playButton(data string) map[string]any {
	u := gameURL
	if code := roomCodeOf(data); code != "" {
		u += "?room=" + code
	}
	return map[string]any{"inline_keyboard": [][]map[string]any{
		{{"text": "▶️ Играть!", "web_app": map[string]any{"url": u}}},
	}}
}

// gameLink — куда ведёт тап по «Играть». Ссылка t.me/<bot>?game=<short_name>
// открывает игру ВНУТРИ Telegram (initData прилагается — есть tg id и имя);
// код комнаты при этом теряется, но его сервер уже запомнил по tg id
// (regJoin) и отдаст странице игры. Прямой https Telegram отдаёт системному
// браузеру — там игрок анонимен, это только крайний откат.
func (b *Bot) gameLink(data string) string {
	b.mu.Lock()
	uname := b.username
	b.mu.Unlock()
	if uname != "" {
		if b.gameName != "" {
			return "https://t.me/" + uname + "?game=" + b.gameName
		}
		code := strings.ToUpper(strings.TrimSpace(data))
		if !roomCodeRx.MatchString(code) {
			code = ""
		}
		if code != "" {
			return "https://t.me/" + uname + "?startapp=" + code
		}
		return "https://t.me/" + uname + "?startapp"
	}
	code := strings.ToUpper(strings.TrimSpace(data))
	if roomCodeRx.MatchString(code) {
		return gameURL + "?room=" + code
	}
	return gameURL
}

// roomCodeOf — распознанный код комнаты из data кнопки (иначе пусто).
func roomCodeOf(data string) string {
	code := strings.ToUpper(strings.TrimSpace(data))
	if roomCodeRx.MatchString(code) {
		return code
	}
	return ""
}

// getMe узнаёт username бота — нужен для t.me-ссылок на мини-приложение.
func (b *Bot) getMe() error {
	res, err := b.call("getMe", url.Values{})
	if err != nil {
		return err
	}
	var u struct {
		Username string `json:"username"`
	}
	if err := json.Unmarshal(res, &u); err != nil || u.Username == "" {
		return fmt.Errorf("getMe без username")
	}
	b.mu.Lock()
	b.username = u.Username
	b.mu.Unlock()
	log.Printf("tgbot: @%s, ссылки на игру — через t.me", u.Username)
	return nil
}

// setMenuButton ставит «⚓️ Играть» в личку бота: это и удобный вход, и
// привязка мини-приложения к боту — с ней deep-ссылки t.me/bot?startapp=…
// открывают игру, а не пустой чат.
func (b *Bot) setMenuButton() {
	btn := `{"type":"web_app","text":"⚓️ Играть","web_app":{"url":"` + gameURL + `"}}`
	if _, err := b.call("setChatMenuButton", url.Values{"menu_button": {btn}}); err != nil {
		log.Printf("tgbot: меню-кнопка не установлена: %v", err)
	}
}

// inlineResults решает, что увидит пользователь, набрав @бот <query>.
func (b *Bot) inlineResults(query string, rooms []RoomBrief) []map[string]any {
	q := strings.ToUpper(strings.TrimSpace(query))
	if b.gameName != "" { // карточка игры красивее и ведёт тап-в-тап в комнату
		switch {
		case q == "":
			out := make([]map[string]any, 0, len(rooms)+1)
			for _, r := range rooms {
				out = append(out, b.gameCard(r.Code))
			}
			return append(out, b.gameCard("PLAY")) // data обязателен (1-64 байта)
		case roomCodeRx.MatchString(q):
			return []map[string]any{b.gameCard(q)}
		default:
			return nil
		}
	}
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
		markup, _ := json.Marshal(playButton(code))
		if _, err := b.call("sendGame", url.Values{
			"chat_id":         {fmt.Sprint(chatID)},
			"game_short_name": {b.gameName},
			"bot_data":        {code},
			"reply_markup":    {string(markup)},
		}); err == nil {
			return
		} else {
			log.Printf("tgbot: sendGame (%s) не вышел: %v", code, err)
		}
	}
	b.SendText(chatID, fmt.Sprintf("⚔️ Комната <code>%s</code> — войти: %s?room=%s", code, gameURL, code))
}

// answerURL отвечает на тап по кнопке «Играть»: Telegram откроет ссылку
// во встроенном браузере (для callback_game это и есть способ задать URL игры).
func (b *Bot) answerURL(queryID, u string) {
	if _, err := b.call("answerCallbackQuery", url.Values{
		"callback_query_id": {queryID},
		"url":               {u},
	}); err != nil {
		log.Printf("tgbot: answerURL(%s) не прошёл: %v", u, err)
	}
}

// answerGame отвечает на тап нативной PLAY игровой карточки: game_url —
// единственный способ открыть игру ВНУТРИ Telegram ответом на callback.
func (b *Bot) answerGame(queryID, u string) {
	if _, err := b.call("answerCallbackQuery", url.Values{
		"callback_query_id": {queryID},
		"game_url":          {u},
	}); err != nil {
		log.Printf("tgbot: answerGame(%s) не прошёл: %v", u, err)
	}
}

// commandName распознаёт «/имя[@бот] аргумент» → (имя, аргумент-в-верхний-регистр).
func commandName(text string) (string, string) {
	fields := strings.Fields(text)
	if len(fields) == 0 || !strings.HasPrefix(fields[0], "/") {
		return "", ""
	}
	name := strings.SplitN(strings.TrimPrefix(fields[0], "/"), "@", 2)[0]
	arg := ""
	if len(fields) > 1 {
		arg = strings.ToUpper(fields[1])
	}
	return name, arg
}

// handleGroup — жизнь бота в группе: /seabattle вызывает соперника,
// /rating показывает Results этого чата.
func (b *Bot) handleGroup(u *msgUpdate) {
	name, arg := commandName(u.Text)
	switch strings.ToLower(name) {
	case "seabattle":
		switch {
		case arg != "" && b.roomOpen != nil && b.roomOpen(arg):
			b.postInvite(u.Chat.ID, u.From.FirstName, arg, true)
		case arg == "" && b.createRoom != nil:
			b.postInvite(u.Chat.ID, u.From.FirstName, b.createRoom(u.Chat.ID), false)
		default:
			b.SendText(u.Chat.ID, "Вызов не найден или уже истёк. Новый: /seabattle")
		}
	case "rating":
		b.handleRating(u.Chat.ID, u.From.ID)
	}
}

// handleRating отвечает таблицей побед этой группы.
func (b *Bot) handleRating(chatID, tgID int64) {
	if b.statsFn == nil {
		b.SendText(chatID, "Статистика сейчас недоступна.")
		return
	}
	if text := b.statsFn(chatID, tgID); text != "" {
		b.SendText(chatID, text)
	} else {
		b.SendText(chatID, "В этом чате ещё не играли. Начните: /seabattle")
	}
}

// postInvite постит (или ремонит, если join) карточку вызова с кнопкой входа.
func (b *Bot) postInvite(chatID int64, fromName, code string, join bool) {
	text := fmt.Sprintf("⚔️ <b>%s</b> вызывает на морской бой!\nКто первый тапнул — тот в бой. Ждём соперника…", fromName)
	if join {
		text = fmt.Sprintf("⚓️ <b>%s</b> присоединяется к бою — тапните тоже!", fromName)
	}
	markup := `{"inline_keyboard":[[{"text":"▶️ В бой!","web_app":{"url":"` + gameURL + `?room=` + code + `"}}]]}`
	res, err := b.call("sendMessage", url.Values{
		"chat_id":      {fmt.Sprint(chatID)},
		"text":         {text},
		"parse_mode":   {"HTML"},
		"reply_markup": {markup},
	})
	if err != nil {
		log.Printf("tgbot: приглашение (web_app) не ушло: %v — пробую url-кнопкой", err)
		res, err = b.call("sendMessage", url.Values{
			"chat_id":      {fmt.Sprint(chatID)},
			"text":         {text},
			"parse_mode":   {"HTML"},
			"reply_markup": {`{"inline_keyboard":[[{"text":"▶️ В бой!","url":"` + gameURL + `?room=` + code + `"}]]}`},
		})
	}
	if err != nil {
		log.Printf("tgbot: приглашение совсем не ушло: %v", err)
		b.SendText(chatID, "Не удалось показать кнопку входа. Прямая ссылка: "+gameURL+"?room="+code)
		return
	}
	if code == "" {
		return
	}
	var sent struct {
		MessageID int64 `json:"message_id"`
	}
	if json.Unmarshal(res, &sent) == nil && sent.MessageID != 0 && !join {
		b.mu.Lock()
		b.cards[code] = cardRef{chat: chatID, msg: sent.MessageID}
		b.mu.Unlock()
	}
}

// editCard правит приглашение, когда его смысл изменился.
func (b *Bot) editCard(code, text string) {
	b.mu.Lock()
	ref, ok := b.cards[code]
	delete(b.cards, code)
	b.mu.Unlock()
	if !ok {
		return
	}
	_, _ = b.call("editMessageText", url.Values{
		"chat_id":      {fmt.Sprint(ref.chat)},
		"message_id":   {fmt.Sprint(ref.msg)},
		"text":         {text},
		"reply_markup": {`{"inline_keyboard":[]}`},
	})
}

// NoteStarted — бой начался: кнопка больше не нужна.
func (b *Bot) NoteStarted(code string) {
	b.editCard(code, "⚔️ Бой идёт! Новый вызов: /seabattle")
}

// NoteClosed — комнату прибрали: помечаем приглашение (истёк/завершён).
func (b *Bot) NoteClosed(code string, hadBattle bool) {
	if hadBattle {
		b.editCard(code, "🏁 Бой завершён. Новый вызов: /seabattle")
	} else {
		b.editCard(code, "⌛️ Вызов истёк — соперник не пришёл. Попробуй /seabattle ещё раз")
	}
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
	if err := b.getMe(); err != nil {
		log.Printf("tgbot: %v — ссылки будут вести на https вместо t.me", err)
	}
	b.setMenuButton()
	for {
		res, err := b.call("getUpdates", url.Values{
			"offset":          {fmt.Sprint(b.offset)},
			"timeout":         {"25"},
			"allowed_updates": {`["message","inline_query","callback_query"]`},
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
			case u.Callback != nil:
				if u.Callback.GameShortName != "" {
					// Тап по нативной PLAY: открываем меню игры внутри
					// Telegram; в комнату попадёт через «почту» или список.
					b.answerGame(u.Callback.ID, gameURL)
				} else {
					if b.regJoin != nil {
						if code := roomCodeOf(u.Callback.Data); code != "" {
							b.regJoin(u.Callback.From.ID, code)
						}
					}
					b.answerURL(u.Callback.ID, b.gameLink(u.Callback.Data))
				}
			case u.Inline != nil:
				b.answer(u.Inline.ID, b.inlineResults(u.Inline.Query, rooms()))
			case u.Message != nil:
				switch u.Message.Chat.Type {
				case "group", "supergroup":
					b.handleGroup(u.Message)
				default:
					b.handleDM(u.Message)
				}
			}
		}
	}
}
