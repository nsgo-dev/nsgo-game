<h1 align="center">
  <img src="../../.github/banner.webp" alt="NSGo Game: пишите игры на Go и выпускайте одну кодовую базу для шести целевых платформ" width="100%">
</h1>

<p align="center">
  <a href="../../README.md">English</a> |
  <a href="README.zh-CN.md">简体中文</a> |
  <a href="README.zh-TW.md">繁體中文</a> |
  <a href="README.ja.md">日本語</a> |
  <a href="README.ko.md">한국어</a> |
  <a href="README.es.md">Español</a> |
  <a href="README.fr.md">Français</a> |
  <a href="README.de.md">Deutsch</a> |
  <a href="README.pt.md">Português</a> |
  <strong>Русский</strong> |
  <a href="README.it.md">Italiano</a> |
  <a href="README.vi.md">Tiếng Việt</a> |
  <a href="README.id.md">Bahasa Indonesia</a> |
  <a href="README.tr.md">Türkçe</a>
</p>

<p align="center">
  <strong>2D- и 3D-движок и набор инструментов для 3D в реальном времени на чистом Go для <a href="https://nsgo.dev">NSGo</a> — одна кодовая база для macOS, iOS, Windows, Linux, Android и Web.</strong>
</p>

<p align="center">
  <a href="https://github.com/nsgo-dev/game/releases/latest"><img alt="Release" src="https://img.shields.io/github/v/release/nsgo-dev/game"></a>
  <a href="https://pkg.go.dev/github.com/nsgo-dev/game"><img alt="Go Reference" src="https://pkg.go.dev/badge/github.com/nsgo-dev/game.svg"></a>
  <a href="../../LICENSE"><img alt="License" src="https://img.shields.io/badge/license-Apache--2.0-blue"></a>
</p>

<p align="center">
  <a href="https://nsgo.games">Сайт</a> ·
  <a href="https://nsgo.games/docs/">Документация</a> ·
  <a href="https://nsgo.games/zh/docs/">中文文档</a> ·
  <a href="https://nsgo.games/playground/">Playground</a> ·
  <a href="https://nsgo.games/showcase/">Витрина</a> ·
  <a href="https://nsgo.games/docs/api/">Справочник API</a> ·
  <a href="https://nsgo.games/llms.txt">llms.txt</a>
</p>

---

