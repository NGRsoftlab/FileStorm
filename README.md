# File Generator

Веб-приложение и HTTP API для генерации файлов заданного типа, размера и скорости. Поддерживаются `binary`, `text`, `json`, валидные PDF-файлы, синтетические PE-файлы `.exe`, обычные ZIP-архивы и ZIP-архивы с паролем.

Сгенерированные PDF дополнительно проверяются библиотекой `pdfcpu`. Повреждённый документ не считается успешно созданным.

Режимы генерации:

- `uniform` - равномерная нагрузка, один тип файла и один размер.
- `bursty` - рваная нагрузка, случайный интервал между файлами, несколько типов файлов и случайный размер из заданного диапазона.
- `malicious` - нагрузка тестовыми образцами из `configs/malicious`, сгруппированными по расширению. Содержимое образцов не изменяется, меняется только имя файла.
- `mixed` - синтетические файлы и тестовые образцы в одной задаче, с заданной долей образцов по количеству файлов.

## Смешанный поток

Синтетические PDF проверяются `pdfcpu` в строгом режиме. Они записываются во временный подкаталог `.pdf-staging-*` внутри папки вывода и после закрытия и проверки атомарно переименовываются в конечный файл. Внешний обработчик должен принимать конечные файлы (в том числе событие перемещения в каталог), игнорируя `.pdf-staging-*` и `.part`. Образцы Malicious копируются без исправления их содержимого.

Четвёртая вкладка сохраняет возможности предыдущих трёх режимов. Выберите синтетические форматы, форматы образцов и долю образцов от 0 до 100%. Размер (фиксированный или диапазон) применяется только к синтетическим файлам. Образцы копируются побайтно, с исходным размером и новым именем.

`load_mode` задаёт равномерную (`uniform`) или рваную (`bursty`) подачу независимо от размера. При рваной подаче интервал случайный: от нуля до удвоенного среднего интервала. Поэтому фактическая длительность может отличаться от заданной; число файлов рассчитывается как минуты × файлов/мин (либо используется `count`).

Число образцов равно `round(число файлов × sample_percent / 100)`, остальные файлы синтетические. Например, 60 файлов при 20% — это 12 образцов и 48 синтетических файлов. Порядок источников перемешивается случайно, форматы и образцы внутри источника выбираются случайно. При отмене или ошибках итоговая доля успешно созданных файлов может отличаться. Счётчик имён общий для задачи и начинается с `000001`.

```bash
curl -X POST http://localhost:8080/api/v1/batch-generate \
  -H 'Content-Type: application/json' \
  -d '{
    "mode": "mixed",
    "sample_percent": 20,
    "file_types": ["binary", "zip"],
    "malicious_types": ["doc", "pdf"],
    "load_mode": "bursty",
    "size_mode": "range",
    "min_size_mb": 0.1,
    "max_size_mb": 1,
    "archive_depth": 2,
    "duration_minutes": 2,
    "rate_per_minute": 30
  }'
```

Для фиксированного размера передайте `size_mode: "fixed"` и `size_mb`. При доле 0% не требуется `malicious_types`, при 100% не требуются синтетические форматы, размеры и параметры создаваемых архивов. Отсутствующий `sample_percent` в API означает 0%; UI по умолчанию предлагает 20%.

Статус задачи содержит `planned_samples`, `generated_samples`, `generated_synthetic`, `failed_files`. Ошибки создания дают статус `failed`, отмена — `cancelled`; `completed` означает, что все файлы успешно созданы.

В режиме `malicious` доступны форматы `doc`, `docm`, `docx`, `pdf`, `ppsx`, `ppt`, `pptm`, `pptx`, `rar`, `xls`, `xlsm`, `xlsx` и `zip`. Имя создаваемого файла имеет вид `malicious_<исходное_имя>_<дата-время>_<номер>.<расширение>`.

## Требования

- Go 1.26+
- Docker, если нужен запуск в контейнере

## Установка

```bash
git clone <repo-url>
cd mp_fileGen
go mod download
```

## Настройка

Основной конфиг находится в `configs/config.yaml`.

```yaml
server:
  port: "8080"

generator:
  min_size_mb: 0.001
  max_size_mb: 10240
  creation_duration_minutes: 60
  generation_rate_per_minute: 10
  output_path: "/app/multicheck/storage/input"
```

