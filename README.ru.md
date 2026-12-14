# Open Defender Benchmarks

[English](README.md) · **Русский** · [简体中文](README.zh-CN.md)

Открытый бенчмарк для измерения потребления CPU и RAM [Open Defender](https://github.com/open-defender/open-defender) на двух ВМ с Linux. План охватывает семь мониторов по отдельности и в группах. Для мониторов с поддержкой логирования (`logger`) и блокирования (`blocker`) предусмотрены отдельные замеры в каждом режиме.

Оркестратор и офлайн-отчёт готовы к пилоту. Замеры на двух ВМ ещё предстоит проверить на хосте с VirtualBox.

## Запуск пилота

Установите Go 1.24 или новее, Vagrant и VirtualBox. Добавьте `vagrant` и `VBoxManage` в PATH и включите аппаратную виртуализацию. Используйте образ Linux amd64 с фиксированной версией, cgroup v2, BTF и активным BPF LSM. Подготовьте бинарник Open Defender для Linux amd64 из ревизии в матрице и получите его SHA-256.

```text
go run ./cmd/bench doctor
go run ./cmd/bench plan --suite smoke
go run ./cmd/bench run --suite smoke --agent PATH_TO_BINARY --agent-sha256 HEX_DIGEST --box-version VERSION
```

Имя образа по умолчанию `bento/ubuntu-24.04`. Если в нём нет активного BPF LSM, укажите проверенный образ через `--box NAME`. Запускайте команды из корня репозитория. Результаты сохраняются в `results/<run-id>/`. Откройте `report.html` или используйте `summary.csv` для анализа. Команда `go run ./cmd/bench resume --run-id ID` продолжает прерванную серию, а `go run ./cmd/bench report --input results/ID` пересобирает отчёт.

После успешной серии `smoke` запустите `ip-1000`, чтобы проверить число источников за 15 минут каждого прогона. Полная матрица доступна в серии `reference`.

GitHub запускает бенчмарк на выделенном Linux runner с меткой `open-defender-bench`. Задайте переменные репозитория `BENCH_AGENT_PATH`, `BENCH_AGENT_SHA256` и `BENCH_BOX_VERSION`. Для своего образа задайте `BENCH_BOX`. После успешного пилота включите запуск через `BENCH_RUNNER_ENABLED=true`. GitHub сохранит отчёты HTML, CSV и SVG как артефакты.

- [План разработки и критерии готовности](docs/PLAN.ru.md)
- [Методика измерений](docs/METHODOLOGY.ru.md)
- [Общая матрица экспериментов](profiles/reference.json)
