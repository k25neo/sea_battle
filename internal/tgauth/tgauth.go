// Package tgauth — проверка подписи initData Telegram Mini Apps.
// Клиент сам по себе сообщает о себе всё, что угодно; доверять можно только
// initData, подписанному HMAC-ключом, выведенным из токена бота.
package tgauth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// VerifyInitData проверяет строку initData по токену бота и возвращает
// user id автора подписи. maxAge — допустимый возраст авторизации
// (защита от повторного использования перехваченной подписи); 0 — без проверки.
func VerifyInitData(botToken, initData string, maxAge time.Duration) (int64, error) {
	if botToken == "" {
		return 0, errors.New("токен бота не задан")
	}
	q, err := url.ParseQuery(initData)
	if err != nil {
		return 0, err
	}
	hash := q.Get("hash")
	if hash == "" {
		return 0, errors.New("initData без hash")
	}
	q.Del("hash")

	// data_check_string: неотсортированные пары ключ=значение, \n между ними.
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var check strings.Builder
	for i, k := range keys {
		if i > 0 {
			check.WriteByte('\n')
		}
		check.WriteString(k)
		check.WriteByte('=')
		check.WriteString(q.Get(k))
	}

	// secret_key = HMAC_SHA256(key=SHA256(токен), data="WebAppData").
	// Именно хеш токена, а не сам токен — классическая ошибка из доков TG.
	tokenHash := sha256.Sum256([]byte(botToken))
	mac := hmac.New(sha256.New, tokenHash[:])
	mac.Write([]byte("WebAppData"))
	secret := mac.Sum(nil)

	// hash = HMAC_SHA256(key=secret_key, data=data_check_string)
	mac = hmac.New(sha256.New, secret)
	mac.Write([]byte(check.String()))
	want := hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(want), []byte(strings.ToLower(hash))) {
		return 0, errors.New("подпись initData не совпадает")
	}

	if maxAge > 0 {
		authDate, err := strconv.ParseInt(q.Get("auth_date"), 10, 64)
		if err != nil {
			return 0, errors.New("нет auth_date")
		}
		if time.Since(time.Unix(authDate, 0)) > maxAge {
			return 0, errors.New("initData устарел")
		}
	}

	var user struct {
		ID        int64  `json:"id"`
		FirstName string `json:"first_name"`
		LastName  string `json:"last_name"`
		Username  string `json:"username"`
	}
	if err := json.Unmarshal([]byte(q.Get("user")), &user); err != nil || user.ID == 0 {
		return 0, errors.New("в initData нет корректного user.id")
	}
	return user.ID, nil
}

// VerifyUser проверяет initData и возвращает id + имя автора подписи
// («Имя Фамилия», иначе @username). Имя из подписи достовернее того, что
// прислал клиент: его нельзя подделать и оно не теряется из-за кривого SDK.
func VerifyUser(botToken, initData string, maxAge time.Duration) (int64, string, error) {
	if botToken == "" {
		return 0, "", errors.New("токен бота не задан")
	}
	q, err := url.ParseQuery(initData)
	if err != nil {
		return 0, "", err
	}
	var user struct {
		ID        int64  `json:"id"`
		FirstName string `json:"first_name"`
		LastName  string `json:"last_name"`
		Username  string `json:"username"`
	}
	if err := json.Unmarshal([]byte(q.Get("user")), &user); err != nil || user.ID == 0 {
		return 0, "", errors.New("в initData нет корректного user.id")
	}
	id, err := VerifyInitData(botToken, initData, maxAge)
	if err != nil {
		return 0, "", err
	}
	name := strings.TrimSpace(user.FirstName + " " + user.LastName)
	if name == "" {
		name = user.Username
	}
	return id, name, nil
}
