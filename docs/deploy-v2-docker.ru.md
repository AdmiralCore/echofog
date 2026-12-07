English version: [deploy-v2-docker.md](deploy-v2-docker.md)

# Нода v2 в Docker: одна страница

Короткий путь для тех, у кого Docker уже стоит. Полное руководство оператора (обложка с доменом, файрвол,
почта и её пределы, свой список узлов входа, роль выхода) — [deploy-vps-v2.ru.md](deploy-vps-v2.ru.md). Адреса ниже — заглушки из
документационного диапазона: `203.0.113.10` означает публичный IP вашего сервера.

> Протокол v2 экспериментальный, независимого аудита не было.

## Что внутри образа

- Бинарь `echofog-node`, собранный из `echofog-core-oss/cmd/echofog-node`, режим `v2 run`.
- Образ собирается в два этапа: `golang:1.27.3-alpine` и `alpine:3.21` (`deploy/v2/Dockerfile`). Ключи и
  адреса в слои не попадают: профиль создаётся при первом запуске в `/data`.
- Linux amd64 и arm64. Работает от пользователя `1000:1000`, файловая система только для чтения,
  `cap_drop: ALL`, `no-new-privileges`, лимиты 1 ГБ памяти и 512 процессов.
- Том `/data` — единственное место, где что-то пишется: профиль, ключи, токен оператора.
- Healthcheck: раз в 30 секунд `echofog-node v2 status --data /data`; `healthy` значит, что нода
  работает и операторский API на loopback отвечает.

## Порты

| Режим | Что слушает | Что открыть |
|---|---|---|
| без обложки (по умолчанию) | noise3 на `ECHOFOG_PORT` (443) | **443/udp**; для приглашений ещё **444/udp** |
| с обложкой (свой домен и сайт) | reality2-quic на 443 (UDP) и reality2-tcp на 443 (TCP), noise3 на 444 | **443/tcp, 443/udp, 444/udp**; для приглашений ещё **445/udp** |

Compose публикует 443 (TCP и UDP) и 444 (UDP); порт приглашений с обложкой добавляется отдельно
(см. полное руководство, раздел 5). Откройте те же порты в файрволе сервера и в панели провайдера.

## Поднять

```sh
git clone --branch v2 --single-branch https://github.com/AdmiralCore/echofog.git
cd echofog/echofog-core-oss
cp deploy/v2/.env.example deploy/v2/.env
```

В `deploy/v2/.env` впишите **публичный IP-адрес сервера** (именно IP, не имя) и, если нужны ссылки-приглашения, включите их:

```sh
ECHOFOG_ADVERTISE_ADDR=203.0.113.10
ECHOFOG_INVITES=true
```

Роли, приглашения и обложка применяются **один раз, при создании профиля** (пустой том). Дальше правится только `server.json` в томе.

```sh
docker compose -f deploy/v2/docker-compose.yml --env-file deploy/v2/.env up -d
docker compose -f deploy/v2/docker-compose.yml --env-file deploy/v2/.env ps          # ждать healthy
```

Образ берётся из `ECHOFOG_IMAGE` (по умолчанию `ghcr.io/admiralcore/echofog-node:v2-dev`). Нужна своя сборка — из
`echofog-core-oss`: `docker build -f deploy/v2/Dockerfile -t echofog-node:v2-local .` и `ECHOFOG_IMAGE=echofog-node:v2-local`.
Для команд ниже задайте в этой же оболочке (из `echofog-core-oss`):

```sh
DC="docker compose -f deploy/v2/docker-compose.yml --env-file deploy/v2/.env"
```

## Логи и состояние

```sh
$DC logs -f --tail=100 node
$DC exec node echofog-node v2 status --data /data --plain
$DC exec node echofog-node v2 doctor --data /data
```

Подробные причины отказов входящих сессий видны при `ECHOFOG_LOG_LEVEL=debug` (затем `$DC up -d`: `restart` не перечитывает `.env`). Фраза восстановления в журнал
контейнера не пишется: она уходит в файл в томе.

## Где ключи и как их сохранить

Всё в томе `echofog-v2-data` (в compose-проекте `v2` он называется `v2_echofog-v2-data`; точное имя — `docker volume ls`):

| Файл в `/data` | Что это | Бэкап |
|---|---|---|
| `server-identity.json` | identity узла (приватный ключ) | **обязательно**, хранить вне сервера |
| `server.json` | настройки узла: роли, слушатели | да |
| `recovery-phrase.txt` | фраза восстановления, пишется один раз | **скопировать и удалить файл** |
| `operator.token`, `operator.addr` | доступ к операторскому API на loopback | не обязателен (служебные файлы; identity в них нет) |

Бэкап тома (остановить ноду, чтобы файлы были согласованы):

```sh
$DC stop node
docker run --rm -v v2_echofog-v2-data:/data:ro -v "$PWD":/backup alpine tar czf /backup/echofog-node-backup.tgz -C /data .
$DC start node
```

Архив содержит приватный ключ узла: храните его как секрет, не коммитьте и не отправляйте по открытым каналам. Тот, у кого
есть `server-identity.json` или фраза, управляет нодой.

## Какой адрес вписать в клиент

Без обложки у ноды нет публичной карточки: она обслуживает тех, у кого есть её ссылка. Создайте ссылку-приглашение:

```sh
$DC exec node echofog-node v2 invite create --data /data --access 30d
```

Ссылка вида `echofog://join?v=2&card=…` содержит адрес `ECHOFOG_ADVERTISE_ADDR` и порт приглашений; её открывают в приложении
EchoFog на другом компьютере или телефоне. Передавайте ссылку по каналу, которому доверяете. Проверить
её заранее: `$DC exec node echofog-node v2 link check 'echofog://join?…'`. С обложкой публичную ссылку печатает
`v2 status --plain` (раздел 8 полного руководства).

## Обновить и откатить

```sh
git pull --ff-only
$DC pull
$DC up -d
```

Данные в томе остаются. Чтобы обновляться только вручную, закрепите образ по коммиту:
`ECHOFOG_IMAGE=ghcr.io/admiralcore/echofog-node:sha-<коммит>`; откат — вернуть прежний тег и повторить `pull` и `up -d`.
**Почтовый узел не откатывайте на сборку старше разделения F и M** (раздел 9 полного руководства): старая
сборка не читает новые очереди. Если `pull` отвечает «denied», образ в ghcr ещё не опубликован или приватен: выполните `docker login ghcr.io`
(токен с правом `read:packages`, вводится по запросу, а не в команде).
