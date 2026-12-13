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
sudo apt install -y golang-go git make
git clone https://github.com/uda4a/claude-cage.git
cd claude-cage
make build            # bin/claude-cage (linux/amd64)
sudo make install     # /usr/local/bin/claude-cage + systemd unit
sudo cp examples/config.json /etc/claude-cage/config.json
sudo nano /etc/claude-cage/config.json
sudo systemctl enable --now claude-cage
```

## Конфиг

Смотри `examples/config.json`. Ключевое:

- `rotation` + `start_region` — порядок регионов.
- `regions[].tz` — пояс региона (сброс считается по нему).
- `regions[].switch_cmd` — команда смены региона (`mullvad`, `wg-quick`, `protonvpn`, прокси-скрипт — что есть). Пустая строка = переключение не нужно (домашний регион).
- `regions[].country_codes` — какие страны IP допустимы после переключения. Пусто = не проверять.
- `opencode.cmd` — как запускается сессия. Рекомендуется обёртка, читающая `$CAGE_RESUME_FILE` (см. `examples/start-with-resume.sh`).
- `chat_log.path` — JSONL чат-лога; `tail_messages`, `max_chars` — сколько контекста тащить в новую сессию.
- `detect` — проба квоты и шаблоны лимита в логах.
- `detect.cooldown_sec` — сколько регион считается «выжатым» после лимита (по умолчанию 900).

## Команды

```sh
claude-cage clocks   # пояса, локальное время, следующий сброс по каждому региону
claude-cage status   # текущий регион/сессия/pid + путь журнала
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
