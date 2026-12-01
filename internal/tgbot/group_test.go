package tgbot

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// mockAPI перехватывает вызовы Bot API: пишем метод+form, отвечаем ok:true.
type mockAPI struct {
	mu    sync.Mutex
	calls []map[string]string
	srv   *httptest.Server
}

func newMockAPI(t *testing.T) *mockAPI {
	t.Helper()
	m := &mockAPI{}
	m.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		rec := map[string]string{"method": pathMethod(r.URL.Path)}
		for k, v := range r.PostForm {
			if len(v) > 0 {
				rec[k] = v[0]
			}
		}
		m.mu.Lock()
		m.calls = append(m.calls, rec)
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]any{"message_id": 5}})
	}))
	t.Cleanup(m.srv.Close)
	return m
}

func pathMethod(p string) string { // /bot<token>/method → method
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[i+1:]
	}
	return p
}

func (m *mockAPI) methods() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, len(m.calls))
	for i, c := range m.calls {
		out[i] = c["method"]
	}
	return out
}

func (m *mockAPI) last() map[string]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.calls) == 0 {
		return nil
	}
	return m.calls[len(m.calls)-1]
}

// groupMsg — сообщение из группы от пользователя с id=tgID по тексту text.
func groupMsg(chatID, tgID int64, name, text string) *msgUpdate {
	u := &msgUpdate{Text: text}
	u.Chat.ID, u.Chat.Type = chatID, "group"
	u.From.ID, u.From.FirstName = tgID, name
	return u
}

func TestHandleGroupSeabattleCreatesRoom(t *testing.T) {
	api := newMockAPI(t)
	b := New("t", api.srv.URL, "")
	var gotChat int64 = 1
	b.SetOps(func(chatID int64) string { gotChat = chatID; return "ABC23" }, func(string) bool { return false })

	b.handleGroup(groupMsg(-100500, 42, "Иван", "/seabattle"))

	if gotChat != -100500 {
		t.Errorf("комната заведена не от этой группы: chatID=%d", gotChat)
	}
	meth := api.methods()
	if len(meth) == 0 || meth[len(meth)-1] != "sendMessage" {
		t.Fatalf("ждал sendMessage-приглашение, вызовы: %v", meth)
	}
	last := api.last()
	if !strings.Contains(last["text"], "Иван") || !strings.Contains(last["reply_markup"], "room=ABC23") {
		t.Errorf("приглашение кривое: %q / %q", last["text"], last["reply_markup"])
	}
}

func TestHandleGroupRating(t *testing.T) {
	api := newMockAPI(t)
	b := New("t", api.srv.URL, "")
	var gotChat, gotTg int64
	b.SetStats(func(chatID, tgID int64) string { gotChat, gotTg = chatID, tgID; return "🏆 топ" })

	b.handleGroup(groupMsg(-1, 77, "", "/rating"))

	if gotChat != -1 || gotTg != 77 {
		t.Errorf("statsFn: chat=%d tg=%d, ждал -1/77", gotChat, gotTg)
	}
	if last := api.last(); last["method"] != "sendMessage" || last["text"] != "🏆 топ" {
		t.Errorf("текст топа не отправлен: %+v", last)
	}
}

func TestHandleGroupIgnoresForeign(t *testing.T) {
	api := newMockAPI(t)
	b := New("t", api.srv.URL, "")
	b.handleGroup(groupMsg(-1, 1, "", "привет всем"))
	b.handleGroup(groupMsg(-1, 1, "", "/start"))
	if got := api.methods(); len(got) != 0 {
		t.Errorf("на чужие реплики бот молчит, а вызвал %v", got)
	}
}
