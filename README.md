# claude-cage

Держит free-сессию opencode живой по правилу: **лимит → погасить opencode → сменить регион → проверить страну → новая сессия → продолжить из чат-лога**.

Работает как супервизор на локальной Debian 13. Целевая сборка: `linux/amd64`, зависимостей нет (только стандартная библиотека Go).

## Что делает

1. Считает часовые пояса регионов и время сброса free-лимита (локальная полночь региона).
2. Запускает opencode (команда из конфига) и следит за признаками лимита:
   - строки в выводе процесса (`FreeUsageLimit`, `Free usage limit`, …);
   - HTTP-проба `big-pickle` (429 = квота кончилась).
3. При лимите выполняет строгую последовательность, каждый шаг пишется в журнал:
   1. `stop_begin` → SIGTERM группе процессов → ожидание → SIGKILL → проверка, что порт свободен → `stop_ok`;
   2. `region_switch_begin` → `switch_cmd` региона (VPN) → проверка публичного IP-страны → `region_switch_ok`;
   3. `session_started` — новая сессия opencode с новым `session_id`, в окружении `CAGE_RESUME_FILE` с контекстом из хвоста чат-лога.
4. Если все регионы недавно исчерпаны — ждёт ближайший сброс (полночь ближайшего региона + 2 мин) и продолжает цикл.
5. Переживает рестарт: состояние в `state/state.json`, журнал в `state/journal.jsonl`.

## Установка на Debian 13

```sh
sudo apt install -y golang-go git
git clone https://github.com/uDa4a100/claude-cage.git
cd claude-cage
sudo bash debian/install.sh
```

Скрипт собирает бинарь, кладёт его в `/usr/local/bin`, создаёт `/etc/claude-cage`,
`/var/lib/claude-cage`, `/var/log/claude-cage`, ставит systemd-юнит и обёртку запуска opencode.
Дальше:

```sh
nano /etc/claude-cage/config.json
claude-cage doctor -config /etc/claude-cage/config.json
systemctl enable --now claude-cage
```

Сервис работает под root — ему нужен доступ к VPN-клиенту.

Эквивалент вручную: `make linux && sudo make install`.

## Конфиг

Смотри `examples/config.json`. Ключевое:

- `rotation` + `start_region` — порядок регионов.
- `vpn` — `auto` (по умолчанию: mullvad → protonvpn → wireguard, что найдено в PATH), `none` или явное имя бэкенда.
- `regions[].tz` — пояс региона (сброс считается по нему).
- `regions[].switch_cmd` — ручная команда смены региона; пустая = авто-команда из `vpn` по `country_codes`.
- `regions[].country_codes` — какие страны IP допустимы после переключения. Пусто = не проверять (домашний регион).
- `opencode.cmd` — как запускается сессия. Рекомендуется обёртка, читающая `$CAGE_RESUME_FILE` (см. `examples/start-with-resume.sh`).
- `chat_log.path` — JSONL чат-лога; `tail_messages`, `max_chars` — сколько контекста тащить в новую сессию.
- `detect` — проба квоты и шаблоны лимита в логах.
- `detect.cooldown_sec` — сколько регион считается «выжатым» после лимита (по умолчанию 900).

Авто-команды: mullvad — `mullvad relay set location <cc> && mullvad connect`; protonvpn — `protonvpn connect --cc <CC>`; wireguard — down всех `/etc/wireguard/*.conf` и up первого конфига с кодом страны (`*ie*.conf`).

## Проверка перед запуском

```sh
claude-cage doctor -config /etc/claude-cage/config.json
```

Проверяет: конфиг, доступность opencode, чат-лог (сколько записей), найденный VPN-бэкенд,
текущую страну по IP, занятость порта и живую квоту (429 → «free limit exhausted»).
Код выхода 1, если что-то критично не так.

## Защита от двойного запуска

`run` и `switch` берут PID-lock в `state/cage.pid`; второй экземпляр завершается с понятной ошибкой.
Стихийно оставшийся lock от убитого процесса подхватывается автоматически (проверка живости PID).

## Команды

```sh
claude-cage clocks   # пояса, локальное время, следующий сброс по каждому региону
claude-cage status   # текущий регион/сессия/pid + путь журнала
claude-cage doctor   # проверка окружения/квоты перед запуском
claude-cage preview  # что будет отправлено как resume в новую сессию
claude-cage switch ie  # вручную: стоп → смена → проверка страны
claude-cage run      # супервизор (то, что запускает systemd)
```

## Гарантии последовательности

- `startSession` не стартует, пока порт opencode занят.
- `SwitchTo` не возвращает успех, пока публичный IP не попал в `country_codes` (с таймаутом `verify_timeout_sec`).
- Новая сессия стартует только после `stop_ok` + `region_switch_ok`; иначе цикл повторяет ожидание/другой регион.
- Всё это видно в `state/journal.jsonl` — по нему легко проверить, что порядок не нарушен.

## Ограничения

- Free-квоты и правила сервиса — на стороне провайдера; инструмент лишь автоматизирует паузу/возобновление работы, не обходит оплату.
- Проверка страны зависит от `verify_url` (по умолчанию `ipinfo.io`), нужен доступ в интернет до смены и после.
- `switch_cmd` выполняется через `sh -c`; используйте команды вашего VPN-клиента.
