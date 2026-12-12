// Тесты пакета helpers проверяют вспомогательные функции нормализации и валидации URL:
//   - TestEnforceHTTP: добавление схемы "http://", если протокол не указан, и сохранение уже существующих "http://" / "https://".
//   - TestRemoveDomainError: защиту от циклического сокращения ссылок на собственный домен сервиса (DOMAIN),
//     включая варианты с протоколом, префиксом "www." и путём, а также разрешение сторонних доменов и других портов.
package helpers

import "testing"

// TestEnforceHTTP проверяет, что EnforceHTTP добавляет "http://" к URL без схемы
// и не изменяет ссылки, которые уже начинаются с "http://" или "https://".
func TestEnforceHTTP(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "без схемы добавляется http://",
			in:   "example.com/path?a=1",
			want: "http://example.com/path?a=1",
		},
		{
			name: "http:// остаётся без изменений",
			in:   "http://example.com",
			want: "http://example.com",
		},
		{
			name: "https:// остаётся без изменений",
			in:   "https://example.com/secure",
			want: "https://example.com/secure",
		},
		{
			name: "пустая строка получает префикс http://",
			in:   "",
			want: "http://",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := EnforceHTTP(tt.in); got != tt.want {
				t.Errorf("EnforceHTTP(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

// TestRemoveDomainError проверяет защиту от сокращения ссылок на собственный домен сервиса (DOMAIN):
// функция должна возвращать false для самого домена (в любом виде) и true для любых других доменов.
func TestRemoveDomainError(t *testing.T) {
	t.Setenv("DOMAIN", "localhost:3000")

	tests := []struct {
		name string
		url  string
		want bool
	}{
		{
			name: "точное совпадение с DOMAIN запрещено",
			url:  "localhost:3000",
			want: false,
		},
		{
			name: "DOMAIN с http:// запрещён",
			url:  "http://localhost:3000",
			want: false,
		},
		{
			name: "DOMAIN с https:// и путём запрещён",
			url:  "https://localhost:3000/abc123",
			want: false,
		},
		{
			name: "DOMAIN с www. и путём запрещён",
			url:  "http://www.localhost:3000/short",
			want: false,
		},
		{
			name: "сторонний домен разрешён",
			url:  "https://example.com/page",
			want: true,
		},
		{
			name: "DOMAIN в пути стороннего сайта разрешён",
			url:  "https://example.com/localhost:3000",
			want: true,
		},
		{
			name: "другой порт на том же хосте разрешён",
			url:  "http://localhost:4000/page",
			want: true,
		},
		{
			name: "поддомен разрешён",
			url:  "http://sub.localhost:3000/page",
			want: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := RemoveDomainError(tt.url); got != tt.want {
				t.Errorf("RemoveDomainError(%q) = %v, want %v", tt.url, got, tt.want)
			}
		})
	}
}
