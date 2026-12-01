package tgauth

import (
	"testing"
	"time"
)

// Вектор подписан независимой (python) реализацией строго по
// core.telegram.org/bots/webapps: secret_key = HMAC_SHA256(SHA256(token),
// "WebAppData"); token "123456789:TestTokenForVector", user.id 777000001,
// auth_date 2023-11-14.
const (
	testToken = "123456789:TestTokenForVector"

	validInitData = `auth_date=1700000000&query_id=AAHt9pUcAAAG1a2b3c&start_param=AB12K&` +
		`user=%7B%22id%22%3A777000001%2C%22first_name%22%3A%22%D0%92%D0%BB%D0%B0%D0%B4%20%F0%9F%9A%A2%22%2C%22username%22%3A%22vlad%22%2C%22language_code%22%3A%22ru%22%7D` +
		`&hash=0bb6797250ec4b1c642c86f6748cd3d8956957c061dee3b1fa7ff0bc3813df77`

	// Тот же initData, но в user подменён id — подпись не сходится.
	forgedInitData = `auth_date=1700000000&query_id=AAHt9pUcAAAG1a2b3c&start_param=AB12K&` +
		`user=%7B%22id%22%3A666000002%2C%22first_name%22%3A%22%D0%92%D0%BB%D0%B0%D0%B4%20%F0%9F%9A%A2%22%2C%22username%22%3A%22vlad%22%2C%22language_code%22%3A%22ru%22%7D` +
		`&hash=0bb6797250ec4b1c642c86f6748cd3d8956957c061dee3b1fa7ff0bc3813df77`
)

func TestVerifyValidInitData(t *testing.T) { // maxAge=0: подпись проверяем без оглядки на возраст (вектор старый намеренно).
	uid, err := VerifyInitData(testToken, validInitData, 0)
	if err != nil {
		t.Fatalf("корректная подпись отвергнута: %v", err)
	}
	if uid != 777000001 {
		t.Fatalf("вернулся чужой id: %d", uid)
	}
}

// VerifyUser — то же доверие, но ещё и имя из подписи: «Имя Фамилия»,
// а здесь в векторе только first_name «Влад 🚢» (эмодзи sanitizeName позже
// вырежет, tgauth имя не фильтрует).
func TestVerifyUserReturnsName(t *testing.T) {
	uid, name, err := VerifyUser(testToken, validInitData, 0)
	if err != nil {
		t.Fatalf("корректная подпись отвергнута: %v", err)
	}
	if uid != 777000001 {
		t.Errorf("id: %d", uid)
	}
	if name != "Влад 🚢" {
		t.Errorf("имя: %q", name)
	}
	// Подделка — пустое имя и ошибка.
	if uid, name, err := VerifyUser(testToken, forgedInitData, 0); err == nil || name != "" || uid != 0 {
		t.Errorf("подделка: %d %q %v", uid, name, err)
	}
}

func TestVerifyRejectsForgery(t *testing.T) {
	if uid, err := VerifyInitData(testToken, forgedInitData, 0); err == nil {
		t.Fatalf("подделка пропущена, id=%d", uid)
	}
	if uid, err := VerifyInitData("wrong:token", validInitData, 0); err == nil {
		t.Fatalf("чужой токен пропущен, id=%d", uid)
	}
	if _, err := VerifyInitData(testToken, "user=%7B%22id%22%3A1%7D", 0); err == nil {
		t.Fatal("initData без hash пропущен")
	}
}

func TestVerifyStaleInitData(t *testing.T) {
	// Вектору 2023 год — со сроком в сутки он обязан быть отвергнут...
	if _, err := VerifyInitData(testToken, validInitData, 24*time.Hour); err == nil {
		t.Fatal("устаревший initData пропущен")
	}
	// ...а без проверки возраста принят (сигнатура-то настоящая).
	if _, err := VerifyInitData(testToken, validInitData, 0); err != nil {
		t.Fatalf("старый, но подписанный initData отвергнут: %v", err)
	}
}

func TestEmptyToken(t *testing.T) {
	if _, err := VerifyInitData("", validInitData, 0); err == nil {
		t.Fatal("без токена проверка не должна проходить")
	}
}
