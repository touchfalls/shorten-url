# curly

Анонимный сервис сокращения ссылок на Go и React. Посетители создают ссылки без регистрации, не получают cookie и не передают персональные данные. Для хранения ссылок, досрочного отключения и закрытой панели модерации `/_curlz/admin` используется PostgreSQL (локальный базовый режим также работает на Redis).

---

## Быстрый запуск локально

Установите **Docker Desktop**, откройте терминал в папке проекта и выполните:

```bash
docker compose up -d --build
```

Откройте [http://localhost:3000](http://localhost:3000), вставьте длинную ссылку и нажмите «Сократить».

---

## Переменные окружения

Образец файла `.env` лежит в [`api/.env.example`](../api/.env.example):

| Параметр | По умолчанию | Что означает |
| --- | --- | --- |
| `APP_PORT` | `:3000` | Порт HTTP-сервера |
| `DOMAIN` | `localhost:3000` | Домен в генерируемых коротких ссылках |
| `API_QUOTA` | `10` | Лимит созданий за 30 минут (досрочное отключение активной ссылки возвращает `+1` слот) |
| `DB_ADDR`, `DB_PASS` | `db:6379`, *(пусто)* | Адрес и пароль Redis для базового режима без PostgreSQL |
| `CURLZ_USERNAME`, `CURLZ_PASSWORD` | *(пусто)* | Опциональный HTTP Basic Auth для приватного Redis-режима |
| `DATABASE_URL` | *(пусто)* | Строка подключения к PostgreSQL — включает хранилище ссылок, self-disable и `/_curlz/admin` |
| `CURLY_ORIGIN` | *(авто по `DOMAIN`)* | Разрешённый Origin для защиты от CSRF (для локального Vite: `http://localhost:5173`) |
| `CURLY_ADMIN_PASSWORD` | *(пусто)* | Пароль владельца для входа в закрытую панель модерации `/_curlz/admin` (если пусто — панель выключена) |
| `CURLY_OPERATOR_NAME` | *(пусто)* | Имя / статус владельца сайта в подвале (ст. 10 № 149-ФЗ) |
| `CURLY_CONTACT_EMAIL` | *(пусто)* | Контактный email для жалоб на ссылки и юридически значимых обращений |
| `CURLY_PROXY_HEADER` | *(пусто)* | Заголовок прокси для подсчёта лимита (`CF-Connecting-IP` за Cloudflare Tunnel, `X-Forwarded-For` за Caddy) |

---

## Анонимный режим и модерация

- **Без сбора персональных данных**: на сайте нет регистрации, таблиц пользователей, email-адресов, рекламных/аналитических трекеров и пользовательских cookie. IP-адреса не пишутся в PostgreSQL и журналы приложения (для защиты от спама используется временный хэш в оперативной памяти со случайной солью).
- **Досрочное отключение одноразовых ссылок**: при создании ссылки сервер выдаёт случайный одноразовый `manage_token` (в БД хранится только `SHA-256` хэш). Браузер сохраняет недавние ссылки локально в `localStorage` и позволяет отключить любую из них — короткое имя освобождается, а квота увеличивается на `+1`.
- **Закрытая панель модерации (`/_curlz/admin`)**: не отображается в публичном меню. Задайте длинный `CURLY_ADMIN_PASSWORD` в `.env`, откройте `/_curlz/admin` и войдите по паролю (защита от перебора 5 попыток / 15 минут, `HttpOnly; SameSite=Strict` cookie). В панели доступны сводка, поиск по короткому имени и целевому URL, фильтры и мгновенное отключение/восстановление любой ссылки.

---

## Деплой на VPS (`deploy/vps/compose.yaml`)

Compose-файл [`deploy/vps/compose.yaml`](../deploy/vps/compose.yaml) поддерживает два публичных профиля:

- **`--profile public` (Caddy с авто-HTTPS на портах 80/443)** — для отдельной ВМ (например, Cloud.ru Free Tier или любой VPS в РФ). Укажите `CURLY_PROXY_HEADER=X-Forwarded-For` и направьте A-запись домена напрямую на IP сервера.
- **`--profile tunnel` (Cloudflare Tunnel без занятия портов 80/443)** — для VPS, на котором порты 80/443 уже заняты другими сервисами. Укажите `CURLY_PROXY_HEADER=CF-Connecting-IP` и сохраните токен туннеля в `/opt/curly/tunnel.token`.

Пример `/opt/curly/.env` (права `0600`):

```env
CURLY_IMAGE=curly-vps:local
CURLY_DOMAIN=go.curlz.xyz
POSTGRES_PASSWORD=СЛУЧАЙНЫЙ_ДЛИННЫЙ_ПАРОЛЬ
DATABASE_URL=postgres://curly:СЛУЧАЙНЫЙ_ДЛИННЫЙ_ПАРОЛЬ@postgres:5432/curly?sslmode=disable
CURLY_ADMIN_PASSWORD=ДЛИННЫЙ_ПАРОЛЬ_АДМИНИСТРАТОРА
CURLY_OPERATOR_NAME=Фамилия Имя Отчество (самозанятый)
CURLY_CONTACT_EMAIL=ellahwood.portly854@aleeas.com
CURLY_PROXY_HEADER=CF-Connecting-IP
```

Запуск:
```bash
cd /opt/curly
docker compose --profile tunnel up -d
# либо с прямым Caddy HTTPS:
docker compose --profile public up -d
```
