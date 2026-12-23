# Job Tracker API

REST API для учёта откликов на вакансии: компания, позиция, ссылка на вакансию,
вилка зарплат и текущий этап отбора от `applied` до `offer`/`rejected`.

Стек: Go (стандартный `net/http`, `log/slog`), PostgreSQL 16, `pgx/v5`, миграции
в формате [goose](https://github.com/pressly/goose).

## Структура проекта

```
cmd/api/                       точка входа: конфиг, slog, пул БД, graceful shutdown
internal/config/               загрузка настроек из env
internal/domain/               модели, DTO, статусы, доменные ошибки
internal/repository/postgres/  интерфейс ApplicationRepository и реализация на pgx
internal/service/              ApplicationService: валидация и бизнес-логика
internal/handler/http/         роутинг net/http, JSON, middleware (логи, recover)
migrations/                    SQL-миграции goose
docker-compose.yml             PostgreSQL 16 для локальной разработки
```

Слои связаны в одном направлении: `handler → service → repository → БД`.
Интерфейсы объявлены на стороне потребителя-соседа, глобального состояния нет:
логгер, пул соединений и конфиг передаются явно.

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

| Переменная  | По умолчанию                                                       | Назначение                  |
|-------------|--------------------------------------------------------------------|-----------------------------|
| `DB_DSN`    | `postgres://postgres:postgres@localhost:5432/job_tracker?sslmode=disable` | строка подключения к PostgreSQL |
| `HTTP_PORT` | `8080`                                                             | порт HTTP-сервера           |

### 3. Применить миграции

```bash
go install github.com/pressly/goose/v3/cmd/goose@latest

goose -dir migrations postgres "postgres://postgres:postgres@localhost:5432/job_tracker?sslmode=disable" up
```

Откат: `goose -dir migrations postgres "<DSN>" down`.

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
```

## Эндпоинты

| Метод    | Путь                 | Успех | Ошибки              |
|----------|----------------------|-------|---------------------|
| `POST`   | `/applications`      | 201   | 400                 |
| `GET`    | `/applications`      | 200   | 500                 |
| `GET`    | `/applications/{id}` | 200   | 400, 404, 500       |
| `PUT`    | `/applications/{id}` | 200   | 400, 404, 500       |
| `DELETE` | `/applications/{id}` | 204   | 400, 404, 500       |

Тело ошибки: `{"error": "..."}`. Список возвращается как
`{"applications": [...], "total": N}`.

Правила валидации:

- `company` и `position` обязательны, обрезаются от пробелов по краям;
- `status` — одно из значений выше (в `POST` по умолчанию `applied`);
- `salary_min`/`salary_max` — неотрицательные, `salary_min <= salary_max`;
- `vacancy_url` — абсолютный http(s)-адрес или `null`.

`PUT` заменяет все изменяемые поля. Если `status` не передан, текущий статус
сохраняется.

## Примеры

Создать заявку:

```bash
curl -X POST http://localhost:8080/applications \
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

Получить список:

```bash
curl http://localhost:8080/applications
```

Получить одну заявку (подставьте `id` из ответа на создание):

```bash
curl http://localhost:8080/applications/6f1c1f0e-0d3a-4a3c-9f0b-1f2e3d4c5b6a
```

Обновить заявку:

```bash
curl -X PUT http://localhost:8080/applications/6f1c1f0e-0d3a-4a3c-9f0b-1f2e3d4c5b6a \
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
curl -i -X DELETE http://localhost:8080/applications/6f1c1f0e-0d3a-4a3c-9f0b-1f2e3d4c5b6a
```

## Что не входит в этап 1

Аутентификация, пагинация списка, фильтры по статусу и компании, метрики,
интеграционные тесты с реальной БД. Коллекция возвращается целиком, новые поля
добавляются без изменения существующего контракта.

`internal/handler/http/smoke_test.go` проверяет роутинг, JSON-контракт и
маппинг ошибок на подставном сервисе — запуск: `go test ./...`.
