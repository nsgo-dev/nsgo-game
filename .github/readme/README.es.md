<h1 align="center">
  <img src="../../.github/banner.webp" alt="NSGo Game: escribe juegos en Go y distribuye una sola base de código a seis plataformas de destino" width="100%">
</h1>

<p align="center">
  <a href="../../README.md">English</a> |
  <a href="README.zh-CN.md">简体中文</a> |
  <a href="README.zh-TW.md">繁體中文</a> |
  <a href="README.ja.md">日本語</a> |
  <a href="README.ko.md">한국어</a> |
  <strong>Español</strong> |
  <a href="README.fr.md">Français</a> |
  <a href="README.de.md">Deutsch</a> |
  <a href="README.pt.md">Português</a> |
  <a href="README.ru.md">Русский</a> |
  <a href="README.it.md">Italiano</a> |
  <a href="README.vi.md">Tiếng Việt</a> |
  <a href="README.id.md">Bahasa Indonesia</a> |
  <a href="README.tr.md">Türkçe</a>
</p>

<p align="center">
  <strong>Un motor de juegos 2D y 3D y kit de 3D en tiempo real escrito íntegramente en Go para <a href="https://nsgo.dev">NSGo</a>: una sola base de código para macOS, iOS, Windows, Linux, Android y Web.</strong>
</p>

<p align="center">
  <a href="https://github.com/nsgo-dev/game/releases/latest"><img alt="Release" src="https://img.shields.io/github/v/release/nsgo-dev/game"></a>
  <a href="https://pkg.go.dev/github.com/nsgo-dev/game"><img alt="Go Reference" src="https://pkg.go.dev/badge/github.com/nsgo-dev/game.svg"></a>
  <a href="../../LICENSE"><img alt="License" src="https://img.shields.io/badge/license-Apache--2.0-blue"></a>
</p>

<p align="center">
  <a href="https://nsgo.games">Sitio web</a> ·
  <a href="https://nsgo.games/docs/">Documentación</a> ·
  <a href="https://nsgo.games/zh/docs/">中文文档</a> ·
  <a href="https://nsgo.games/playground/">Playground</a> ·
  <a href="https://nsgo.games/showcase/">Galería</a> ·
  <a href="https://nsgo.games/docs/api/">Referencia de la API</a> ·
  <a href="https://nsgo.games/llms.txt">llms.txt</a>
</p>

---

