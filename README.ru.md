# Open Defender Benchmarks

[English](README.md) · **Русский** · [简体中文](README.zh-CN.md)

Открытый бенчмарк для измерения потребления CPU и RAM [Open Defender](https://github.com/open-defender/open-defender) на двух ВМ с Linux. План охватывает семь мониторов по отдельности и в группах. Для мониторов с поддержкой логирования (`logger`) и блокирования (`blocker`) предусмотрены отдельные замеры в каждом режиме.

Оркестратор и офлайн-отчёт готовы к пилоту. Замеры на двух ВМ ещё предстоит проверить на хосте с VirtualBox.

## Запуск пилота

Установите Go 1.24 или новее, Vagrant и VirtualBox. Добавьте `vagrant` и `VBoxManage` в PATH и включите аппаратную виртуализацию. Используйте образ Linux amd64 с фиксированной версией, cgroup v2 и BTF. Подготовьте бинарник Open Defender для Linux amd64 из ревизии в матрице и получите его SHA-256.

```text
go run ./cmd/bench doctor
go run ./cmd/bench plan --suite smoke
go run ./cmd/bench run --suite smoke --agent PATH_TO_BINARY --agent-sha256 HEX_DIGEST --box-version VERSION
```

Имя образа по умолчанию `bento/ubuntu-24.04`. При подготовке целевой ВМ скрипт при необходимости включает BPF LSM в гостевом ядре и перезагружает гостя. Если выбираете другой образ через `--box NAME`, используйте образ с активным BPF LSM. Запускайте команды из корня репозитория. Результаты сохраняются в `results/<run-id>/`. Откройте `report.html` или используйте `summary.csv` для анализа. Команда `go run ./cmd/bench resume --run-id ID` продолжает прерванную серию, а `go run ./cmd/bench report --input results/ID` пересобирает отчёт.

Обычная последовательность включает `smoke`, `ip-1000` и `quick`. Для фаз 44 прогонов отводится 4 ч 47 мин 30 с плюс операции с ВМ и артефактами. Для полной матрицы запустите `reference` явно.

[Скрипты запуска](scripts/) вычисляют контрольную сумму агента и последовательно выполняют выбранные серии. Если серии не указаны, выполняется обычная последовательность. Для запуска одной серии из корня репозитория используйте одну из команд ниже.

| Оболочка | Пример |
|---|---|
| Bash на Linux | `bash scripts/run-benchmarks.sh /path/to/open-defender_amd64 smoke` |
| PowerShell на Windows | `.\scripts\run-benchmarks.ps1 -AgentPath 'C:\Downloads\open-defender_amd64' -Suites smoke` |
| Командная строка Windows | `scripts\run-benchmarks.bat -AgentPath "C:\Downloads\open-defender_amd64" -Suites smoke` |

Если не указать путь к агенту, скрипт запросит его. В Bash перечисляйте серии отдельными аргументами. В Windows используйте `-Suites "smoke,quick"`. Скрипты для Windows по умолчанию выделяют один vCPU на ВМ. Чтобы выделить два, задайте `-VmCpus 2`. Все скрипты по умолчанию используют образ Bento версии `202510.26.0`.

Если на Windows Ubuntu зависает при загрузке в VirtualBox, задайте `$env:BENCH_VM_CPUS = '1'` в PowerShell перед запуском новой серии. Обе ВМ получат по одному vCPU. Оркестратор сохранит настройку в манифесте и применит её при возобновлении серии. Сравнивайте прогоны с одинаковым числом vCPU.

GitHub запускает бенчмарк на выделенном Linux runner с меткой `open-defender-bench`. Задайте переменные репозитория `BENCH_AGENT_PATH`, `BENCH_AGENT_SHA256` и `BENCH_BOX_VERSION`. Для своего образа задайте `BENCH_BOX`. После успешного пилота включите запуск через `BENCH_RUNNER_ENABLED=true`. GitHub сохранит отчёты HTML, CSV и SVG как артефакты.

- [План разработки и критерии готовности](docs/PLAN.ru.md)
- [Методика измерений](docs/METHODOLOGY.ru.md)
- [Общая матрица экспериментов](profiles/reference.json)
