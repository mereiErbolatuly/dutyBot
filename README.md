# DutyBot

Telegram-бот для честного распределения ежедневных дежурств между шестью жильцами.

Данные хранятся в PostgreSQL. При запуске бот сам создает необходимые таблицы и индексы.

## Как работает распределение

- Участники дежурят по фиксированной очереди без выравнивания по статистике.
- Во время отсутствия дежурит следующий доступный участник.
- После возвращения человек получает одно ближайшее дежурство и дальше идет по общей очереди.
- В полночь по часовому поясу `BOT_TIMEZONE` бот фиксирует новый день и публикует дежурного.

## Запуск

1. Создайте бота у [@BotFather](https://t.me/BotFather) и получите токен.
2. Скопируйте `.env.example` в `.env`, вставьте токен и задайте пароль локальной PostgreSQL.
3. Сначала запустите только PostgreSQL, чтобы при необходимости восстановить данные до запуска бота:

   ```bash
   docker compose up -d postgres
   ```

4. Подключитесь к ней по адресу `localhost:55432` (или порту `POSTGRES_PORT` из `.env`) и загрузите данные. Значения по умолчанию: база `dutybot`, пользователь `dutybot`, пароль `dutybot`. Порт доступен только с локального компьютера.
5. Запустите бота:

   ```bash
   docker compose up -d --build dutybot
   ```

6. Добавьте бота в групповой чат. Каждый из шести жильцов выполняет `/join Имя`.

Бот работает через long polling. Docker Compose поднимает PostgreSQL вместе с постоянным Docker volume и подключает бота к ней по внутреннему адресу `postgres:5432`.

Посмотреть состояние и логи:

```bash
docker compose ps
docker compose logs -f dutybot
```

## Развертывание на Northflank

1. Загрузите проект в GitHub.
2. В бесплатном Sandbox-проекте Northflank создайте PostgreSQL Addon.
3. Создайте Combined Service из GitHub-репозитория; Northflank автоматически использует `Dockerfile`.
4. Добавьте секреты `TELEGRAM_BOT_TOKEN`, `BOT_TIMEZONE=Asia/Almaty` и строку подключения базы как `DATABASE_URL`.
5. У сервиса должен быть один постоянно запущенный экземпляр. Выберите публичный HTTP-порт `8080`; health endpoint — `/healthz`.

Схема базы находится в `internal/store/migrations/001_init.sql` и применяется автоматически.

## Команды

- `/join Имя`, `/leave`, `/members`
- `/today`, `/week`
- `/absence 2026-09-01 2026-09-05`, `/absences`, `/absence_delete ID`
- `/report` — отчет за текущий и прошлый месяц, если есть данные
- `/help`

Для локального запуска без Docker:

```bash
TELEGRAM_BOT_TOKEN=... \
DATABASE_URL='postgresql://dutybot:password@localhost:5432/dutybot?sslmode=disable' \
BOT_TIMEZONE=Asia/Almaty go run .
```
