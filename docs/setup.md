# curly

Сервис для сокращения ссылок на Go и React. Docker Compose запускает локальную версию с Redis одной командой. Для личного кабинета используются Clerk и PostgreSQL.

---

## Что понадобится

Только **Docker Desktop** (бесплатный):
- Скачайте и установите с [docker.com/products/docker-desktop](https://www.docker.com/products/docker-desktop/) (есть для macOS и Windows).
- После установки **откройте приложение Docker Desktop** и дождитесь, пока оно запустится (внизу или в верхней панели появится статус *Running*).

---

## Запуск за 3 шага

### 1. Скачайте проект
Выберите удобный способ:
- **Без Git:** нажмите на GitHub зелёную кнопку **Code → Download ZIP** и распакуйте архив в любую папку.
- **Через Git:**
  ```bash
  git clone https://github.com/touchfalls/shorten-url.git
  cd shorten-url
  ```

### 2. Откройте терминал в папке проекта
- **macOS:** откройте «Терминал», введите `cd ` (с пробелом), перетащите папку проекта в окно терминала и нажмите `Enter`.
- **Windows:** откройте папку проекта, кликните в адресную строку проводника, введите `cmd` и нажмите `Enter`.

### 3. Запустите сервис
Выполните команду:
```bash
docker compose up -d --build
```
Docker соберёт React-интерфейс и запустит Go-сервер с Redis. Откройте [http://localhost:3000](http://localhost:3000), вставьте длинную ссылку и нажмите «Сократить».

---

## Как пользоваться

В форме можно указать короткое имя и срок жизни. Когда появится результат, нажмите «Копировать». Те же действия доступны через API.

### Создать короткую ссылку

Выполните в терминале (или отправьте `POST`-запрос через Postman / Insomnia):

```bash
curl -X POST http://localhost:3000/api/v1 \
  -H "Content-Type: application/json" \
  -d '{"url": "https://example.com"}'
```

Можно указать своё короткое имя (`short`) и срок жизни ссылки в часах (`expiry`, по умолчанию — `24`):

```bash
curl -X POST http://localhost:3000/api/v1 \
  -H "Content-Type: application/json" \
  -d '{"url": "https://example.com", "short": "my-link", "expiry": 48}'
```

В ответ придёт JSON с готовой короткой ссылкой:

```json
{
  "url": "https://example.com",
  "short": "localhost:3000/my-link",
  "expiry": 48,
  "rate_limit": 9,
  "rate_limit_reset": 29
}
```

### Открыть короткую ссылку

Просто вставьте полученный адрес (например, `http://localhost:3000/my-link`) в браузер — вас автоматически перенаправит на исходный сайт.

---

## Полезные команды

- **Остановить сервис:**
  ```bash
  docker compose down
  ```
- **Посмотреть, что происходит внутри (логи):**
  ```bash
  docker compose logs -f
  ```
  *(Выход из логов: `Ctrl + C`.)*

---

## Настройки (необязательно)

По умолчанию всё уже настроено в `docker-compose.yml`, ничего менять не нужно:

| Параметр | По умолчанию | Что означает |
| --- | --- | --- |
| `APP_PORT` | `:3000` | Порт, на котором работает сервис |
| `DOMAIN` | `localhost:3000` | Домен в сгенерированных коротких ссылках |
| `API_QUOTA` | `10` | Сколько ссылок можно создать с одного IP за 30 минут |
| `DB_ADDR` | `db:6379` | Адрес Redis внутри Docker |
| `DB_PASS` | *(пусто)* | Пароль от Redis |
| `CURLZ_USERNAME`, `CURLZ_PASSWORD` | *(пусто)* | Если задать оба значения, форма и создание ссылок требуют входа |
| `CLERK_PUBLISHABLE_KEY` | *(пусто)* | Публичный ключ Clerk для входа по почте |
| `DATABASE_URL` | *(пусто)* | Строка подключения к PostgreSQL для аккаунтов и статистики |

Если захотите поменять значения, создайте файл `.env` в корне проекта (пример переменных есть в `api/.env.example`) и перезапустите `docker compose up -d`.

## Разработка интерфейса

Запустите локальный API через Docker Compose, затем выполните `npm ci` и `npm run dev` в каталоге `web/`. Vite откроет интерфейс на `http://localhost:5173` и направит запросы создания ссылок на порт 3000. Для разработки через Vite используйте настройки Compose по умолчанию.

## Личный кабинет

В режиме с аккаунтами пользователи входят по одноразовому коду из письма. Чтобы включить его локально, создайте отдельное приложение Clerk Development. В настройках входа включите email и проверку кодом, отключите пароль и лишние способы входа. Укажите `CLERK_PUBLISHABLE_KEY` с префиксом `pk_test_` и `DATABASE_URL` тестовой базы PostgreSQL в корневом `.env`, затем запустите `docker compose up -d --build`. Если открываете интерфейс Vite, задайте `CLERK_ORIGIN=http://localhost:5173` для локального Go-сервиса и перезапустите его.

Clerk хранит аккаунты. В PostgreSQL сохраняются идентификатор владельца, исходный и короткий адреса, даты создания и окончания срока, а также число переходов. Истёкшие ссылки остаются в истории со статистикой. Каждый пользователь видит только свои ссылки и может создавать их в пределах личной квоты. Готовые короткие ссылки открываются без входа.

Стандартный локальный запуск без этих переменных использует существующий Redis. При первом запуске режима с аккаунтами сервис создаёт таблицы в указанной базе PostgreSQL. Ранее созданные в Redis ссылки остаются доступны через локальный запуск с Redis.

## Деплой на go.curlz.xyz

### VPS с уже работающим веб-сервером

Compose-файл для VPS лежит в [`deploy/vps/compose.yaml`](../deploy/vps/compose.yaml). Он запускает отдельный проект `curly`. Для установки загрузите собранный образ приложения на сервер и сохраните Compose-файл в каталоге `/opt/curly` с правами `0700`. Укажите тег загруженного образа как `CURLY_IMAGE` в корневом `.env` этого каталога с правами `0600`.

- Для просмотра через SSH запустите в `/opt/curly` команду `docker compose --profile preview up -d`. Приложение на VPS доступно на `127.0.0.1:18083`. Подключите SSH-перенаправление `-L 127.0.0.1:13001:127.0.0.1:18083` и откройте `http://localhost:13001`.
- Для публикации создайте отдельный Cloudflare Tunnel с маршрутом `go.curlz.xyz` на `http://api:3000`. Сохраните его токен в `/opt/curly/tunnel.token`. Каталог с правами `0700` закрывает доступ с хоста, а файл с правами `0444` позволяет контейнеру прочитать примонтированный токен.
- Добавьте в `.env` ключ `CLERK_PUBLISHABLE_KEY` из production-окружения Clerk с входом по коду из письма, случайный `POSTGRES_PASSWORD` для локального PostgreSQL и `DATABASE_URL` вида `postgres://curly:ПАРОЛЬ@postgres:5432/curly?sslmode=disable`. Если пароль содержит спецсимволы, закодируйте их в URL. Запустите `docker compose --profile public up -d`. PostgreSQL хранит данные в отдельном томе `curly_postgres-data`.

Cloudflare Tunnel подключается к VPS исходящим соединением. Публичный профиль не занимает порты Nginx и не публикует PostgreSQL. [Настройка Cloudflare Tunnel](https://developers.cloudflare.com/tunnel/get-started/), [Настройка Clerk](https://clerk.com/docs/guides/development/deployment/production)

### Render

1. Создайте проект Neon Free рядом с регионом хостинга. Возьмите строку подключения к PostgreSQL с TLS и укажите `sslmode=verify-full` в её параметрах. Это секрет `DATABASE_URL`.
2. Создайте production-окружение Clerk для `go.curlz.xyz`. В настройках входа оставьте email и проверку кодом. В Cloudflare добавьте записи из раздела Domains в Clerk. Возьмите публичный ключ `CLERK_PUBLISHABLE_KEY` с префиксом `pk_live_`.
3. Импортируйте `render.yaml` в Render как Blueprint из ветки `deploy/curlz`. Заполните `DATABASE_URL` и `CLERK_PUBLISHABLE_KEY` в настройках сервиса.
4. Добавьте `go.curlz.xyz` в Custom Domains сервиса. В Cloudflare создайте запись CNAME с именем `go`, значением выданного Render адреса и режимом DNS only. Подтвердите домен в Render и дождитесь сертификата HTTPS.
5. Откройте `https://go.curlz.xyz`, зарегистрируйтесь по почте, создайте ссылку, откройте её в приватном окне и обновите статистику в «Моих ссылках».

Render Free засыпает после 15 минут простоя, поэтому первый запрос может занять около минуты. [Render Free](https://render.com/docs/free), [Neon Free](https://neon.com/pricing), [Публикация Clerk](https://clerk.com/docs/guides/development/deployment/production)

### Fly.io

`fly.toml` использует тот же Dockerfile. После создания приложения Fly установите `DATABASE_URL` и `CLERK_PUBLISHABLE_KEY` через Fly Secrets. Деплой одной машины выполняется командой `fly deploy -a ИМЯ_ПРИЛОЖЕНИЯ --ha=false`. Добавьте сертификат командой `fly certs add go.curlz.xyz -a ИМЯ_ПРИЛОЖЕНИЯ` и внесите в Cloudflare DNS-записи, которые выдаст Fly.

Для ежемесячных $5 по Fly Free нужно добавить карту. При превышении лимита Fly переключает организацию на платный режим и выставляет счёт за потребление месяца. Для запуска без карты используйте Render Free. [Условия Fly.io Free](https://docs.fly.io/about/free-plan)

---

## Если что-то пошло не так

- **Ошибка `failed to connect to the docker API` / `Cannot connect to the Docker daemon`**
  Docker Desktop не запущен. Откройте его из списка программ, подождите 10–20 секунд и повторите `docker compose up -d --build`.
- **Ошибка про занятый порт (`port is already allocated`)**
  На компьютере уже запущено что-то на порту `3000` или `6379`. Закройте ту программу или поменяйте внешний порт в `docker-compose.yml` (например, `"3001:3000"`).
- **Ответ `Rate limit exceeded`**
  Исчерпан лимит запросов за 30 минут (`API_QUOTA`). Подождите указанное в `rate_limit_reset` количество минут.