**NSGo Game** (`github.com/nsgo-dev/game`) añade todo lo necesario para crear y publicar juegos 2D y 3D completos en aplicaciones [NSGo](https://github.com/nsgo-dev/nsgo), en Go puro y sin una sola línea de C escrita a mano.

El juego dibuja en una vista de NSGo (`Canvas`, búfer de píxeles, shader o vista GPU), mientras que el HUD, las pantallas de pausa, los diálogos y los ajustes siguen siendo vistas nativas normales de NSGo, con tipografía, métodos de entrada y accesibilidad nativos. Cada paquete se importa de forma independiente y solo usa la API pública de NSGo, así que una aplicación que no importa un paquete no enlaza nada de él.

## Características principales

- **Go puro, seis plataformas de destino**: distribuye una sola base de código Go a **macOS, iOS, Windows, Linux, Android y Web**, sin C escrito a mano ni `cgo` ([Plataformas compatibles](../../docs/en/platforms.md)).
- **Juego dibujado, interfaz nativa**: renderiza el mundo a 60 fps o a la frecuencia de refresco de la pantalla en una sola vista, mientras puntuaciones, menús y diálogos siguen siendo vistas nativas de NSGo.
- **2D y 3D sobre una base común**: el `gameloop.Loop` de paso fijo, las acciones de entrada, el mezclador de sonido, los recursos, las partidas guardadas y las transiciones de escena son comunes a 2D y 3D; puedes combinar ambos libremente en un mismo juego.
- **3D más allá de los juegos**: describe escenas 3D en archivos de texto con primitivas, modelos glTF y sólidos CSG, reprodúcelas en líneas de tiempo de cinemáticas que admiten saltos y renderízalas en la GPU o sin ventana (headless); los mismos paquetes impulsan herramientas como [Kiln](https://github.com/nsgo-dev/kiln-app) ([scenemodel](../../docs/en/scenemodel.md), [render3d](../../docs/en/render3d.md), [cutscene](../../docs/en/cutscene.md)).
- **Editor visual de escenas 2D y 3D**: ejecuta `go tool game editor` para tener viewport en vivo, jerarquía de escena, inspector, gizmos de transformación, explorador de recursos y una API de plugins en Go ([Guía del editor](../../docs/en/editor.md)).
- **Todo en YAML de texto plano**: escenas, prefabs, materiales, animaciones, tablas de datos, patrones de balas, misiones, mapas de entrada y ajustes del proyecto son YAML versionado y validado contra un esquema, fácil de revisar en Git y de editar tanto por personas como por agentes de IA ([Formatos de archivo](../../docs/en/formats.md)).
- **Pensado para agentes de programación con IA**: incluye `llms.txt` / `llms-full.txt`, JSON Schemas, inspección de escenas en tiempo de ejecución mediante [`game/mcp`](../../docs/en/mcp.md), diffs deterministas con [`statedump`](../../docs/en/statedump.md) y una [Agent Skill](../../docs/en/agent-skill.md) instalable.
- **141 paquetes modulares y 23 plantillas de inicio**: desde sprites, tilemaps y física de cuerpos rígidos hasta renderizado PBR de glTF, servidores dedicados y tablas de clasificación autoalojadas; cada paquete está documentado y marcado como `stable` o `experimental` ([Estabilidad de la API](../../docs/en/stability.md)).

## Inicio rápido

Requiere **Go 1.27+** y **NSGo `v0.4.0+`** (las compilaciones para iOS requieren macOS y Xcode).

```sh
# 1. Crear un proyecto de juego nuevo (añade -template <name> para elegir entre 17 géneros)
go run github.com/nsgo-dev/game/cmd/game@latest new mygame

# 2. Ejecutar de forma nativa con recarga en caliente al guardar
cd mygame
go tool nsgo dev

# 3. Ejecutar en el navegador (WebAssembly)
go tool nsgo dev -target web
```

También puedes descargar el **NSGo Game Editor** de escritorio independiente desde [GitHub Releases](https://github.com/nsgo-dev/game/releases/latest) (macOS `.dmg`, Windows `-setup.exe`, Linux `.AppImage`/`.deb`/`.pkg.tar.gz`; requiere **Go 1.27+** de [go.dev/dl](https://go.dev/dl/) para crear proyectos, jugar y generar exportaciones), lanzarlo desde Go o instalar la skill para agentes de programación:

```sh
# Instalar el NSGo Game Editor independiente (macOS / Linux)
curl -fsSL https://github.com/nsgo-dev/game/releases/latest/download/install.sh | sh

# O ejecutar el editor de escenas directamente con Go
go run github.com/nsgo-dev/game/cmd/game@latest editor

# Instalar la Agent Skill para agentes de programación
bunx skills add nsgo-dev/game
```

Consulta [Primeros pasos](../../docs/en/getting-started.md) ([中文](../../docs/zh/getting-started.md)) para la guía completa, o sigue el [Tutorial: Star Catcher](../../docs/en/tutorial.md) ([中文](../../docs/zh/tutorial.md)) de 9 capítulos, que va de un proyecto vacío a un juego publicado.

## Resumen de paquetes

Importa de `github.com/nsgo-dev/game` solo lo que necesites. Explora el catálogo interactivo completo de los 141 paquetes en [nsgo.games/packages](https://nsgo.games/packages/) o consulta [Estabilidad de la API](../../docs/en/stability.md) ([中文](../../docs/zh/stability.md)).

| Área | Paquetes principales |
| --- | --- |
| **Núcleo 2D** | `gameloop` ([Loop](../../docs/en/loop.md)), `sprite`, `tilemap`, `tilemap/tileshape`, `scene`, `sceneformat`, `screen`, `input`, `sound`, `text`, `assets`, `resource`, `save`, `math2d`, `random`, `mempool`, `spatial`, `loaderr` ([Errores](../../docs/en/errors.md)) |
| **Física y navegación** | `physics` ([Cuerpos rígidos 2D](../../docs/en/physics2d-rigid.md)), `physics3d`, `ai`, `ai/cover3d`, `ai/perception3d`, `pathfind`, `pathfind/navbake`, `pathfind3d`, `pathfind3d/navbake3d`, `vehicle3d` |
| **3D y renderizado** | `math3d`, `scene3d`, `render3d`, `gltf`, `ktx2`, `scenemodel`, `anim3d`, `world3d`, `voxel` ([Guía de Blender](../../docs/en/3d-models-blender.md)) |
| **Animación y efectos visuales** | `tween`, `motion`, `animclip`, `skeletal`, `particles`, `pixelfx`, `lights2d`, `postfx`, `cutscene`, `quality`, `sessionstats` |
| **Jugabilidad y kits por género** | `flow`, `dialogue`, `entities`, `platformer`, `rooms`, `worldmap`, `fog`, `procgen`, `stats`, `tags`, `inventory`, `ability`, `cues`, `quest`, `loot`, `rpgdata`, `battle`, `spawn`, `cards`, `bullets`, `fighting`, `framedata`, `rts`, `rhythm`, `idle`, `vn`, `undo`, `cards/deck`, `farming`, `gametime`, `hostbridge`, `match3`, `mergegame`, `placement`, `progression` |
| **Interfaz, localización y accesibilidad** | `gameui`, `l10n`, `a11y` |
| **Multijugador y servicios en línea** | `online/netplay`, `online/gameserver`, `online/accounts`, `online/cloudsave`, `online/leaderboard`, `online/leaderboard/selfhost`, `online/achievements`, `online/presence`, `online/steam`, `online/steamworks`, `online/eos`, `online/liveops`, `online/admin`, `online/audit`, `online/servicehealth`, `online/backend`, `online/wsclient`, `online/economy`, `online/records`, `online/social`, `online/realtime`, `online/lan`, `online/portmap`, `online/antiaddiction`, `modding`, `gameplugin` |
| **Editor, herramientas y pruebas** | `editor`, `project`, `tooling/refs`, `tooling/gamedebug`, `mcp`, `replay`, `statedump`, `tooling/playtest`, `gametest`, `softraster`, `placeholder`, `datatable`, `jsonschema`, `importsettings`, `tooling/library` |

## Plantillas de inicio

Genera un juego funcional y con pruebas en cualquiera de los 17 géneros con `go run github.com/nsgo-dev/game/cmd/game@latest new -template <name> mygame` (o `nsgo init -template github.com/nsgo-dev/game/template/<name>`). Ejecuta `go run github.com/nsgo-dev/game/cmd/game@latest new -list` o lee [Plantillas](../../docs/en/templates.md) ([中文](../../docs/zh/templates.md)) para más detalles.

| Plantillas 2D | Descripción | Plantillas 3D y especializadas | Descripción |
| --- | --- | --- | --- |
| `starter` | Plantilla 2D mínima: toca para sumar puntos (por defecto) | `action3d` | Aventura de acción 3D en tercera persona con cámara orbital y animaciones mezcladas |
| `platformer2d` | Plataformas de desplazamiento lateral con coyote time, búfer de salto y salas | `fps3d` | Shooter 3D en primera persona en una arena con armas hitscan/de proyectil y oleadas de IA |
| `rpg2d` | RPG con vista cenital, diálogos ramificados, inventario, misiones y partidas guardadas | `racing3d` | Carreras en circuito 3D con coches por raycast, rivales, puntos de control y fantasma de la mejor vuelta |
| `roguelike2d` | Roguelike por turnos de 5 pisos con semilla, cuevas BSP y tablas de botín | `fighting2d` | Juego de lucha 2D 1 contra 1 con entradas de movimiento, combos, frame data y rival controlado por la CPU |
| `towerdefense2d` | Torres mejorables, oleadas de enemigos en YAML, economía y vidas | `cards2d` | Juego de cartas para un jugador con arrastrar y soltar, mazo en YAML y repartos |
| `rts2d` | Escaramuza de estrategia en tiempo real con niebla de guerra, flow fields y grupos de control | `puzzle2d` | Puzle de piezas deslizantes en cuadrícula con niveles en YAML, deshacer/rehacer y valoración por estrellas |
| `shmup2d` | Shooter vertical con patrones de balas en YAML, oleadas y jefe de 3 fases | `rhythm` | Juego de ritmo de 4 carriles con mapas de ritmo, reloj de audio y calibración de latencia |
| `idle` | Generadores, mejoras, números grandes, progreso sin conexión y prestigio | `visualnovel` | Novela visual ramificada con Yarn Spinner, historial, partidas guardadas y EN/中文 |
| `coop2d` | Reglas autoritativas de salas cooperativas: códigos de sala, enlaces de invitación, reconexión, reanimación y reaparición (aún sin transporte) | | |
| `versus2d` | Duelo en línea 1 contra 1 con netcode de rollback, códigos de sala y enlaces de invitación a través de un relay que sirve el propio juego, revanchas y versus local | | |

## Ejemplos jugables

Prueba los ejemplos directamente en el navegador en el [Playground](https://nsgo.games/playground/) o ejecútalos en local con `go tool nsgo dev ./examples/<name>`.

| Ejemplo | Género / enfoque | Código fuente |
| --- | --- | --- |
| **Cave Run** | Plataformas 2D de desplazamiento lateral con HUD y menús nativos | [`examples/caverun`](../../examples/caverun/) |
| **Crypt Quest** | Aventura de mazmorras por casillas con vista cenital en las seis plataformas | [`examples/cryptquest`](../../examples/cryptquest/) |
| **Starburst** | Shooter de arena twin-stick con partículas, física y entrada | [`examples/starburst`](../../examples/starburst/) |
| **Fountain** | Prueba de estrés de partículas con 5000 partículas activas | [`examples/fountain`](../../examples/fountain/) |
| **Slide Gem** | Match-3 deslizante de 6×6 pensado para pantallas táctiles, sin recursos externos | [`examples/slidegem`](../../examples/slidegem/) |
| **Lantern 3D** | Cambio de escena 2D ↔ 3D con un diorama glTF, iluminación PBR y entrada/audio compartidos | [`examples/lantern3d`](../../examples/lantern3d/) |
| **Field Medic** | Juego pequeño que incluye su propio editor de escenas y un plugin de editor | [`examples/fieldmedic`](../../examples/fieldmedic/) |
| **Star Catcher** | Juego completo del tutorial paso a paso de 9 capítulos | [`examples/tutorial`](../../examples/tutorial/) |
| **Observatory** | Escena de novela visual con dos personajes, elecciones, historial, avance automático y salto | [`examples/observatory`](../../examples/observatory/) |
| **Dedicated Server** | Partida de paso fijo en un proceso Go normal, sin aplicación NSGo ni cgo (`go build`, no `nsgo dev`) | [`examples/dedicatedserver`](../../examples/dedicatedserver/) |

## Documentación

| Tema | English | 简体中文 |
| --- | --- | --- |
| Visión general y arquitectura | [Overview](../../docs/en/index.md) | [概览](../../docs/zh/index.md) |
| Instalación y primer juego | [Getting Started](../../docs/en/getting-started.md) | [快速开始](../../docs/zh/getting-started.md) |
| Recorrido en 9 capítulos | [Tutorial: Star Catcher](../../docs/en/tutorial.md) | [教程：Star Catcher](../../docs/zh/tutorial.md) |
| Editor visual de escenas | [Scene Editor](../../docs/en/editor.md) | [场景编辑器](../../docs/zh/editor.md) |
| Formatos YAML de texto plano y esquemas | [File Formats](../../docs/en/formats.md) · [Schemas](../../docs/en/schemas.md) | [文件格式](../../docs/zh/formats.md) · [Schema](../../docs/zh/schemas.md) |
| Plantillas de inicio y CLI | [Templates](../../docs/en/templates.md) · [CLI](../../docs/en/cli.md) | [模板](../../docs/zh/templates.md) · [命令行](../../docs/zh/cli.md) |
| 3D y flujo de trabajo con Blender | [3D Models from Blender](../../docs/en/3d-models-blender.md) | [从 Blender 导入 3D 模型](../../docs/zh/3d-models-blender.md) |
| Agentes de IA y MCP | [MCP](../../docs/en/mcp.md) · [Agent Skill](../../docs/en/agent-skill.md) | [MCP](../../docs/zh/mcp.md) · [智能体技能](../../docs/zh/agent-skill.md) |
| Migrar desde otro motor | [Godot](../../docs/en/from-godot.md) · [Unity](../../docs/en/from-unity.md) · [Unreal Engine](../../docs/en/from-unreal.md) · [Ebitengine](../../docs/en/from-ebitengine.md) · [GameMaker](../../docs/en/from-gamemaker.md) · [Construct](../../docs/en/from-construct.md) · [RPG Maker](../../docs/en/from-rpgmaker.md) | [Godot](../../docs/zh/from-godot.md) · [Unity](../../docs/zh/from-unity.md) · [Unreal Engine](../../docs/zh/from-unreal.md) · [Ebitengine](../../docs/zh/from-ebitengine.md) · [GameMaker](../../docs/zh/from-gamemaker.md) · [Construct](../../docs/zh/from-construct.md) · [RPG Maker](../../docs/zh/from-rpgmaker.md) |
| Estabilidad de la API, plataformas y publicación | [API Stability](../../docs/en/stability.md) · [Platform Support](../../docs/en/platforms.md) · [Building & Shipping](../../docs/en/shipping.md) · [Shipping on Steam](../../docs/en/steam.md) | [API 稳定性](../../docs/zh/stability.md) · [平台支持](../../docs/zh/platforms.md) · [构建与发布](../../docs/zh/shipping.md) · [发布到 Steam](../../docs/zh/steam.md) |

## Estructura del repositorio

```text
game/
├─ go.mod / go.work     módulo Go github.com/nsgo-dev/game (sin archivos Go en la raíz; bibliotecas en pkg/)
├─ cmd/                 binarios que se distribuyen a los usuarios (game, nsgo-game, editor y los daemons de servicio)
├─ internal/            utilidades compartidas entre subárboles, la implementación de la CLI, bibliotecas internas del repositorio, comprobaciones de todo el repositorio y el fixture de CI sizeprobe
├─ pkg/                 paquetes de biblioteca (github.com/nsgo-dev/game/pkg/<name>)
│  ├─ online/           servicios en línea y netplay
│  ├─ tooling/          herramientas de compilación y desarrollo que una compilación de release no enlaza
│  └─ editor/           el editor de escenas (theme/, keychain/, editorcmd/, editormcp/, internal/<feature>/)
├─ template/            23 plantillas de inicio como módulos Go para game new / nsgo init
├─ examples/            juegos de ejemplo jugables, el servidor dedicado, ejemplos de novela visual y el tutorial de 9 capítulos
├─ library/             índice de la biblioteca compartida de recursos, plugins y plantillas
├─ skills/              paquete de Agent Skills (bunx skills add nsgo-dev/game)
├─ docs/                documentación bilingüe del sitio (en/ y zh/)
├─ docs/design/editor/       artboards de diseño del editor que implementa pkg/editor
├─ apps/website/             sitio oficial en https://nsgo.games (TanStack Start + React)
├─ tools/benchmarks/          línea base de benchmarks y presupuestos de tamaño de paquetes
├─ tools/               módulo de herramientas para contribuidores (changelog, agenteval, gameschema, gameapi, pixelfxref)
└─ .github/changelog.d/         fragmentos del changelog de cada versión
```

## Plataformas y compatibilidad

| `game` | Go | NSGo | Plataformas de destino |
| --- | --- | --- | --- |
| `v0.5.1` | `1.27+` | `v0.4.0+` | macOS, iOS, Windows, Linux, Android, Web ([matriz de funciones](../../docs/en/platforms.md)) |

La compatibilidad de funciones y la cobertura de pruebas en CI varían según la plataforma; consulta [Plataformas compatibles](../../docs/en/platforms.md) ([中文](../../docs/zh/platforms.md)) para la matriz por función, las plataformas experimentales (HarmonyOS, tvOS, watchOS y miniprogramas) y los enlaces a las carencias pendientes en upstream. Las consolas (Nintendo Switch, PlayStation y Xbox) quedan fuera del alcance: sus SDK están bajo NDA y requieren toolchains de C, mientras que NSGo y este repositorio son Go puro sin C escrito a mano. Consulta [Compilación y publicación](../../docs/en/shipping.md) para la firma, la notarización, el empaquetado para tiendas y `nsgo check` entre plataformas.

## Contribuir y licencia

Las contribuciones son bienvenidas; consulta [CONTRIBUTING.md](../CONTRIBUTING.md) para los comandos de prueba en local, las comprobaciones entre plataformas, las convenciones de código y las pautas para pull requests.

Publicado bajo la [licencia Apache-2.0](../../LICENSE).