`output_path` можно менять без перезапуска через UI или API.

## Запуск

```bash
go run ./cmd/generator
```

После запуска откройте:

- UI: `http://localhost:8080/`
- Swagger: `http://localhost:8080/swagger/index.html`
- Status: `http://localhost:8080/api/v1/status`

## Docker

UI встроен в Go-бинарник и обновляется вместе с API. После изменения исходников необходимо пересобрать образ и пересоздать контейнер; `docker restart` оставляет старый образ. Заголовок ответа `X-File-Generator-UI` позволяет проверить версию встроенного интерфейса. JavaScript и CSS получают адреса с хешем содержимого.

В режиме Malicious передавайте `malicious_types`, например `["pdf", "doc"]`. Поля `file_type: "binary"` недостаточно для восстановления выбранных образцов. Поддерживаются также старые `file_types` и `file_type` с допустимыми расширениями; явный пустой `malicious_types` означает отсутствие выбора.

```bash
docker build -t file-generator .
sudo mkdir -p /app/multicheck/storage/input

docker run --rm \
  -p 8080:8080 \
  -v /app/multicheck/storage/input:/app/multicheck/storage/input \
  file-generator
```

## Пример API

Запуск равномерной генерации на 15 минут:

```bash
curl -X POST http://localhost:8080/api/v1/batch-generate \
  -H "Content-Type: application/json" \
  -d '{
    "mode": "uniform",
    "file_type": "json",
    "size_mb": 0.5,
    "duration_minutes": 15,
    "rate_per_minute": 4
  }'
```

Запуск рваной генерации:

```bash
curl -X POST http://localhost:8080/api/v1/batch-generate \
  -H "Content-Type: application/json" \
  -d '{
    "mode": "bursty",
    "file_types": ["binary", "json", "pdf", "exe", "zip"],
    "min_size_mb": 0.1,
    "max_size_mb": 20,
    "archive_depth": 3,
    "duration_minutes": 15,
    "rate_per_minute": 4
  }'
```

Запуск генерации запароленных архивов:

```bash
curl -X POST http://localhost:8080/api/v1/batch-generate \
  -H "Content-Type: application/json" \
  -d '{
    "mode": "uniform",
    "file_type": "zip_password",
    "size_mb": 0.5,
    "archive_depth": 5,
    "archive_password": "password",
    "archive_password_mode": "static",
    "duration_minutes": 15,
    "rate_per_minute": 4
  }'
```

Запуск генерации архивов со случайным паролем из списка:

```bash
curl -X POST http://localhost:8080/api/v1/batch-generate \
  -H "Content-Type: application/json" \
  -d '{
    "mode": "uniform",
    "file_type": "zip_password",
    "size_mb": 0.5,
    "archive_depth": 3,
    "archive_password_mode": "dynamic",
    "duration_minutes": 15,
    "rate_per_minute": 4
  }'
```

В динамическом режиме пароль случайно выбирается из `configs/passwords.txt` и добавляется в имя архива перед порядковым номером. Например: `file_178..._password_000001.zip`.

Запуск нагрузки тестовыми malicious-образцами:

```bash
curl -X POST http://localhost:8080/api/v1/batch-generate \
  -H "Content-Type: application/json" \
  -d '{
    "mode": "malicious",
    "malicious_types": ["docx", "pdf", "xlsx"],
    "duration_minutes": 15,
    "rate_per_minute": 4
  }'
```

Образцы хранятся в `configs/malicious/<формат>`. При создании выбирается случайный образец из выбранного формата, его содержимое копируется без изменений, а имя получает вид `malicious_<исходное_имя>_<дата-время>_<номер>.<расширение>`.

Проверка статуса:

```bash
curl http://localhost:8080/api/v1/batch-generate/<task_id>/status
```

Отмена задачи:

```bash
curl -X POST http://localhost:8080/api/v1/batch-generate/<task_id>/cancel
```

Список файлов:

```bash
curl http://localhost:8080/api/v1/files
```

Изменение папки вывода:

```bash
curl -X PUT http://localhost:8080/api/v1/file-config/output-path \
  -H "Content-Type: application/json" \
  -d '{"path":"/app/multicheck/storage/input"}'
```

## Проверка

```bash
go test ./...
go build ./cmd/generator
```
