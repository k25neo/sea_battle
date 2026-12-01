package room

import "testing"

// Pending-почта: тап боту -> записка -> страница игры забирает код.
func TestPendingJoin(t *testing.T) {
	m := NewManager()

	if got := m.TakePendingJoin(42); got != "" {
		t.Fatalf("пустая почта вернула %q", got)
	}

	r := m.Create()
	m.AddPendingJoin(42, r.code)
	if got := m.TakePendingJoin(42); got != r.code {
		t.Fatalf("ждал %q, получил %q", r.code, got)
	}
	// Одноразовая.
	if got := m.TakePendingJoin(42); got != "" {
		t.Fatalf("записка не одноразовая: %q", got)
	}

	// Мусор не записываем, чужой игрок не получает.
	m.AddPendingJoin(0, r.code)
	m.AddPendingJoin(43, "")
	if got := m.TakePendingJoin(43); got != "" {
		t.Fatalf("чужая почта: %q", got)
	}

	// Комната закрыта — записка не выдаётся.
	m.AddPendingJoin(44, r.code)
	m.remove(r.code)
	if got := m.TakePendingJoin(44); got != "" {
		t.Fatalf("мёртвая комната: %q", got)
	}
}
