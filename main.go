package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"html"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/gorilla/websocket"

	"seabattle/internal/room"
	"seabattle/internal/store"
	"seabattle/internal/tgbot"
)

var upgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
}

// newServer собирает HTTP-обработчик: статика из web/ и WebSocket-эндпоинт /ws.
// Приложение работает и в корне, и за reverse-proxy с префиксом (например,
// nginx проксирует /sea/): префикс срезается на входе.
func newServer(m *room.Manager) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		m.Serve(conn)
	})
	mux.HandleFunc("/api/stats", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(m.Stats())
	})
	mux.HandleFunc("/api/rooms", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(m.OpenRooms(""))
	})
	mux.HandleFunc("/api/leaders", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		limit := 0
		if v := r.URL.Query().Get("limit"); v != "" {
			if n, err := strconv.Atoi(v); err == nil {
				limit = n
			}
		}
		json.NewEncoder(w).Encode(m.Leaders(limit, r.URL.Query().Get("me")))
	})
	// Клиентский код отдаём без «неявного» кэша: браузер Telegram (Qt
	// WebEngine) при обновлении файла на лету может закэшировать обрезанную
	// версию навсегда; no-cache заставляет проверять актуальность (304 —
	// копейки по трафику).
	fileServer := http.FileServer(http.Dir("web"))
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if path == "/" || path == "" || strings.HasSuffix(path, ".html") ||
			strings.HasSuffix(path, ".js") || strings.HasSuffix(path, ".css") {
			w.Header().Set("Cache-Control", "no-cache")
		}
		fileServer.ServeHTTP(w, r)
	}))

	stripped := http.StripPrefix("/sea", mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/sea" || strings.HasPrefix(r.URL.Path, "/sea/") {
			stripped.ServeHTTP(w, r)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func main() {
	addr := flag.String("addr", ":8080", "адрес сервера")
	statsPath := flag.String("stats", "stats.json", "файл счётчиков партий (пусто — не сохранять)")
	dbPath := flag.String("db", "seabattle.db", "база профилей и рейтинга (пусто — без рейтинга)")
	tgToken := flag.String("tg-token", os.Getenv("TELEGRAM_BOT_TOKEN"),
		"токен Telegram-бота для проверки initData (пусто — не проверять)")
	tgAPI := flag.String("tg-api", os.Getenv("TG_API_BASE"),
		"адрес Bot API (по умолчанию официальный; для РФ — зеркало, напр. Cloudflare Worker)")
	tgGame := flag.String("tg-game", os.Getenv("TG_GAME_SHORT_NAME"),
		"game_short_name из BotFather для карточек игры и рекордов (пусто — без карточек)")
	flag.Parse()

	m := room.NewManager()
	var tgB *tgbot.Bot
	if *tgToken != "" {
		m.SetTGToken(*tgToken)
		log.Printf("Telegram: проверяю подпись initData (бот-токен задан)")
		b := tgbot.New(*tgToken, *tgAPI, *tgGame)
		tgB = b
		m.SetTGScore(b.SetScore)
		// Вызов /seabattle в группе: бот заводит комнату от имени чата
		// (её партии попадут в статистику группы) и следит за её судьбой.
		b.SetOps(func(chatID int64) string { return m.CreateInChat(chatID).Code() }, m.RoomIsOpen)
		b.SetRegJoin(m.AddPendingJoin) // тап «Играть» → код дойдёт до игры по tg id
		m.SetOnStarted(b.NoteStarted)
		m.SetOnClosed(b.NoteClosed)
		m.StartJanitor() // сироты от /seabattle (никто не тапнул ссылку)
		go b.Run(func() []tgbot.RoomBrief {
			rooms := m.OpenRooms("")
			out := make([]tgbot.RoomBrief, 0, len(rooms))
			for _, r := range rooms {
				out = append(out, tgbot.RoomBrief{Code: r.Code, Host: r.Host})
			}
			return out
		})
	}
	if *dbPath != "" {
		st, err := store.Open(*dbPath)
		if err != nil {
			log.Fatalf("не открыл базу %s: %v", *dbPath, err)
		}
		m.SetStore(st)
		defer st.Close()
		if tgB != nil {
			tgB.SetStats(groupStatsText(st)) // /rating в группах
		}
	}
	if *statsPath != "" {
		m.LoadCounters(*statsPath)
		done := make(chan struct{})
		go m.RunCountersKeeper(*statsPath, 30*time.Second, done)
		// systemd шлёт SIGTERM при restart: сохраним последние счётчики,
		// рестарт не съест сыгранные партии.
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
		go func() {
			s := <-sig
			log.Printf("сигнал %s, сохраняю счётчики и выхожу", s)
			close(done)
			os.Exit(0)
		}()
	}

	log.Printf("Морской бой: http://localhost%s", *addr)
	if err := http.ListenAndServe(*addr, newServer(m)); err != nil {
		log.Fatal(err)
	}
}

// groupStatsText — ответ на /rating: топ побед в этой Telegram-группе.
// Пустая строка — в чате ещё не играли (бот сам подскажет что ответить).
func groupStatsText(st *store.Store) func(chatID, tgID int64) string {
	return func(chatID, tgID int64) string {
		meID := ""
		if tgID != 0 {
			meID = "tg:" + strconv.FormatInt(tgID, 10)
		}
		all, me, meRank, err := st.GroupLeaders(chatID, 0, meID)
		if err != nil || len(all) == 0 {
			return ""
		}
		const maxRows = 10
		var sb strings.Builder
		sb.WriteString("🏆 <b>Результаты этого чата</b>\n")
		for i, g := range all {
			if i >= maxRows {
				fmt.Fprintf(&sb, "… ещё %d участников\n", len(all)-maxRows)
				break
			}
			medal := []string{"🥇", "🥈", "🥉"}
			place := fmt.Sprintf("%d.", i+1)
			if i < len(medal) {
				place = medal[i]
			}
			sb.WriteString(fmt.Sprintf("%s %s — %d 🏅 из %d\n",
				place, html.EscapeString(g.Name), g.Wins, g.Games))
		}
		if me != nil {
			fmt.Fprintf(&sb, "\nТы: №%d, %d побед из %d.", meRank, me.Wins, me.Games)
		} else {
			sb.WriteString("\nТы здесь ещё не играл — /seabattle")
		}
		return sb.String()
	}
}
