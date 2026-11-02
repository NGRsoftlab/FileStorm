# Обновление Swagger и перенос с 8081 на 8080

Инструкция для действующего проекта `filegen-validation`, развёрнутого в
`/home/multingr/mp_fileGen-validation`. Используется установленная на стенде
команда `docker-compose` через дефис. Обновляется только `generator`: образ
валидаторов не изменился. Команды выполняются на сервере под root.

## Подготовка

Передайте архив обновления с Mac:

```bash
scp /tmp/file-generator-swagger-update.tar.gz multingr@10.130.8.21:/home/multingr/
```

Архив содержит только изменённые исходники, сгенерированный Swagger, тесты и
документацию. Он применяется поверх уже установленной версии с валидацией;
это не самостоятельный полный дистрибутив. `.env`, Docker volumes, образцы и
пользовательский конфиг в архив не входят.

На сервере, до любых изменений, создайте отдельный каталог отката и сохраните
предыдущие настройки и ссылку на образ работающего генератора:

```bash
cd /home/multingr/mp_fileGen-validation
ROLLBACK=$(mktemp -d /home/multingr/filegen-rollback.XXXXXX)
chmod 700 "$ROLLBACK"
cp -p .env "$ROLLBACK/.env"
CID=$(docker-compose -p filegen-validation -f compose.validation.yaml ps -q generator)
test -n "$CID" && docker inspect --format '{{.Image}}' "$CID" > "$ROLLBACK/image-id"
printf 'Каталог отката: %s\n' "$ROLLBACK"
```

При ошибке не продолжайте: убедитесь, что указаны правильные каталог и проект.
Сохраните путь `ROLLBACK`. Архив исходников можно распаковывать только после
успешной подготовки. Не запускайте повторно `setup-validation.sh`.

```bash
tar -xzf /home/multingr/file-generator-swagger-update.tar.gz
nano .env
```

Сохраните прежние токены и другие параметры, измените следующие строки:

```dotenv
FILEGEN_BIND=10.130.8.21
FILEGEN_PORT=8080
APP_VERSION=swagger-20261102
```

Для прямого HTTP-доступа сохраните `VALIDATION_COOKIE_SECURE=false`.
HTTP не шифрует токены и SSH-креды: ограничьте доступ доверенной сетью или
используйте HTTPS. Новый APP_VERSION создаёт отдельный тег образа для отката;
при последующих обновлениях используйте новый уникальный тег.

## Сборка без остановки текущего приложения

```bash
docker-compose -p filegen-validation -f compose.validation.yaml config --quiet
docker-compose -p filegen-validation -f compose.validation.yaml build generator
```

При ошибке сборки не пересоздавайте контейнер. Прежний продолжает работать
на 8081. При необходимости верните `.env` из каталога отката.

## Переключение

Дождитесь завершения генерации и текущей проверки; временно отключите
автоматические проверки. Пересоздание процесса прерывает выполняющиеся задачи.
Убедитесь, что порт хоста 8080 свободен:

```bash
docker ps --format 'table {{.Names}}\t{{.Ports}}'
ss -ltnp 'sport = :8080'
```

Если на 8080 остался старый генератор, остановите только его по точному имени
и отключите ему автозапуск. Не ориентируйтесь на внутренний порт контейнера:
`8081->8080` не занимает порт хоста 8080.

```bash
docker update --restart=no ИМЯ_СТАРОГО_ГЕНЕРАТОРА_НА_8080
docker stop ИМЯ_СТАРОГО_ГЕНЕРАТОРА_НА_8080
```

Когда 8080 свободен:

```bash
docker-compose -p filegen-validation -f compose.validation.yaml up -d --no-deps --force-recreate generator
docker-compose -p filegen-validation -f compose.validation.yaml ps
docker-compose -p filegen-validation -f compose.validation.yaml logs --tail=50 generator
curl -fsS http://10.130.8.21:8080/api/v1/version
curl -fsS http://10.130.8.21:8080/swagger/doc.json > /dev/null
```

Эта команда сама остановит и заменит generator, ранее опубликованный на 8081.
Worker останется работающим. За счёт прежнего project name сохраняется тот же
volume с SSH-настройками и результатами. Не используйте `down -v` и не меняйте
project name. Генерируемые файлы не удаляются. После перезапуска войдите в
валидацию заново; при необходимости включите автоматические проверки.

UI: `http://10.130.8.21:8080/`

Swagger: `http://10.130.8.21:8080/swagger/index.html`

## Откат на 8081

Если терминал был закрыт, сначала задайте `ROLLBACK` равным сохранённому пути.
Верните прежний `.env` и пересоздайте generator без сборки:

```bash
cp -p "$ROLLBACK/.env" .env
docker-compose -p filegen-validation -f compose.validation.yaml up -d --no-deps --force-recreate generator
```

Старый образ остаётся под прежним тегом, поскольку обновление собиралось с новым
APP_VERSION. Его ID дополнительно сохранён в `image-id`. Исходники останутся
обновлёнными; при откате не выполняйте `build`, чтобы запустить именно прежний образ.
