# №7. ABAC для внутренних заявок

Самостоятельное приложение на Go и Gin. Документы и состояние хранятся в памяти и восстанавливаются из примеров при перезапуске.

| Роль | Чтение | Согласование |
|---|---|---|
| Сотрудник | Своя заявка в своём подразделении | Запрещено |
| Руководитель | Заявка своего подразделения | Заявка своего подразделения со статусом pending в будни с 09:00 до 18:00 UTC |
| Аудитор | Заявка со статусом approved | Запрещено |

Для любой роли уровень допуска пользователя должен быть не ниже уровня чувствительности заявки. Сервис берёт роль, подразделение и допуск пользователя из серверного справочника. Владельца, подразделение, чувствительность и статус заявки он берёт из серверного хранилища. Время согласования определяют часы сервера.

## Запуск

Соберите образ и запустите контейнер из папки `abac`.

```bash
export AUTH_TOKENS='{"anna":"demo-anna","boris":"demo-boris","maria":"demo-maria","oleg":"demo-oleg","pavel":"demo-pavel"}'
docker build -t ticket-meetup-abac .
docker run --rm --name ticket-meetup-abac -p 127.0.0.1:18082:8080 \
  -e AUTH_TOKENS -e GIN_MODE=release ticket-meetup-abac
```

## Проверка

```bash
curl -i -H 'Authorization: Bearer demo-anna' http://127.0.0.1:18082/tickets/1
curl -i -H 'Authorization: Bearer demo-boris' http://127.0.0.1:18082/tickets/1
curl -i -H 'Authorization: Bearer demo-maria' http://127.0.0.1:18082/tickets/3
curl -i -H 'Authorization: Bearer demo-pavel' http://127.0.0.1:18082/tickets/3
curl -i -H 'Authorization: Bearer demo-oleg' http://127.0.0.1:18082/tickets/2
curl -i -X POST -H 'Authorization: Bearer demo-maria' http://127.0.0.1:18082/tickets/1/approve
```

Первые пять запросов дают соответственно 200, 403, 403, 200 и 200. Последний возвращает 200 в указанное рабочее окно для ожидающей заявки и 403 за пределами окна или при повторном согласовании.

```bash
go test -tags nomsgpack -race ./...
```
