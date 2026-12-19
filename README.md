# qWDTT

qWDTT подключается к вашему VPS через WireGuard и TURN-серверы VK. На Android доступны VPN и SOCKS5, на Linux — локальный SOCKS5-прокси.

**Пакет:** `net.qwdtt.client` · **Версия:** 1.6.0

Совместим с сервером и протоколом **WDTT** (оригинал: [amurcanov/proxy-turn-vk-android](https://github.com/amurcanov/proxy-turn-vk-android)). Сервер `wdtt-server`, ссылки `wdtt://`, WRAP/RTP и анонимный VK-auth работают так же — можно поднять VPS оригинальным деплоем и подключиться qWDTT.

---

## qWDTT и базовый WDTT — в чём разница

Клиент qWDTT и базовый WDTT используют **один и тот же протокол**. Серверные части **полностью совместимы**: `wdtt-server` с деплоя оригинала или qWDTT, пароли, `wdtt://`, WRAP/RTP, Telegram-бот — всё работает взаимозаменяемо. Меняется в основном Android-клиент (UI и удобство).

**Есть в qWDTT, чего нет в базовом WDTT:**

| Функция | qWDTT | Базовый WDTT |
|---------|:-----:|:------------:|
| **Профили** — несколько конфигов, папки, перетаскивание, быстрый выбор на «Туннеле» | да | нет (одна настройка на вкладке) |
| **Импорт** `qwdtt://`, файл `.qwdtt`, пакетный JSON, QR на экспорт | да | только `wdtt://` и ручной ввод |
| **Глобальные VK-хеши** — один пул хешей для нескольких профилей | да | нет |
| **Пинг** до сервера по профилю, сортировка по задержке | да | нет |
| **Подписки** — профили по HTTPS JSON, автообновление, трафик на карточке | да | нет |
| **Статус пароля** в карточке профиля | да | нет |
| **VK account auth** — вход в аккаунт VK, перехват TURN из WebView | да | только анонимный API |
| **Виджет** на рабочем столе (вкл/выкл туннеля) | да | нет |
| **Плитка** в шторке Quick Settings | да | нет |
| **Плавающая панель** темы/палитры | да | нет |

---

## Зачем это нужно

Для **обхода белых списков** на сетях мобильных операторов: трафик идёт через VK TURN и выглядит как звонок WebRTC, а не как обычный VPN или прокси.

qWDTT использует **инфраструктуру VK-звонков** как транспорт:

- клиент получает временные **TURN**-учётные данные из VK-звонка;
- поднимает **DTLS** через TURN relay;
- снаружи пакеты обёрнуты в **RTP** и шифруются **WRAP** (ChaCha20-Poly1305), чтобы DPI видел поток, похожий на OPUS-аудио WebRTC;
- на телефоне — системный **WireGuard** (`VpnService` + GoBackend), на VPS — `wdtt-server`.

```
Телефон                    VK TURN relay                 VPS
┌──────────────┐  RTP+WRAP   ┌──────────┐  RTP+WRAP+DTLS  ┌─────────────┐
│ WireGuard    │ ──/DTLS───► │  relay   │ ───────────────►│ wdtt-server │
│ Go-клиент    │             │  (VK)    │                 │ WireGuard   │
│ 127.0.0.1    │             └──────────┘                 └─────────────┘
└──────────────┘
```

## Что умеет приложение

| Раздел | Кратко |
|--------|--------|
| **Профили** | Несколько конфигов, группы, **подписки по JSON**, импорт/экспорт, QR, файл `.qwdtt` |
| **Импорт ссылок** | Официальные `wdtt://` **и** расширенные `qwdtt://config?…` |
| **Туннель** | Подключение, логи, статистика, пинг до peer |
| **Настройки** | Потоки, DNS, капча, режим VK, обход IP/доменов, исключения приложений (ЧС/БС), шаринг обхода |
| **Деплой** | Установка `wdtt-server` на VPS по SSH с телефона |
| **Фон** | Foreground service, виджет, плитка в шторке, watchdog при смене сети |

### VK: два режима получения TURN

- **Анонимный** (по умолчанию) — Go-клиент ходит в VK API (`client_id` 6287487 / 8202606), при капче — цепочка авто-решателей + WebView.
- **Через аккаунт VK** — вход в WebView один раз; при подключении открывается страница звонка, перехватывается `turn_server`. Лимит **~4 потока** на хеш. TURN-креды кэшируются **~9 мин**, затем обновляются автоматически.

Кука VK (`remixsid`) живёт долго (решает VK). TURN login/password — короткоживущие, это нормально.

---

## Форматы конфигурации

### Официальная ссылка WDTT (`wdtt://`)

Поддерживается **полностью** — импорт из QR, буфера обмена, Telegram-бота сервера, как в оригинальном WDTT.

```text
wdtt://<IP_сервера>:<dtls_port>:<wg_port>:<local_port>:<пароль>:<vk_hash>
```

**Пример:**

```text
wdtt://203.0.113.10:56000:56001:9000:MySecretPass16:8UkewARpV0aJoWheFZlR942el6unTZvhneulo-eU8gA
```

| Поле | По умолчанию | Описание |
|------|--------------|----------|
| `dtls_port` | `56000` | UDP-порт DTLS на VPS |
| `wg_port` | `56001` | внутренний WireGuard-порт сервера |
| `local_port` | `9000` | локальный UDP на Android |
| `пароль` | — | пароль подключения (WRAP + авторизация на сервере) |
| `vk_hash` | — | хеш звонка; если в хеше есть `:`, всё после 5-го поля склеивается |

При импорте `wdtt://` потоки выставляются в **16** (как в оригинале), peer = `IP:dtls_port`.

Бот на сервере при `/list` и `/new` отдаёт такие ссылки; qWDTT их понимает без конвертации.

### Расширенная ссылка qWDTT (`qwdtt://`)

Удобнее для профилей: имя, несколько хешей, настраиваемые потоки.

```text
qwdtt://config?name=Дом&peer=1.2.3.4:56000&hashes=хеш1,хеш2&workers=18&port=9000&pass=секрет
```

Дополнительно: `dtls_port` / `server_port` если peer без порта.

### JSON и файл `.qwdtt`

```json
{
  "name": "Дом",
  "peer": "1.2.3.4:56000",
  "hashes": "хеш1,хеш2",
  "workers": 18,
  "port": 9000,
  "password": "секрет"
}
```

Альтернативные ключи: `vkHashes`, `workersPerHash`, `listenPort`, `pass`.  
В QR можно передать сырой JSON или Base64. Файл `.qwdtt` — URI или JSON внутри.

### Подписки (HTTPS JSON)

Профили можно раздавать с вашего сервера одним JSON-файлом. Приложение периодически или по кнопке **Обновить** подтягивает список и **заменяет** все профили в папке подписки.

**В приложении:** вкладка **Профили** → **+** → **Подписка** (нужен только адрес JSON; название берётся из `subscriptionName`).

**Карточка подписки** на вкладке «Профили»: описание, трафик, кнопки обновить/удалить. Нажатие на карточку открывает папку с профилями. В папку подписки **нельзя** вручную добавлять или импортировать профили — только через обновление подписки.

#### Структура JSON

```json
{
  "subscriptionName": "DarkBit VPN",
  "description": "Подписка · до 24.08.2026",
  "trafficUsedMb": 76.8,
  "trafficLimitMb": 102912,
  "updatedAt": "2026-06-28",
  "version": 1,
  "profiles": [
    {
      "name": "Сервер 1",
      "peer": "203.0.113.10:56000",
      "hashes": "vk_hash_1,vk_hash_2",
      "workers": 18,
      "port": 9000,
      "password": "секрет"
    }
  ]
}
```

| Поле | Обязательно | Описание |
|------|:-----------:|----------|
| `subscriptionName` | да | Название подписки и папки профилей |
| `profiles` | да | Массив профилей (см. формат JSON выше) |
| `description` | нет | Текст на карточке подписки |
| `trafficUsedMb` | нет | Использованный трафик (МБ), для прогресс-бара |
| `trafficLimitMb` | нет | Лимит трафика (МБ) |
| `updatedAt` | нет | Метка времени на стороне сервера (строка) |
| `version` | нет | Версия набора профилей (число, пока не используется в UI) |

**Альтернативные ключи:** `groupName` вместо `subscriptionName`; массив `servers` вместо `profiles`; в профиле — `vkHashes`, `workersPerHash`, `listenPort`, `pass`.

**Требования к адресу:** только `http://` или `https://`. Ответ — JSON (или Base64 с JSON внутри).

**Экспорт группы** (⋮ → Управление папками → экспорт) формирует совместимый JSON с `subscriptionName` и `profiles[]` — его можно положить на HTTPS и выдать пользователям как подписку.

---

## Быстрый старт

1. APK из [релизов](https://github.com/DesSolo/qwdtt/releases) или сборка ниже.
2. Сервер: вкладка **Деплой** или уже настроенный VPS с `wdtt-server`.
3. Профиль: вставьте `wdtt://…` / `qwdtt://…`, QR или заполните профиль вручную.
4. Ссылки на звонки и вход в VK не нужны: по умолчанию приложение само создаёт звонок через VK Teams. Запасной способ «Ссылки VK» — групповой звонок → ссылка `vk.com/call/join/…` или только хеш после `/join/` — включается в настройках туннеля.
5. **Подключить** → разрешить VPN.

> Завершая звонок: **«Просто завершить»**, не **«Завершить для всех»** — иначе хеш умрёт.

До **4 хешей** в профиле — распределение нагрузки между звонками.

---

## Linux-клиент (SOCKS5)

В [Releases](https://github.com/DesSolo/qwdtt/releases) выберите `amd64` для x86-64 или `arm64` для AArch64. Скачайте клиент и одноимённый файл `.sha256`. Для установки службы также скачайте `wdtt-client.service` и его `.sha256`.

Сохраните одну ссылку `qwdtt://config?…` или `wdtt://…` в файле `client.qwdtt` с правами `0600`. Ссылка содержит пароль. Для запуска от своего пользователя выполните в каталоге загрузки

```bash
tag=v1.6.0
arch=amd64
client="wdtt-client_${tag}_linux_${arch}"
printf '%s  %s\n' "$(cat "$client.sha256")" "$client" | sha256sum -c - &&
  sudo install -m 0755 "$client" /usr/local/bin/wdtt-client
wdtt-client -profile ./client.qwdtt
```

По умолчанию прокси слушает `127.0.0.1:1080`. Проверьте через него доступ к нужному адресу из другого терминала, например `curl --socks5-hostname 127.0.0.1:1080 https://example.org/`. Для остановки нажмите Ctrl+C. Системные маршруты и DNS остаются прежними.

- Без хешей звонков клиент выбирает VK Teams. С хешами используется анонимный вход. Выбрать Teams явно можно флагом `-vk-auth teams`.
- Параметры командной строки имеют приоритет над профилем. Поле `port` задаёт локальный UDP-порт WireGuard. Адрес TCP-прокси меняется через `-socks`.
- Клиент берёт стабильный идентификатор устройства из хеша `/etc/machine-id`. Для существующей привязки или на машине без этого файла задайте `-device-id` явно.
- Для экспорта укажите `-export-wg ./wg-turn.conf`. Клиент создаёт новый файл с правами `0600` и отказывается перезаписывать существующий. Конфигурация содержит приватный ключ и использует локальный транспорт работающего клиента.

### Автозапуск через systemd

Сначала остановите ручной экземпляр. Для [примера службы](deploy/systemd/wdtt-client.service) нужен systemd с поддержкой `LoadCredential`. На клиентской машине выполните

```bash
printf '%s  %s\n' "$(cat wdtt-client.service.sha256)" wdtt-client.service | sha256sum -c - &&
  sudo install -m 0644 wdtt-client.service /etc/systemd/system/
sudo install -D -m 0600 client.qwdtt /etc/wdtt/client.qwdtt
sudo systemctl daemon-reload
sudo systemctl enable --now wdtt-client
sudo systemctl status wdtt-client
```

После замены профиля выполните `sudo systemctl restart wdtt-client`. Для остановки используйте `sudo systemctl stop wdtt-client`.

## Сервер

`server/` → бинарь `wdtt-server`: DTLS, WRAP/RTP, выдача WG-конфига, `/etc/wdtt/passwords.json`, Telegram-бот.

В GitHub Releases доступны Linux-бинарники `wdtt-server_<tag>_linux_amd64` и
`wdtt-server_<tag>_linux_arm64` с файлами `.sha256`.

На VPS нужны доступ к `/dev/net/tun`, `iproute2` и для автоматического NAT — `iptables` или `nft`. Подготовьте файл `owner-password` с паролем владельца и правами `0600`. Пример первого запуска на отдельном сервере

```bash
server=wdtt-server_v1.6.0_linux_amd64
printf '%s  %s\n' "$(cat "$server.sha256")" "$server" | sha256sum -c - &&
  sudo install -m 0755 "$server" /usr/local/bin/wdtt-server
sudo install -D -m 0600 owner-password /etc/wdtt/owner-password
sudo /usr/local/bin/wdtt-server -password-file /etc/wdtt/owner-password
```

По умолчанию сервер включает IPv4 forwarding, настраивает NAT и FORWARD, а
также применяет сетевые sysctl. Если эти настройки ведёт другой
инструмент, запускайте сервер с `-manage-network=false`. Сервер поднимет
интерфейсы туннеля, а правила firewall, forwarding и NAT для `wdtt0` и
опционального `wdttraw0` задаются на хосте.

После успешной [публикации в GHCR](.github/workflows/publish-server-image.yml) образ для `linux/amd64` можно скачать командой

```bash
docker pull ghcr.io/dessolo/qwdtt/wdtt-server:prod
```

Каждая сборка также получает неизменяемую метку `sha-<commit>`. Локальная сборка из корня репозитория — `docker build -f deploy/docker/Dockerfile -t wdtt-server .`.

| Параметр | Значение |
|----------|----------|
| `56000/udp` | DTLS (клиенты) |
| `56001/udp` | WireGuard внутри сервера |
| `9000/udp` | локальный порт на Android |
| `10.66.0.0/16` | подсеть клиентов (типичный адрес `10.66.66.x`) |

Пароли: главный + до 10 пользовательских (срок, привязка к устройству). Обновление без рестарта: правка JSON → `kill -HUP $(pidof wdtt-server)`.

---

## Сборка

Откройте каталог `android/` в Android Studio. Если у вас остался `local.properties` от старой версии, перенесите его в `android/` вместе с локальным файлом подписи, если он лежал рядом. Команды ниже выполняются из корня репозитория.

```bash
export ANDROID_NDK_HOME=/path/to/android-ndk
./android/gradlew -p android :app:assembleDebug
```

Для сборки APK только под arm64 добавьте `-PtargetAbis=arm64-v8a`. Чтобы собрать только нативную библиотеку, выполните `./scripts/build-go-lib.sh arm64-v8a`.

### Linux и выпуск

Для локальной сборки без Android SDK нужны Go 1.26 и GoReleaser Community Edition (в CI используется v2.20.6). Из корня репозитория выполните

```bash
goreleaser check
goreleaser release --snapshot --clean
```

Флаг `--clean` очищает `dist/`. Пробная сборка не публикуется. Бинарники находятся в подкаталогах `dist/client_linux_*/` и `dist/server_linux_*/`. Имена файлов в выпуске и локальные пути можно сверить по `dist/artifacts.json`.

Проверки в `master` и pull request включают пробную сборку Linux. [Выпуск qWDTT](.github/workflows/manual-release.yml) запускается при отправке тега или вручную через Actions → «Выпуск qWDTT» → Run workflow.

- Тег `v1.6.0-rc.1` создаёт предварительный выпуск, `v1.6.0` — стабильный. Основная версия должна совпадать с `versionName` в `android/app/build.gradle.kts`.
- При ручном запуске выберите ветку и укажите тег. Отсутствующий тег будет создан на выбранном коммите после тестов и проверки подписи APK. Существующий тег должен указывать на этот же коммит. Поле `notes` добавляет вступление к списку изменений.
- Для подготовленного вручную changelog добавьте файл `.github/releases/<тег>.md` до создания тега. Если файла нет, GoReleaser сформирует список изменений по коммитам.
- Если секреты подписи Android отсутствуют, публикуется только Linux. Чтобы позже добавить APK, настройте секреты, выберите в ручном запуске тег выпуска, укажите его же в поле `tag` и включите `apk_only`.
- Gradle собирает подписанный APK. [GoReleaser](.goreleaser.yaml) собирает Linux-клиент и сервер для amd64 и arm64, формирует список изменений и публикует бинарники, APK, службу systemd и отдельные файлы `.sha256`. Каждый такой файл содержит только хеш.

Обновление из `SpaceNeuroX/master` оформляется pull request командой `./scripts/update-upstream.sh`.

---

## Структура репозитория

| Каталог | Назначение |
|---|---|
| [android](android/) | Android-приложение на Kotlin и Compose |
| [client](client/) | Linux-клиент SOCKS5 и нативный клиент Android |
| [server](server/) | Сервер WDTT и API управления |
| [deploy/systemd](deploy/systemd/) | Служба systemd для Linux-клиента |
| [deploy/docker](deploy/docker/) | Образ сервера и скрипт запуска |
| [docs/research](docs/research/) | Исследования и вспомогательные материалы |
| [scripts](scripts/) | Сборка для Android и синхронизация с upstream |
| [.github/workflows](.github/workflows/) | Проверки, выпуск и публикация образа |

### Локальные проверки

У сервера и клиента отдельные `go.mod`. Из корня проекта запустите оба набора тестов с Go 1.26. Gradle перед тестами собирает нативный клиент и сервер. Для этого нужны JDK 17, Android SDK Platform 35 и NDK 28.0.13004108. Укажите путь к NDK в `ANDROID_NDK_HOME`.

```bash
go -C server test ./...
go -C client test ./...
./android/gradlew -p android :app:testDebugUnitTest
```

---

## Лицензия

[GNU GPL v3](LICENSE)

---

## Происхождение

Форк [proxy-turn-vk-android](https://github.com/amurcanov/proxy-turn-vk-android) (автор **amurcanov**). Протокол и сервер общие. Клиентская часть переработана под профили, импорт и удобство повседневного использования. Проект [DesSolo/qwdtt](https://github.com/DesSolo/qwdtt) использует доработки [SpaceNeuroX](https://github.com/SpaceNeuroX/proxy-turn-vk-android) и [makriq-org](https://github.com/makriq-org/qwdtt).
