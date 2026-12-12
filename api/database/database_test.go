// Тесты пакета database проверяют инициализацию клиента Redis:
//   - TestCreateClient: корректное чтение переменных окружения DB_ADDR и DB_PASS
//     и передачу номера базы данных (0 для ссылок, 1 для лимитов и счётчика) в настройки клиента.
package database

import "testing"

// TestCreateClient проверяет, что CreateClient формирует *redis.Client
// с адресом из DB_ADDR, паролем из DB_PASS и переданным номером БД.
func TestCreateClient(t *testing.T) {
	t.Setenv("DB_ADDR", "127.0.0.1:6399")
	t.Setenv("DB_PASS", "secret-pass")

	for _, dbNo := range []int{0, 1} {
		client := CreateClient(dbNo)
		defer client.Close()

		opts := client.Options()
		if opts.Addr != "127.0.0.1:6399" {
			t.Errorf("db %d: Addr = %q, want %q", dbNo, opts.Addr, "127.0.0.1:6399")
		}
		if opts.Password != "secret-pass" {
			t.Errorf("db %d: Password = %q, want %q", dbNo, opts.Password, "secret-pass")
		}
		if opts.DB != dbNo {
			t.Errorf("db %d: DB = %d, want %d", dbNo, opts.DB, dbNo)
		}
	}
}
