# Билет на встречу

Организатор публикует встречу с лимитом мест. Участник бронирует место и получает подписанный QR-билет. Контролёр отмечает проход, а организатор видит сводку и выгружает список проходов.

**Booking** и **Tickets** работают на Go и Gin. Запросы PostgreSQL генерирует sqlc, схемы обновляет Flyway. Kafka передаёт событие подтверждения, а Vault Transit хранит закрытый ключ Ed25519 и подписывает билет. GitHub Actions запускает проверки на pull request.

## Развёртывание

На машине нужен Docker с Compose. Для локального запуска тестов нужен Go версии из `tickets/go.mod` или новее. На учебном стенде сервисы слушают только 127.0.0.1. PostgreSQL использует временное хранилище, Vault работает в dev-режиме. Остановка PostgreSQL теряет записи, перезапуск Vault создаёт новый ключ. Чтобы начать чистый демонстрационный сеанс, пересоздайте стенд целиком.

```bash
docker compose up -d --build --wait
curl -fsS http://127.0.0.1:18080/health
curl -fsS http://127.0.0.1:18081/health
```

Перед запуском приложений Compose применяет две независимые истории миграций. Следующие команды проверяют миграции и повторный запуск.

```bash
docker compose run --rm migrate-booking validate
docker compose run --rm migrate-tickets validate
docker compose run --rm migrate-booking migrate
docker compose run --rm migrate-tickets migrate
```

## Бронь, билет и проход

Укажите будущие начало и окончание встречи в RFC 3339. Утилита `jq` извлекает идентификаторы из ответов.

```bash
BOOKING=http://127.0.0.1:18080
TICKETS=http://127.0.0.1:18081
STARTS_AT=2027-04-01T15:00:00+05:00
ENDS_AT=2027-04-01T17:00:00+05:00

MEETING=$(curl -fsS "$BOOKING/events" \
  -H 'Authorization: Bearer demo-organizer' -H 'Content-Type: application/json' \
  -d "{\"name\":\"Go Meetup\",\"address\":\"Екатеринбург\",\"starts_at\":\"$STARTS_AT\",\"ends_at\":\"$ENDS_AT\",\"capacity\":30}" |
  jq -er .id)
curl -fsS -X POST "$BOOKING/events/$MEETING/publish" -H 'Authorization: Bearer demo-organizer'
curl -fsS "$BOOKING/events"
BOOKING_ID=$(curl -fsS -X POST "$BOOKING/events/$MEETING/bookings" \
  -H 'Authorization: Bearer demo-participant' | jq -er .booking_id)

curl -fsS "$TICKETS/bookings/$BOOKING_ID/ticket" \
  -H 'Authorization: Bearer demo-participant' -o ticket.png
```

Пока событие обрабатывается в Kafka, запрос билета возвращает `404`. Повторите его через несколько секунд. Откройте PNG. На странице `http://127.0.0.1:18081/controller` введите `demo-controller` и номер встречи, затем отсканируйте QR сканером в режиме клавиатуры или вставьте декодированный текст. Первое сканирование разрешает проход. Следующее сообщает, что билет уже использован. Текущую сводку и CSV можно получить в браузере по адресу `http://127.0.0.1:18081/organizer/<номер-встречи>` с токеном `demo-organizer`.

## Схема данных

```mermaid
erDiagram
    MEETINGS ||--o{ BOOKINGS : reserves
    BOOKINGS ||--|| OUTBOX : enqueues
    BOOKINGS ||..o| TICKET : issues
    MEETINGS {
        uuid id PK
        text organizer_id
        int capacity
        timestamptz starts_at
        timestamptz ends_at
    }
    BOOKINGS {
        uuid id PK
        uuid meeting_id FK
        text participant_id
    }
    OUTBOX {
        uuid event_id PK
        uuid booking_id FK
        timestamptz sent_at
    }
    TICKET {
        uuid id PK
        uuid booking_id UK
        uuid meeting_id
        text code
        timestamptz entered_at
    }
```

Связь между бронью и билетом проходит через Kafka. У каждого сервиса своя схема PostgreSQL.

## Как выдаётся билет

```mermaid
sequenceDiagram
    actor A as Участник
    participant B as Booking
    participant P as PostgreSQL
    participant K as Kafka
    participant T as Tickets
    participant V as Vault Transit
    A->>B: POST /events/id/bookings
    B->>P: Записать бронь и outbox одной транзакцией
    B-->>A: 201 и booking_id
    B->>K: booking.confirmed.v1
    K-->>B: Подтверждение публикации
    B->>P: Отметить отправку
    K-->>T: BookingConfirmed
    T->>V: Подписать идентификаторы и срок
    V-->>T: Версия ключа и подпись
    T->>P: Записать билет по уникальному booking_id
    T->>K: Подтвердить смещение
    A->>T: GET /bookings/id/ticket
    T-->>A: PNG с QR
```

Публикация допускает повторную доставку. Уникальный номер брони обеспечивает один билет на бронь. Для погашения Tickets проверяет подпись и атомарно записывает время прохода только для ещё действующего непогашенного билета.

## Проверки

```bash
(cd booking && go test -tags nomsgpack ./...)
(cd tickets && go test -tags nomsgpack ./...)
(cd tickets && SMOKE_BOOKING=http://127.0.0.1:18080 \
  SMOKE_TICKETS=http://127.0.0.1:18081 go test -tags nomsgpack -run TestCourseworkSmoke -count=1 -v)
```

После проверки стенд можно удалить вместе с тестовыми данными командой `docker compose down -v`.
