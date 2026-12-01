package room

import (
	"time"
)

// «Почта» кодов комнат: тап по кнопке «Играть» в Telegram приходит боту как
// callback (tg id + код), а страница игры открывается ссылкой, которая код
// донести не может (t.me/bot?game=…). Поэтому бот кладёт сюда записку
// «игрок N ждёт его в комнате X», а страница игры забирает её по tg id,
// когда подключится с подписанным initData.

const pendingTTL = 10 * time.Minute

type pendingJoin struct {
	code string
	seen time.Time
}

// AddPendingJoin запоминает (или обновляет) вызов для игрока.
func (m *Manager) AddPendingJoin(tgID int64, code string) {
	if tgID == 0 || code == "" {
		return
	}
	m.pendingMu.Lock()
	defer m.pendingMu.Unlock()
	if m.pending == nil {
		m.pending = make(map[int64]pendingJoin)
	}
	m.pending[tgID] = pendingJoin{code: code, seen: time.Now()}
}

// TakePendingJoin забирает вызов игрока: код живой открытой комнаты или пусто.
// Записка одноразовая — второй вход в ту же комнату идёт по токену rejoin.
func (m *Manager) TakePendingJoin(tgID int64) string {
	if tgID == 0 {
		return ""
	}
	m.pendingMu.Lock()
	var code string
	if p, ok := m.pending[tgID]; ok {
		delete(m.pending, tgID)
		if time.Since(p.seen) <= pendingTTL {
			code = p.code
		}
	}
	m.pendingMu.Unlock()
	if code == "" || !m.RoomIsOpen(code) {
		return ""
	}
	return code
}

// SweepPending подметает протухшие записки (дёшево, зовёт janitor).
func (m *Manager) SweepPending() {
	m.pendingMu.Lock()
	for id, p := range m.pending {
		if time.Since(p.seen) > pendingTTL {
			delete(m.pending, id)
		}
	}
	m.pendingMu.Unlock()
}
