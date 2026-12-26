# Job Tracker API

REST API для учёта откликов на вакансии: компания, позиция, ссылка на вакансию,
вилка зарплат и текущий этап отбора от `applied` до `offer`/`rejected`.
У каждого пользователя свой набор откликов: доступ к чужим записям закрыт.

Стек: Go (стандартный `net/http`, `log/slog`), PostgreSQL 16, `pgx/v5`, JWT
(`github.com/golang-jwt/jwt/v5`, HS256), bcrypt, миграции в формате
[goose](https://github.com/pressly/goose).

## Структура проекта

```
cmd/api/                       точка входа: конфиг, slog, пул БД, graceful shutdown
internal/config/               загрузка настроек из env
internal/domain/               модели, DTO, статусы, доменные ошибки
internal/repository/postgres/  реализации репозиториев на pgx (users, applications, stages)
internal/service/              ApplicationService, StageService, AuthService, TokenManager, интерфейсы репозиториев
internal/handler/http/         роутинг net/http, JWT-middleware, JSON, логи, recover
migrations/                    SQL-миграции goose
docker-compose.yml             PostgreSQL 16 для локальной разработки
```

Слои связаны в одном направлении: `handler → service → repository → БД`.
Интерфейсы репозиториев объявлены в `internal/service`, реализации — в
`internal/repository/postgres`. Глобального состояния нет: логгер, пул
соединений, конфиг и менеджер токенов передаются явно.

## Статусы

`applied`, `screening`, `technical`, `final`, `offer`, `rejected`.
По умолчанию новая заявка получает `applied`.

## Запуск

### 1. Поднять базу

```bash
docker compose up -d
docker compose ps          # дождаться статуса healthy
```

### 2. Переменные окружения

```bash
cp .env.example .env
```

Приложение читает переменные из окружения процесса, `.env` само по себе не
загружается — экспортируйте значения или используйте `direnv`/`direnv export`:

```bash
set -a && source .env && set +a
```

| Переменная   | По умолчанию                                                             | Назначение                       |
|--------------|--------------------------------------------------------------------------|----------------------------------|
| `DB_DSN`     | `postgres://postgres:postgres@localhost:5432/job_tracker?sslmode=disable` | строка подключения к PostgreSQL  |
| `HTTP_PORT`  | `8080`                                                                   | порт HTTP-сервера                |
| `JWT_SECRET` | — (обязательна)                                                          | секрет подписи JWT; без него сервер не стартует |

Для локальной разработки секрет можно сгенерировать так:
`openssl rand -hex 32`.

### 3. Применить миграции

```bash
go install github.com/pressly/goose/v3/cmd/goose@latest

goose -dir migrations postgres "postgres://postgres:postgres@localhost:5432/job_tracker?sslmode=disable" up
```

Откат: `goose -dir migrations postgres "<DSN>" down`.

Миграция `00002_users.sql` создаёт таблицу `users` и добавляет в `applications`
обязательную колонку `user_id` (внешний ключ на `users.id`, `ON DELETE CASCADE`,
индекс по `user_id`). Если в таблице `applications` уже есть строки, миграция
упадёт на `NOT NULL` без значения по умолчанию — на чистой базе проблемы нет;
для существующих данных нужно вручную проставить владельца или очистить таблицу.

Не применяйте файл миграции через `psql`: в goose-файле есть секция
`-- +goose Down`, и `psql` выполнит её тоже, удалив таблицу.

### 4. Запустить сервер

```bash
go run ./cmd/api
```

Логи — JSON в stdout, каждый запрос пишется с методом, путём, статусом и
длительностью. По `SIGINT`/`SIGTERM` сервер дренирует соединения с таймаутом
5 секунд.

### 5. Проверки

```bash
go build ./...
go vet ./...
go test -race ./...
```

## Эндпоинты

Публичные:

| Метод  | Путь            | Успех | Ошибки         |
|--------|-----------------|-------|----------------|
| `POST` | `/auth/register`| 201   | 400, 409, 422  |
| `POST` | `/auth/login`   | 200   | 400, 401, 422  |

Требуют `Authorization: Bearer <token>`:

| Метод    | Путь                 | Успех | Ошибки                   |
|----------|----------------------|-------|--------------------------|
| `POST`   | `/applications`      | 201   | 400, 401, 422, 500       |
| `GET`    | `/applications`      | 200   | 401, 422, 500            |
| `GET`    | `/applications/{id}` | 200   | 400, 401, 404, 500       |
| `PUT`    | `/applications/{id}` | 200   | 400, 401, 404, 422, 500  |
| `DELETE` | `/applications/{id}` | 204   | 400, 401, 404, 500       |
| `POST`   | `/applications/{id}/stages` | 201 | 400, 401, 404, 422, 500 |
| `GET`    | `/applications/{id}/stages` | 200 | 400, 401, 404, 500      |

Список возвращается как `{"applications": [...], "total": N}`.

### Этапы собеседований

`POST /applications/{id}/stages` добавляет этап и в той же транзакции двигает
статус отклика. Тело запроса:

```json
{
  "stage_type": "screening",
  "stage_date": "2026-01-02T15:04:05Z",
  "result": "passed",
  "notes": "короткий созвон с рекрутером"
}
```

- `stage_type` — `screening`, `technical`, `final`, `offer`, `rejected`;
- `stage_date` — обязательный timestamp в формате RFC3339;
- `result`, `notes` — необязательные строки (пустые значения превращаются в `null`).

Маппинг типа этапа в статус отклика: `screening → screening`,
`technical → technical`, `final → final`, `offer → offer`,
`rejected → rejected`.

Правила переходов (проверяются в `service` внутри транзакции с
`SELECT ... FOR UPDATE`):

- статус двигается только вперёд: `applied (1) → screening (2) → technical (3) → final (4) → offer (5)`;
- из `technical` нельзя вернуться в `screening` и нельзя повторно выставить `technical`;
- `rejected` можно поставить из любого статуса, кроме `offer`;
- из `offer` и `rejected` переходы запрещены.

Нарушение правил перехода возвращает `422` в едином формате ошибок с полем
`status`. Этап и статус пишутся атомарно: при любой ошибке транзакция
откатывается.

`GET /applications/{id}/stages` возвращает историю этапов отклика, отсортированную
по `stage_date` по возрастанию, в виде `{"stages": [...], "total": N}`.
Оба эндпоинта доступны только владельцу отклика; чужая или несуществующая
заявка даёт `404 Not Found`.

### Формат ошибок

Все ошибки API возвращаются в едином JSON-формате:

```json
{
  "error": {
    "code": "VALIDATION_ERROR",
    "message": "validation failed",
    "fields": {
      "company": "is required",
      "position": "is required"
    }
  }
}
```

`fields` присутствует только в ошибках валидации полей (422). Коды ошибок:

| HTTP | `code`            | Когда                                                 |
|------|-------------------|-------------------------------------------------------|
| 400  | `BAD_REQUEST`     | невалидный JSON, неизвестные поля, некорректный id   |
| 401  | `UNAUTHORIZED`    | нет/невалидный токен, неверные email или пароль       |
| 404  | `NOT_FOUND`       | отклик не найден, принадлежит другому пользователю или маршрут не существует |
| 405  | `METHOD_NOT_ALLOWED` | метод не поддерживается для маршрута               |
| 408  | `REQUEST_TIMEOUT` | запрос отменён или истёк по таймауту                  |
| 409  | `CONFLICT`        | email уже зарегистрирован                             |
| 422  | `VALIDATION_ERROR`| нарушены правила валидации данных                     |
| 500  | `INTERNAL_ERROR`  | внутренняя ошибка сервера                             |

### Аутентификация

- `POST /auth/register` принимает `{"email": "...", "password": "..."}`,
  возвращает `201` с `{"id", "email", "created_at"}`. Пароль хранится как bcrypt-хеш
  (`bcrypt.DefaultCost`). `email` приводится к нижнему регистру, минимальная длина
  пароля — 8 символов. Повторная регистрация того же email — `409 Conflict`.
- `POST /auth/login` принимает те же поля, возвращает `{"token": "..."}`.
  Токен — JWT HS256 со сроком жизни 24 часа и claim `user_id`. Неверный email и
  неверный пароль дают одинаковый ответ `401 Unauthorized: invalid email or password`.
- Для регистрации и входа проверяются формат `email` и длина пароля (не менее 8
  символов); при нарушении возвращается `422` с ошибками в `fields`.
- Все маршруты `/applications*` закрыты `AuthMiddleware`: без заголовка
  `Authorization: Bearer <token>` или с невалидным/просроченным токеном — `401`.
- Отклики принадлежат владельцу. Список и выборка фильтруются по `user_id` из
  токена; обращение к чужой записи возвращает `404 Not Found`.

Правила валидации откликов:

- `company` и `position` обязательны, обрезаются от пробелов по краям;
- `status` — одно из значений выше (в `POST` по умолчанию `applied`);
- `salary_min`/`salary_max` — неотрицательные, `salary_min <= salary_max`;
- `vacancy_url` — абсолютный http(s)-адрес или `null`.

При нарушении правил проверяются все поля сразу, ошибки собираются в map
`fields`, ответ — `422 Unprocessable Entity`. Невалидный синтаксис JSON и
неизвестные поля — `400 Bad Request`.

`PUT` заменяет все изменяемые поля. Если `status` не передан, текущий статус
сохраняется. Если `status` передан, переход проверяется по тем же правилам
воронки, что и для этапов (`ValidateStatusTransition`), внутри транзакции с
`SELECT ... FOR UPDATE`: откат назад, повтор текущего статуса и переход из
`offer`/`rejected` возвращают `422`. В `POST /applications` пустой `status`
по-прежнему означает `applied`, явно переданный валидный статус сохраняется.

Ошибки роутера `404 Not Found` и `405 Method Not Allowed` (неизвестный путь или
неподдерживаемый метод) возвращаются в том же JSON-формате с кодами
`NOT_FOUND` и `METHOD_NOT_ALLOWED`.

### Фильтрация

`GET /applications?status=technical` возвращает только отклики текущего
пользователя с указанным статусом. Без параметра `status` возвращаются все
отклики. Неизвестный статус в query — `422` с ошибкой в поле `status`.

## Примеры

Регистрация:

```bash
curl -i -X POST http://localhost:8080/auth/register \
  -H 'Content-Type: application/json' \
  -d '{
    "email": "user@example.com",
    "password": "secret-password"
  }'
```

Вход и получение токена:

```bash
curl -X POST http://localhost:8080/auth/login \
  -H 'Content-Type: application/json' \
  -d '{
    "email": "user@example.com",
    "password": "secret-password"
  }'
# => {"token":"eyJhbGciOiJIUzI1NiIs..."}

TOKEN='eyJhbGciOiJIUzI1NiIs...'
```

Создать заявку (токен передаётся в заголовке `Authorization: Bearer <token>`):

```bash
curl -X POST http://localhost:8080/applications \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{
    "company": "Avito",
    "position": "Go Developer",
    "vacancy_url": "https://career.avito.ru/vacancy/123",
    "salary_min": 250000,
    "salary_max": 350000,
    "status": "applied"
  }'
```

Получить список своих заявок:

```bash
curl http://localhost:8080/applications \
  -H "Authorization: Bearer $TOKEN"
```

Отфильтровать по статусу:

```bash
curl 'http://localhost:8080/applications?status=technical' \
  -H "Authorization: Bearer $TOKEN"
```

Пример ответа с ошибкой валидации (`422`):

```json
{
  "error": {
    "code": "VALIDATION_ERROR",
    "message": "validation failed",
    "fields": {
      "vacancy_url": "must be an absolute http(s) URL",
      "salary_max": "must be greater than or equal to salary_min"
    }
  }
}
```

Пример ошибки с неизвестным статусом в фильтре (`422`):

```json
{
  "error": {
    "code": "VALIDATION_ERROR",
    "message": "validation failed",
    "fields": {
      "status": "must be one of: applied, screening, technical, final, offer, rejected"
    }
  }
}
```

Пример ошибки без `fields` (`404`):

```json
{
  "error": {
    "code": "NOT_FOUND",
    "message": "application not found"
  }
}
```

Получить одну заявку (подставьте `id` из ответа на создание):

```bash
curl http://localhost:8080/applications/6f1c1f0e-0d3a-4a3c-9f0b-1f2e3d4c5b6a \
  -H "Authorization: Bearer $TOKEN"
```

Обновить заявку:

```bash
curl -X PUT http://localhost:8080/applications/6f1c1f0e-0d3a-4a3c-9f0b-1f2e3d4c5b6a \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{
    "company": "Avito",
    "position": "Go Developer",
    "vacancy_url": "https://career.avito.ru/vacancy/123",
    "salary_min": 280000,
    "salary_max": 350000,
    "status": "technical"
  }'
```

Удалить заявку:

```bash
curl -i -X DELETE http://localhost:8080/applications/6f1c1f0e-0d3a-4a3c-9f0b-1f2e3d4c5b6a \
  -H "Authorization: Bearer $TOKEN"
```

Добавить этап собеседования (статус отклика обновится в той же транзакции):

```bash
curl -i -X POST http://localhost:8080/applications/6f1c1f0e-0d3a-4a3c-9f0b-1f2e3d4c5b6a/stages \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{
    "stage_type": "screening",
    "stage_date": "2026-01-02T15:04:05Z",
    "result": "passed",
    "notes": "короткий созвон с рекрутером"
  }'
```

Попытка откатить статус назад (например, `technical → screening`) вернёт `422`:

```json
{
  "error": {
    "code": "VALIDATION_ERROR",
    "message": "validation failed",
    "fields": {
      "status": "cannot transition from technical to screening"
    }
  }
}
```

Получить историю этапов отклика:

```bash
curl http://localhost:8080/applications/6f1c1f0e-0d3a-4a3c-9f0b-1f2e3d4c5b6a/stages \
  -H "Authorization: Bearer $TOKEN"
```

## Что не входит в текущий этап

Пагинация списка, фильтры по компании, refresh-токены и logout,
смена/сброс пароля, метрики, интеграционные тесты с реальной БД.

`internal/handler/http/smoke_test.go` проверяет роутинг, JWT-middleware,
JSON-контракт, единый формат ошибок, фильтрацию по статусу, изоляцию откликов
и маппинг ошибок на подставных сервисах; `internal/service/auth_test.go` —
bcrypt, конфликт email, одинаковые ошибки входа и валидацию токенов;
`internal/service/application_test.go` — сбор ошибок валидации по всем полям
и фильтрацию; `internal/service/stage_test.go` — полную матрицу переходов
статусов (включая `rejected` и `offer`) и поведение сервиса этапов.
Запуск: `go test -race ./...`.
