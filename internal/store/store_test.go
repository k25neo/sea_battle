package store

import (
	"path/filepath"
	"testing"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// TestGroupLeaders — топ побед конкретной Telegram-группы: партии,
// записанные в разные чаты, не смешиваются; есть строка «про себя».
func TestGroupLeaders(t *testing.T) {
	s := newTestStore(t)
	s.EnsureProfile(0, 1, "", "А")
	s.EnsureProfile(0, 2, "", "Б")
	s.EnsureProfile(0, 3, "", "В")
	const chat = int64(-1001)

	// В чате: А обыграл Б дважды, В обыграл А раз. Вне чата — победа В над Б.
	s.RecordGameInChat("tg:1", "tg:2", chat)
	s.RecordGameInChat("tg:1", "tg:2", chat)
	s.RecordGameInChat("tg:3", "tg:1", chat)
	s.RecordGame("tg:3", "tg:2") // chat_id = 0 — в_group-топ не попадёт

	top, me, rank, err := s.GroupLeaders(chat, 0, "tg:1")
	if err != nil {
		t.Fatal(err)
	}
	if len(top) != 3 {
		t.Fatalf("в топе %d игрока: %+v", len(top), top)
	}
	if top[0].ID != "tg:1" || top[0].Wins != 2 || top[0].Games != 3 {
		t.Errorf("первым должен быть А (2 победы из 3): %+v", top[0])
	}
	if top[1].ID != "tg:3" || top[1].Wins != 1 || top[1].Games != 1 {
		t.Errorf("вторым В (1 из 1): %+v", top[1])
	}
	if me == nil || me.ID != "tg:1" || rank != 1 {
		t.Errorf("про себя: me=%+v rank=%d", me, rank)
	}

	// Другая группа пуста.
	if other, _, _, _ := s.GroupLeaders(-999, 0, ""); len(other) != 0 {
		t.Errorf("чужая группа не должна ничего показывать: %+v", other)
	}
	// Неигравший: me пустое, ранг 0.
	if _, me2, rank2, _ := s.GroupLeaders(chat, 0, "tg:99"); me2 != nil || rank2 != 0 {
		t.Errorf("неигравший: me=%+v rank=%d", me2, rank2)
	}
}

func TestEnsureProfileAndMerge(t *testing.T) {
	s := newTestStore(t)

	// Гость без ВК.
	pid, err := s.EnsureProfile(0, 0, "abc-123", "Гость")
	if err != nil || pid != "g:abc-123" {
		t.Fatalf("гостевой профиль: %q %v", pid, err)
	}
	// Мусорный guestID — аноним, без записи.
	if pid, _ := s.EnsureProfile(0, 0, "мусор/со\\slashes", "Х"); pid != "" {
		t.Errorf("мусорный guestID должен давать пустой профиль, получено %q", pid)
	}

	// Одна победа под гостевым id.
	s.EnsureProfile(777, 0, "", "ВК-парень")
	if w, _, _, _, err := s.RecordGame("g:abc-123", "vk:777"); err != nil || w == 0 {
		t.Fatalf("партия не записана: %v", err)
	}

	// Тот же человек зашёл под VK ID — партии переехали на vk-профиль.
	pid, err = s.EnsureProfile(42, 0, "abc-123", "Владимир")
	if err != nil || pid != "vk:42" {
		t.Fatalf("vk-профиль: %q %v", pid, err)
	}
	_, me, _, err := s.Leaders(10, "vk:42", 0)
	if err != nil {
		t.Fatal(err)
	}
	if me == nil || me.Name != "Владимир" || me.Games != 1 || me.Wins != 1 {
		t.Fatalf("перенос гостевого прогресса не получился: %+v", me)
	}
	// Старый гостевой профиль не должен светиться в топе отдельной строкой.
	leaders, _, _, _ := s.Leaders(10, "", 0)
	for _, p := range leaders {
		if p.ID == "g:abc-123" {
			t.Error("гостевой профиль остался отдельной записью после привязки")
		}
	}
}

func TestTelegramProfileAndMerge(t *testing.T) {
	s := newTestStore(t)

	// Гость играет одну партию.
	if _, err := s.EnsureProfile(0, 0, "tg-guest-1", "Гость"); err != nil {
		t.Fatal(err)
	}
	s.EnsureProfile(999, 0, "", "Соперник")
	if w, _, _, _, err := s.RecordGame("g:tg-guest-1", "vk:999"); err != nil || w == 0 {
		t.Fatalf("партия не записана: %v", err)
	}

	// Заходил из Telegram — профиль tg:<id>, гостевой прогресс переехал.
	pid, err := s.EnsureProfile(0, 12345, "tg-guest-1", "Телега-парень")
	if err != nil || pid != "tg:12345" {
		t.Fatalf("tg-профиль: %q %v", pid, err)
	}
	_, me, _, err := s.Leaders(10, "tg:12345", 0)
	if err != nil {
		t.Fatal(err)
	}
	if me == nil || me.Games != 1 || me.Wins != 1 {
		t.Fatalf("гостевой прогресс не переехал в tg-профиль: %+v", me)
	}

	// VK приоритетнее Telegram: тот же человек живёт под vk-профилем.
	if pid, _ := s.EnsureProfile(55, 12345, "", "Оба моста"); pid != "vk:55" {
		t.Fatalf("ожидался vk:55, получено %q", pid)
	}
}

func TestEloMovesSensibly(t *testing.T) {
	s := newTestStore(t)
	s.EnsureProfile(1, 0, "", "A")
	s.EnsureProfile(2, 0, "", "B")

	// Равные на старте: победа +20 (K=40 первые 10 партий).
	wElo, wD, lElo, lD, err := s.RecordGame("vk:1", "vk:2")
	if err != nil {
		t.Fatal(err)
	}
	if wD != 20 || lD != -20 || wElo != 1520 || lElo != 1480 {
		t.Fatalf("равные: ждали ±20 и 1520/1480, получили %+d/%+d %d/%d", wD, lD, wElo, lElo)
	}

	// Аутсайдер берёт реванш: дельта круче, чем у фаворита.
	_, wD2, _, lD2, err := s.RecordGame("vk:2", "vk:1")
	if err != nil {
		t.Fatal(err)
	}
	if wD2 <= wD || lD2 >= lD {
		t.Errorf("апсет должен весеть больше: %+d/%+d против %+d/%+d", wD2, lD2, wD, lD)
	}
	if abs(wD2+lD2) > 1 {
		t.Errorf("ЭЛО почти сумма нулевая, получили %+d и %+d", wD2, lD2)
	}

	// Анонимы (пустые id) — мимо рейтинга, без паники.
	if w, _, _, _, err := s.RecordGame("", "vk:1"); err != nil || w != 0 {
		t.Errorf("аноним-победитель должен игнорироваться: %v %d", err, w)
	}
}

func TestLeadersOrderAndThreshold(t *testing.T) {
	s := newTestStore(t)
	names := map[int]string{1: "Чемп", 2: "Середняк", 3: "Однопартиец", 9: "Новичок"}
	for _, id := range []int{1, 2, 3, 9} {
		if _, err := s.EnsureProfile(int64(id), 0, "", names[id]); err != nil {
			t.Fatal(err)
		}
	}
	// 3 победы Чемпа + 1 реванш Середняка: у обоих ≥3 партий, Чемп впереди.
	s.RecordGame("vk:1", "vk:2")
	s.RecordGame("vk:1", "vk:2")
	s.RecordGame("vk:1", "vk:2")
	s.RecordGame("vk:2", "vk:1")
	// Одна сенсационная победа новичка с нулевым послужным — не в топе.
	s.RecordGame("vk:3", "vk:1")

	leaders, _, _, err := s.Leaders(10, "", 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(leaders) != 2 {
		t.Fatalf("в топе должно быть двое, получили %+v", leaders)
	}
	if leaders[0].Name != "Чемп" || leaders[1].Name != "Середняк" {
		t.Errorf("порядок в топе неверный: %+v", leaders)
	}

	// «Я» возвращается даже вне топа.
	_, me, _, err := s.Leaders(1, "vk:9", 3)
	if err != nil {
		t.Fatal(err)
	}
	if me == nil || me.Name != "Новичок" {
		t.Errorf("me не вернулся: %+v", me)
	}
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