**NSGo Game** (`github.com/nsgo-dev/game`) даёт всё необходимое, чтобы создавать и выпускать полноценные 2D- и 3D-игры в приложениях [NSGo](https://github.com/nsgo-dev/nsgo) — на чистом Go, без единой строки рукописного C.

Игра рисует в одно представление NSGo (`Canvas`, пиксельный буфер, шейдер или GPU-представление), а HUD, экраны паузы, диалоги и настройки остаются обычными нативными представлениями NSGo с нативной типографикой, методами ввода и поддержкой специальных возможностей. Каждый пакет импортируется независимо и использует только публичный API NSGo, поэтому в приложение, которое не импортирует пакет, не попадает ни строчки его кода.

## Основные возможности

- **Чистый Go, шесть целевых платформ**: одна кодовая база на Go для **macOS, iOS, Windows, Linux, Android и Web** — без рукописного C и `cgo` ([Поддержка платформ](../../docs/en/platforms.md)).
- **Игра рисуется, интерфейс нативный**: мир игры рендерится в одном представлении с частотой 60 fps или частотой обновления дисплея, а счёт, меню и диалоги остаются нативными представлениями NSGo.
- **2D и 3D на общей основе**: `gameloop.Loop` с фиксированным шагом, действия ввода, звуковой микшер, ассеты, сохранения и переходы между сценами общие для 2D и 3D — их можно свободно сочетать в одной игре.
- **3D не только для игр**: описывайте 3D-сцены в текстовых файлах из примитивов, glTF-моделей и CSG-тел, проигрывайте их на перематываемых таймлайнах катсцен и рендерьте на GPU или без окна (headless) — на тех же пакетах работают инструменты вроде [Kiln](https://github.com/nsgo-dev/kiln-app) ([scenemodel](../../docs/en/scenemodel.md), [render3d](../../docs/en/render3d.md), [cutscene](../../docs/en/cutscene.md)).
- **Визуальный редактор 2D- и 3D-сцен**: `go tool game editor` открывает редактор с живым вьюпортом, иерархией сцены, инспектором, гизмо трансформаций, браузером ассетов и API плагинов на Go ([Руководство по редактору](../../docs/en/editor.md)).
- **Всё в текстовом YAML**: сцены, префабы, материалы, анимации, таблицы данных, паттерны пуль, квесты, раскладки ввода и настройки проекта хранятся в версионированном YAML с проверкой по схеме — их удобно ревьюить в Git и легко править как людям, так и ИИ-агентам ([Форматы файлов](../../docs/en/formats.md)).
- **Создан для ИИ-агентов, пишущих код**: в комплекте `llms.txt` / `llms-full.txt`, JSON Schema, инспекция сцены во время выполнения через [`game/mcp`](../../docs/en/mcp.md), детерминированные диффы [`statedump`](../../docs/en/statedump.md) и устанавливаемый [Agent Skill](../../docs/en/agent-skill.md).
- **141 модульный пакет и 23 стартовых шаблона**: от спрайтов, тайловых карт и физики твёрдых тел до PBR-рендеринга glTF, выделенных серверов и самостоятельно размещаемых таблиц лидеров — каждый пакет задокументирован и помечен как `stable` или `experimental` ([Стабильность API](../../docs/en/stability.md)).

## Быстрый старт

Требуются **Go 1.27+** и **NSGo `v0.4.0+`** (для сборки под iOS нужны macOS и Xcode).

```sh
# 1. Создать новый игровой проект (добавьте -template <name>, чтобы выбрать один из 17 жанров)
go run github.com/nsgo-dev/game/cmd/game@latest new mygame

# 2. Запустить нативно с горячей перезагрузкой при сохранении
cd mygame
go tool nsgo dev

# 3. Запустить в браузере (WebAssembly)
go tool nsgo dev -target web
```

Также можно скачать отдельное десктопное приложение **NSGo Game Editor** со страницы [GitHub Releases](https://github.com/nsgo-dev/game/releases/latest) (macOS `.dmg`, Windows `-setup.exe`, Linux `.AppImage`/`.deb`/`.pkg.tar.gz`; для создания проектов, запуска игр и сборки экспортов нужен **Go 1.27+** с [go.dev/dl](https://go.dev/dl/)), запустить его через Go или установить навык для ИИ-агентов:

```sh
# Установить отдельный NSGo Game Editor (macOS / Linux)
curl -fsSL https://github.com/nsgo-dev/game/releases/latest/download/install.sh | sh

# Или запустить редактор сцен напрямую через Go
go run github.com/nsgo-dev/game/cmd/game@latest editor

# Установить Agent Skill для ИИ-агентов
bunx skills add nsgo-dev/game
```

Полное пошаговое описание — в разделе [Начало работы](../../docs/en/getting-started.md) ([中文](../../docs/zh/getting-started.md)), а [учебник Star Catcher](../../docs/en/tutorial.md) ([中文](../../docs/zh/tutorial.md)) из 9 глав проведёт от пустого проекта до выпущенной игры.

## Обзор пакетов

Импортируйте из `github.com/nsgo-dev/game` только то, что нужно. Полный интерактивный каталог всех 141 пакета — на [nsgo.games/packages](https://nsgo.games/packages/), см. также [Стабильность API](../../docs/en/stability.md) ([中文](../../docs/zh/stability.md)).

| Область | Основные пакеты |
| --- | --- |
| **Ядро 2D** | `gameloop` ([Loop](../../docs/en/loop.md)), `sprite`, `tilemap`, `tilemap/tileshape`, `scene`, `sceneformat`, `screen`, `input`, `sound`, `text`, `assets`, `resource`, `save`, `math2d`, `random`, `mempool`, `spatial`, `loaderr` ([Ошибки](../../docs/en/errors.md)) |
| **Физика и навигация** | `physics` ([2D-твёрдые тела](../../docs/en/physics2d-rigid.md)), `physics3d`, `ai`, `ai/cover3d`, `ai/perception3d`, `pathfind`, `pathfind/navbake`, `pathfind3d`, `pathfind3d/navbake3d`, `vehicle3d` |
| **3D и рендеринг** | `math3d`, `scene3d`, `render3d`, `gltf`, `ktx2`, `scenemodel`, `anim3d`, `world3d`, `voxel` ([Руководство по Blender](../../docs/en/3d-models-blender.md)) |
| **Анимация и визуальные эффекты** | `tween`, `motion`, `animclip`, `skeletal`, `particles`, `pixelfx`, `lights2d`, `postfx`, `cutscene`, `quality`, `sessionstats` |
| **Геймплей и жанровые наборы** | `flow`, `dialogue`, `entities`, `platformer`, `rooms`, `worldmap`, `fog`, `procgen`, `stats`, `tags`, `inventory`, `ability`, `cues`, `quest`, `loot`, `rpgdata`, `battle`, `spawn`, `cards`, `bullets`, `fighting`, `framedata`, `rts`, `rhythm`, `idle`, `vn`, `undo`, `cards/deck`, `farming`, `gametime`, `hostbridge`, `match3`, `mergegame`, `placement`, `progression` |
| **UI, локализация и специальные возможности** | `gameui`, `l10n`, `a11y` |
| **Мультиплеер и онлайн** | `online/netplay`, `online/gameserver`, `online/accounts`, `online/cloudsave`, `online/leaderboard`, `online/leaderboard/selfhost`, `online/achievements`, `online/presence`, `online/steam`, `online/steamworks`, `online/eos`, `online/liveops`, `online/admin`, `online/audit`, `online/servicehealth`, `online/backend`, `online/wsclient`, `online/economy`, `online/records`, `online/social`, `online/realtime`, `online/lan`, `online/portmap`, `online/antiaddiction`, `modding`, `gameplugin` |
| **Редактор, инструменты и тестирование** | `editor`, `project`, `tooling/refs`, `tooling/gamedebug`, `mcp`, `replay`, `statedump`, `tooling/playtest`, `gametest`, `softraster`, `placeholder`, `datatable`, `jsonschema`, `importsettings`, `tooling/library` |

## Стартовые шаблоны

Командой `go run github.com/nsgo-dev/game/cmd/game@latest new -template <name> mygame` (или `nsgo init -template github.com/nsgo-dev/game/template/<name>`) можно создать рабочую протестированную игру в одном из 17 жанров. Подробности — в выводе `go run github.com/nsgo-dev/game/cmd/game@latest new -list` или в разделе [Шаблоны](../../docs/en/templates.md) ([中文](../../docs/zh/templates.md)).

| 2D-шаблоны | Описание | 3D и специальные шаблоны | Описание |
| --- | --- | --- | --- |
| `starter` | Минимальный 2D-стартер: нажимайте, чтобы набирать очки (по умолчанию) | `action3d` | 3D-экшен-приключение от третьего лица с орбитальной камерой и смешиванием анимаций |
| `platformer2d` | Платформер с боковой прокруткой, coyote time, буфером прыжка и комнатами | `fps3d` | 3D-шутер от первого лица на арене с hitscan- и снарядным оружием и волнами ИИ |
| `rpg2d` | RPG с видом сверху, ветвящимися диалогами, инвентарём, квестами и сохранениями | `racing3d` | 3D-гонки по трассе на raycast-машинах с соперниками, чекпоинтами и призраком лучшего круга |
| `roguelike2d` | Пошаговый рогалик из 5 этажей с сидом, BSP-пещерами и таблицами добычи | `fighting2d` | 2D-файтинг 1 на 1 с motion-вводом, комбо, фреймдатой и компьютерным соперником |
| `towerdefense2d` | Улучшаемые башни, волны врагов в YAML, экономика и жизни | `cards2d` | Однопользовательская карточная игра с drag-and-drop, колодой в YAML и раздачей |
| `rts2d` | Стычка в стратегии реального времени с туманом войны, полями потоков и группами юнитов | `puzzle2d` | Сеточная головоломка со сдвигом, уровнями в YAML, отменой/повтором и рейтингом в звёздах |
| `shmup2d` | Вертикальный шутер с паттернами пуль в YAML, волнами и трёхфазным боссом | `rhythm` | Ритм-игра на 4 дорожки с картами битов, аудиочасами и калибровкой задержки |
| `idle` | Генераторы, улучшения, большие числа, офлайн-прогресс и престиж | `visualnovel` | Ветвящаяся визуальная новелла на Yarn Spinner с журналом, сохранениями и EN/中文 |
| `coop2d` | Авторитетные правила кооперативной комнаты: коды комнат, ссылки-приглашения, повторное подключение, оживление и респаун (транспорта пока нет) | | |
| `versus2d` | Онлайн-дуэль один на один с rollback-неткодом: коды комнат и ссылки-приглашения через ретранслятор, который запускает сама игра, реванши и локальный режим | | |

## Играбельные примеры

Примеры можно запустить прямо в браузере в [Playground](https://nsgo.games/playground/) или локально командой `go tool nsgo dev ./examples/<name>`.

| Пример | Жанр / акцент | Исходный код |
| --- | --- | --- |
| **Cave Run** | 2D-платформер с боковой прокруткой, нативным HUD и меню | [`examples/caverun`](../../examples/caverun/) |
| **Crypt Quest** | Тайловое подземелье с видом сверху на всех шести платформах | [`examples/cryptquest`](../../examples/cryptquest/) |
| **Starburst** | Twin-stick-шутер на арене с частицами, физикой и вводом | [`examples/starburst`](../../examples/starburst/) |
| **Fountain** | Стресс-тест частиц, поддерживающий 5000 активных частиц | [`examples/fountain`](../../examples/fountain/) |
| **Slide Gem** | Ориентированная на касания игра «три в ряд» со сдвигом на поле 6×6 без внешних ассетов | [`examples/slidegem`](../../examples/slidegem/) |
| **Lantern 3D** | Переключение между 2D- и 3D-сценами с диорамой glTF, PBR-освещением и общими вводом и звуком | [`examples/lantern3d`](../../examples/lantern3d/) |
| **Field Medic** | Небольшая игра со своим редактором сцен и плагином редактора | [`examples/fieldmedic`](../../examples/fieldmedic/) |
| **Star Catcher** | Игра из полного пошагового учебника в 9 главах | [`examples/tutorial`](../../examples/tutorial/) |
| **Observatory** | Сцена визуальной новеллы с двумя персонажами, выборами, журналом, автопрокруткой и пропуском | [`examples/observatory`](../../examples/observatory/) |
| **Dedicated Server** | Матч с фиксированным шагом в обычном процессе Go, без приложения NSGo и cgo (`go build`, а не `nsgo dev`) | [`examples/dedicatedserver`](../../examples/dedicatedserver/) |

## Документация

| Тема | English | 简体中文 |
| --- | --- | --- |
| Обзор и архитектура | [Overview](../../docs/en/index.md) | [概览](../../docs/zh/index.md) |
| Установка и первая игра | [Getting Started](../../docs/en/getting-started.md) | [快速开始](../../docs/zh/getting-started.md) |
| Пошаговое руководство в 9 главах | [Tutorial: Star Catcher](../../docs/en/tutorial.md) | [教程：Star Catcher](../../docs/zh/tutorial.md) |
| Визуальный редактор сцен | [Scene Editor](../../docs/en/editor.md) | [场景编辑器](../../docs/zh/editor.md) |
| Текстовые форматы YAML и схемы | [File Formats](../../docs/en/formats.md) · [Schemas](../../docs/en/schemas.md) | [文件格式](../../docs/zh/formats.md) · [Schema](../../docs/zh/schemas.md) |
| Стартовые шаблоны и CLI | [Templates](../../docs/en/templates.md) · [CLI](../../docs/en/cli.md) | [模板](../../docs/zh/templates.md) · [命令行](../../docs/zh/cli.md) |
| 3D и конвейер Blender | [3D Models from Blender](../../docs/en/3d-models-blender.md) | [从 Blender 导入 3D 模型](../../docs/zh/3d-models-blender.md) |
| ИИ-агенты и MCP | [MCP](../../docs/en/mcp.md) · [Agent Skill](../../docs/en/agent-skill.md) | [MCP](../../docs/zh/mcp.md) · [智能体技能](../../docs/zh/agent-skill.md) |
| Переход с другого движка | [Godot](../../docs/en/from-godot.md) · [Unity](../../docs/en/from-unity.md) · [Unreal Engine](../../docs/en/from-unreal.md) · [Ebitengine](../../docs/en/from-ebitengine.md) · [GameMaker](../../docs/en/from-gamemaker.md) · [Construct](../../docs/en/from-construct.md) · [RPG Maker](../../docs/en/from-rpgmaker.md) | [Godot](../../docs/zh/from-godot.md) · [Unity](../../docs/zh/from-unity.md) · [Unreal Engine](../../docs/zh/from-unreal.md) · [Ebitengine](../../docs/zh/from-ebitengine.md) · [GameMaker](../../docs/zh/from-gamemaker.md) · [Construct](../../docs/zh/from-construct.md) · [RPG Maker](../../docs/zh/from-rpgmaker.md) |
| Стабильность API, платформы и выпуск | [API Stability](../../docs/en/stability.md) · [Platform Support](../../docs/en/platforms.md) · [Building & Shipping](../../docs/en/shipping.md) · [Shipping on Steam](../../docs/en/steam.md) | [API 稳定性](../../docs/zh/stability.md) · [平台支持](../../docs/zh/platforms.md) · [构建与发布](../../docs/zh/shipping.md) · [发布到 Steam](../../docs/zh/steam.md) |

## Структура репозитория

```text
game/
├─ go.mod / go.work     Go-модуль github.com/nsgo-dev/game (в корне нет Go-файлов; библиотеки в pkg/)
├─ cmd/                 бинарники, поставляемые пользователям (game, nsgo-game, editor и демоны сервисов)
├─ internal/            общие для поддеревьев вспомогательные пакеты, реализация CLI, библиотеки только для репозитория, проверки по всему репозиторию и CI-фикстура sizeprobe
├─ pkg/                 библиотечные пакеты (github.com/nsgo-dev/game/pkg/<name>)
│  ├─ online/           онлайн-сервисы и netplay
│  ├─ tooling/          инструменты сборки и разработки, которые не линкуются в релизную сборку
│  └─ editor/           редактор сцен (theme/, keychain/, editorcmd/, editormcp/, internal/<feature>/)
├─ template/            23 стартовых шаблона-Go-модуля для game new / nsgo init
├─ examples/            играбельные примеры игр, выделенный сервер, примеры визуальных новелл и учебник из 9 глав
├─ library/             общий индекс библиотеки ассетов, плагинов и шаблонов
├─ skills/              пакет Agent Skills (bunx skills add nsgo-dev/game)
├─ docs/                двуязычная документация сайта (en/ и zh/)
├─ docs/design/editor/       дизайн-макеты редактора, которые реализует pkg/editor
├─ apps/website/             официальный сайт https://nsgo.games (TanStack Start + React)
├─ tools/benchmarks/          базовые результаты бенчмарков и бюджеты размера пакетов
├─ tools/               модуль инструментов для контрибьюторов (changelog, agenteval, gameschema, gameapi, pixelfxref)
└─ .github/changelog.d/         фрагменты журнала изменений для релизов
```

## Платформы и совместимость

| `game` | Go | NSGo | Целевые платформы |
| --- | --- | --- | --- |
| `v0.5.1` | `1.27+` | `v0.4.0+` | macOS, iOS, Windows, Linux, Android, Web ([матрица возможностей](../../docs/en/platforms.md)) |

Поддержка возможностей и покрытие тестами в CI различаются в зависимости от платформы — матрица по возможностям, экспериментальные платформы (HarmonyOS, tvOS, watchOS и мини-программы) и ссылки на пробелы в upstream описаны в разделе [Поддержка платформ](../../docs/en/platforms.md) ([中文](../../docs/zh/platforms.md)). Консоли (Nintendo Switch, PlayStation и Xbox) не поддерживаются: их SDK распространяются под NDA и требуют инструментов сборки C, тогда как NSGo и этот репозиторий написаны на чистом Go без рукописного C. О подписи, нотаризации, упаковке для магазинов и кросс-платформенной проверке `nsgo check` см. [Сборка и выпуск](../../docs/en/shipping.md).

## Участие и лицензия

Мы рады вкладу — команды для локальных тестов, кросс-платформенные проверки, соглашения о коде и правила оформления pull request описаны в [CONTRIBUTING.md](../CONTRIBUTING.md).

Распространяется по [лицензии Apache-2.0](../../LICENSE).
