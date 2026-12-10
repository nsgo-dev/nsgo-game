<h1 align="center">
  <img src="../../.github/banner.webp" alt="NSGo Game: escreva jogos em Go e publique uma única base de código em seis alvos de build" width="100%">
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
  <strong>Português</strong> |
  <a href="README.ru.md">Русский</a> |
  <a href="README.it.md">Italiano</a> |
  <a href="README.vi.md">Tiếng Việt</a> |
  <a href="README.id.md">Bahasa Indonesia</a> |
  <a href="README.tr.md">Türkçe</a>
</p>

<p align="center">
  <strong>Um motor de jogos 2D e 3D e kit de 3D em tempo real escrito inteiramente em Go para <a href="https://nsgo.dev">NSGo</a>: uma única base de código para macOS, iOS, Windows, Linux, Android e Web.</strong>
</p>

<p align="center">
  <a href="https://github.com/nsgo-dev/game/releases/latest"><img alt="Release" src="https://img.shields.io/github/v/release/nsgo-dev/game"></a>
  <a href="https://pkg.go.dev/github.com/nsgo-dev/game"><img alt="Go Reference" src="https://pkg.go.dev/badge/github.com/nsgo-dev/game.svg"></a>
  <a href="../../LICENSE"><img alt="License" src="https://img.shields.io/badge/license-Apache--2.0-blue"></a>
</p>

<p align="center">
  <a href="https://nsgo.games">Site</a> ·
  <a href="https://nsgo.games/docs/">Documentação</a> ·
  <a href="https://nsgo.games/zh/docs/">中文文档</a> ·
  <a href="https://nsgo.games/playground/">Playground</a> ·
  <a href="https://nsgo.games/showcase/">Vitrine</a> ·
  <a href="https://nsgo.games/docs/api/">Referência da API</a> ·
  <a href="https://nsgo.games/llms.txt">llms.txt</a>
</p>

---

O **NSGo Game** (`github.com/nsgo-dev/game`) traz tudo o que você precisa para criar e publicar jogos 2D e 3D completos em apps [NSGo](https://github.com/nsgo-dev/nsgo), usando Go puro e nenhuma linha de C escrita à mão.

O jogo desenha em uma única view do NSGo (`Canvas`, buffer de pixels, shader ou view de GPU), enquanto o HUD, as telas de pausa, os diálogos e as configurações continuam sendo views nativas comuns do NSGo, com tipografia, métodos de entrada e acessibilidade nativos. Cada pacote é importado de forma independente e usa apenas a API pública do NSGo, então um app que não importa um pacote não linka nada dele.

## Destaques

- **Go puro, seis alvos de build**: publique uma única base de código Go para **macOS, iOS, Windows, Linux, Android e Web**, sem C escrito à mão nem `cgo` ([Plataformas suportadas](../../docs/en/platforms.md)).
- **Jogo desenhado, UI nativa**: renderize o mundo a 60 fps ou na taxa de atualização da tela em uma única view, mantendo placares, menus e diálogos como views nativas do NSGo.
- **2D e 3D sobre a mesma base**: o `gameloop.Loop` de passo fixo, as ações de entrada, o mixer de som, os assets, os saves e as transições de cena são compartilhados entre 2D e 3D; misture os dois à vontade no mesmo jogo.
- **3D além dos jogos**: descreva cenas 3D em arquivos de texto com primitivas, modelos glTF e sólidos CSG, reproduza-as em linhas do tempo de cutscenes navegáveis e renderize-as na GPU ou sem janela (headless); os mesmos pacotes movem ferramentas como o [Kiln](https://github.com/nsgo-dev/kiln-app) ([scenemodel](../../docs/en/scenemodel.md), [render3d](../../docs/en/render3d.md), [cutscene](../../docs/en/cutscene.md)).
- **Editor visual de cenas 2D e 3D**: rode `go tool game editor` para ter viewport ao vivo, hierarquia de cena, inspetor, gizmos de transformação, navegador de assets e uma API de plugins em Go ([Guia do editor](../../docs/en/editor.md)).
- **Tudo em YAML de texto puro**: cenas, prefabs, materiais, animações, tabelas de dados, padrões de projéteis, missões, mapas de entrada e configurações do projeto são YAML versionado e validado por schema, fácil de revisar no Git e de editar tanto por pessoas quanto por agentes de IA ([Formatos de arquivo](../../docs/en/formats.md)).
- **Feito para agentes de código com IA**: inclui `llms.txt` / `llms-full.txt`, JSON Schemas, inspeção de cenas em tempo de execução via [`game/mcp`](../../docs/en/mcp.md), diffs determinísticos com [`statedump`](../../docs/en/statedump.md) e uma [Agent Skill](../../docs/en/agent-skill.md) instalável.
- **141 pacotes modulares e 23 templates iniciais**: de sprites, tilemaps e física de corpos rígidos a renderização PBR de glTF, servidores dedicados e placares de líderes auto-hospedados; todo pacote é documentado e marcado como `stable` ou `experimental` ([Estabilidade da API](../../docs/en/stability.md)).

## Início rápido

Requer **Go 1.27+** e **NSGo `v0.4.0+`** (builds para iOS exigem macOS e Xcode).

```sh
# 1. Criar um novo projeto de jogo (adicione -template <name> para escolher entre 17 gêneros)
go run github.com/nsgo-dev/game/cmd/game@latest new mygame

# 2. Rodar nativamente com hot reload ao salvar
cd mygame
go tool nsgo dev

# 3. Rodar no navegador (WebAssembly)
go tool nsgo dev -target web
```

Você também pode baixar o **NSGo Game Editor** desktop standalone em [GitHub Releases](https://github.com/nsgo-dev/game/releases/latest) (macOS `.dmg`, Windows `-setup.exe`, Linux `.AppImage`/`.deb`/`.pkg.tar.gz`; requer **Go 1.27+** de [go.dev/dl](https://go.dev/dl/) para criar projetos, jogar e gerar exportações), iniciá-lo pelo Go ou instalar a skill para agentes de código:

```sh
# Instalar o NSGo Game Editor standalone (macOS / Linux)
curl -fsSL https://github.com/nsgo-dev/game/releases/latest/download/install.sh | sh

# Ou rodar o editor de cenas diretamente pelo Go
go run github.com/nsgo-dev/game/cmd/game@latest editor

# Instalar a Agent Skill para agentes de código
bunx skills add nsgo-dev/game
```

Veja [Primeiros passos](../../docs/en/getting-started.md) ([中文](../../docs/zh/getting-started.md)) para o passo a passo completo, ou siga o [Tutorial: Star Catcher](../../docs/en/tutorial.md) ([中文](../../docs/zh/tutorial.md)) de 9 capítulos, que vai de um projeto vazio até um jogo publicado.

## Visão geral dos pacotes

Importe de `github.com/nsgo-dev/game` só o que você precisa. Navegue pelo catálogo interativo completo dos 141 pacotes em [nsgo.games/packages](https://nsgo.games/packages/) ou consulte [Estabilidade da API](../../docs/en/stability.md) ([中文](../../docs/zh/stability.md)).

| Área | Pacotes principais |
| --- | --- |
| **Núcleo 2D** | `gameloop` ([Loop](../../docs/en/loop.md)), `sprite`, `tilemap`, `tilemap/tileshape`, `scene`, `sceneformat`, `screen`, `input`, `sound`, `text`, `assets`, `resource`, `save`, `math2d`, `random`, `mempool`, `spatial`, `loaderr` ([Erros](../../docs/en/errors.md)) |
| **Física e navegação** | `physics` ([Corpos rígidos 2D](../../docs/en/physics2d-rigid.md)), `physics3d`, `ai`, `ai/cover3d`, `ai/perception3d`, `pathfind`, `pathfind/navbake`, `pathfind3d`, `pathfind3d/navbake3d`, `vehicle3d` |
| **3D e renderização** | `math3d`, `scene3d`, `render3d`, `gltf`, `ktx2`, `scenemodel`, `anim3d`, `world3d`, `voxel` ([Guia do Blender](../../docs/en/3d-models-blender.md)) |
| **Animação e efeitos visuais** | `tween`, `motion`, `animclip`, `skeletal`, `particles`, `pixelfx`, `lights2d`, `postfx`, `cutscene`, `quality`, `sessionstats` |
| **Gameplay e kits por gênero** | `flow`, `dialogue`, `entities`, `platformer`, `rooms`, `worldmap`, `fog`, `procgen`, `stats`, `tags`, `inventory`, `ability`, `cues`, `quest`, `loot`, `rpgdata`, `battle`, `spawn`, `cards`, `bullets`, `fighting`, `framedata`, `rts`, `rhythm`, `idle`, `vn`, `undo`, `cards/deck`, `farming`, `gametime`, `hostbridge`, `match3`, `mergegame`, `placement`, `progression` |
| **UI, localização e acessibilidade** | `gameui`, `l10n`, `a11y` |
| **Multiplayer e serviços online** | `online/netplay`, `online/gameserver`, `online/accounts`, `online/cloudsave`, `online/leaderboard`, `online/leaderboard/selfhost`, `online/achievements`, `online/presence`, `online/steam`, `online/steamworks`, `online/eos`, `online/liveops`, `online/admin`, `online/audit`, `online/servicehealth`, `online/backend`, `online/wsclient`, `online/economy`, `online/records`, `online/social`, `online/realtime`, `online/lan`, `online/portmap`, `online/antiaddiction`, `modding`, `gameplugin` |
| **Editor, ferramentas e testes** | `editor`, `project`, `tooling/refs`, `tooling/gamedebug`, `mcp`, `replay`, `statedump`, `tooling/playtest`, `gametest`, `softraster`, `placeholder`, `datatable`, `jsonschema`, `importsettings`, `tooling/library` |

## Templates iniciais

Gere um jogo funcional e testado em qualquer um dos 17 gêneros com `go run github.com/nsgo-dev/game/cmd/game@latest new -template <name> mygame` (ou `nsgo init -template github.com/nsgo-dev/game/template/<name>`). Rode `go run github.com/nsgo-dev/game/cmd/game@latest new -list` ou leia [Templates](../../docs/en/templates.md) ([中文](../../docs/zh/templates.md)) para mais detalhes.

| Templates 2D | Descrição | Templates 3D e especializados | Descrição |
| --- | --- | --- | --- |
| `starter` | Base 2D mínima de tocar para pontuar (padrão) | `action3d` | Aventura de ação 3D em terceira pessoa com câmera orbital e animações mescladas |
| `platformer2d` | Plataforma de rolagem lateral com coyote time, buffer de pulo e salas | `fps3d` | Shooter 3D em primeira pessoa em arena com armas hitscan/de projétil e ondas de IA |
| `rpg2d` | RPG com visão de cima, diálogos ramificados, inventário, missões e saves | `racing3d` | Corrida em circuito 3D com carros por raycast, rivais, checkpoints e fantasma da melhor volta |
| `roguelike2d` | Roguelike por turnos de 5 andares com seed, cavernas BSP e tabelas de loot | `fighting2d` | Jogo de luta 2D 1 contra 1 com comandos de movimento, combos, frame data e oponente controlado pela CPU |
| `towerdefense2d` | Torres com upgrades, ondas de inimigos em YAML, economia e vidas | `cards2d` | Jogo de cartas single-player com arrastar e soltar, deck em YAML e distribuição de cartas |
| `rts2d` | Escaramuça de estratégia em tempo real com névoa de guerra, flow fields e grupos de controle | `puzzle2d` | Quebra-cabeça deslizante em grade com fases em YAML, desfazer/refazer e avaliação por estrelas |
| `shmup2d` | Shooter vertical com padrões de projéteis em YAML, ondas e chefe de 3 fases | `rhythm` | Jogo de ritmo de 4 pistas com beatmaps, relógio de áudio e calibração de latência |
| `idle` | Geradores, upgrades, números grandes, progresso offline e prestígio | `visualnovel` | Visual novel ramificada com Yarn Spinner, histórico, saves e EN/中文 |
| `coop2d` | Regras autoritativas de sala cooperativa: códigos de sala, links de convite, reconexão, reviver e respawn (ainda sem camada de transporte) | | |
| `versus2d` | Duelo online 1 contra 1 com netcode de rollback, códigos de sala e links de convite por um relay servido pelo próprio jogo, revanches e versus local | | |

## Exemplos jogáveis

Experimente os exemplos direto no navegador pelo [Playground](https://nsgo.games/playground/) ou rode-os localmente com `go tool nsgo dev ./examples/<name>`.

| Exemplo | Gênero / foco | Código-fonte |
| --- | --- | --- |
| **Cave Run** | Plataforma 2D de rolagem lateral com HUD e menus nativos | [`examples/caverun`](../../examples/caverun/) |
| **Crypt Quest** | Aventura em masmorra de tiles com visão de cima, nos seis alvos | [`examples/cryptquest`](../../examples/cryptquest/) |
| **Starburst** | Shooter de arena twin-stick com partículas, física e entrada | [`examples/starburst`](../../examples/starburst/) |
| **Fountain** | Teste de estresse de partículas mantendo 5.000 partículas ativas | [`examples/fountain`](../../examples/fountain/) |
| **Slide Gem** | Match-3 deslizante 6×6 pensado para toque, sem nenhum asset externo | [`examples/slidegem`](../../examples/slidegem/) |
| **Lantern 3D** | Troca de cena 2D ↔ 3D com diorama em glTF, iluminação PBR e entrada/áudio compartilhados | [`examples/lantern3d`](../../examples/lantern3d/) |
| **Field Medic** | Jogo pequeno que vem com seu próprio editor de cenas e plugin de editor | [`examples/fieldmedic`](../../examples/fieldmedic/) |
| **Star Catcher** | Jogo completo do tutorial passo a passo de 9 capítulos | [`examples/tutorial`](../../examples/tutorial/) |
| **Observatory** | Cena de visual novel com dois personagens, escolhas, histórico, avanço automático e pular | [`examples/observatory`](../../examples/observatory/) |
| **Dedicated Server** | Partida de passo fixo em um processo Go comum, sem app NSGo nem cgo (`go build`, não `nsgo dev`) | [`examples/dedicatedserver`](../../examples/dedicatedserver/) |

## Documentação

| Tópico | English | 简体中文 |
| --- | --- | --- |
| Visão geral e arquitetura | [Overview](../../docs/en/index.md) | [概览](../../docs/zh/index.md) |
| Instalação e primeiro jogo | [Getting Started](../../docs/en/getting-started.md) | [快速开始](../../docs/zh/getting-started.md) |
| Passo a passo em 9 capítulos | [Tutorial: Star Catcher](../../docs/en/tutorial.md) | [教程：Star Catcher](../../docs/zh/tutorial.md) |
| Editor visual de cenas | [Scene Editor](../../docs/en/editor.md) | [场景编辑器](../../docs/zh/editor.md) |
| Formatos YAML de texto puro e schemas | [File Formats](../../docs/en/formats.md) · [Schemas](../../docs/en/schemas.md) | [文件格式](../../docs/zh/formats.md) · [Schema](../../docs/zh/schemas.md) |
| Templates iniciais e CLI | [Templates](../../docs/en/templates.md) · [CLI](../../docs/en/cli.md) | [模板](../../docs/zh/templates.md) · [命令行](../../docs/zh/cli.md) |
| 3D e pipeline do Blender | [3D Models from Blender](../../docs/en/3d-models-blender.md) | [从 Blender 导入 3D 模型](../../docs/zh/3d-models-blender.md) |
| Agentes de IA e MCP | [MCP](../../docs/en/mcp.md) · [Agent Skill](../../docs/en/agent-skill.md) | [MCP](../../docs/zh/mcp.md) · [智能体技能](../../docs/zh/agent-skill.md) |
| Migrando de outro motor | [Godot](../../docs/en/from-godot.md) · [Unity](../../docs/en/from-unity.md) · [Unreal Engine](../../docs/en/from-unreal.md) · [Ebitengine](../../docs/en/from-ebitengine.md) · [GameMaker](../../docs/en/from-gamemaker.md) · [Construct](../../docs/en/from-construct.md) · [RPG Maker](../../docs/en/from-rpgmaker.md) | [Godot](../../docs/zh/from-godot.md) · [Unity](../../docs/zh/from-unity.md) · [Unreal Engine](../../docs/zh/from-unreal.md) · [Ebitengine](../../docs/zh/from-ebitengine.md) · [GameMaker](../../docs/zh/from-gamemaker.md) · [Construct](../../docs/zh/from-construct.md) · [RPG Maker](../../docs/zh/from-rpgmaker.md) |
| Estabilidade da API, plataformas e publicação | [API Stability](../../docs/en/stability.md) · [Platform Support](../../docs/en/platforms.md) · [Building & Shipping](../../docs/en/shipping.md) · [Shipping on Steam](../../docs/en/steam.md) | [API 稳定性](../../docs/zh/stability.md) · [平台支持](../../docs/zh/platforms.md) · [构建与发布](../../docs/zh/shipping.md) · [发布到 Steam](../../docs/zh/steam.md) |

## Estrutura do repositório

```text
game/
├─ go.mod / go.work     módulo Go github.com/nsgo-dev/game (sem arquivos Go na raiz; bibliotecas em pkg/)
├─ cmd/                 binários entregues aos usuários (game, nsgo-game, editor e os daemons de serviço)
├─ internal/            utilitários compartilhados entre subárvores, a implementação da CLI, bibliotecas internas do repositório, verificações de todo o repositório e a fixture de CI sizeprobe
├─ pkg/                 pacotes de biblioteca (github.com/nsgo-dev/game/pkg/<name>)
│  ├─ online/           serviços online e netplay
│  ├─ tooling/          ferramentas de build e de desenvolvimento que um build de release não linka
│  └─ editor/           o editor de cenas (theme/, keychain/, editorcmd/, editormcp/, internal/<feature>/)
├─ template/            23 templates iniciais em módulos Go para game new / nsgo init
├─ examples/            jogos de exemplo jogáveis, o servidor dedicado, exemplos de visual novel e o tutorial de 9 capítulos
├─ library/             índice da biblioteca compartilhada de assets, plugins e templates
├─ skills/              pacote de Agent Skills (bunx skills add nsgo-dev/game)
├─ docs/                documentação bilíngue do site (en/ e zh/)
├─ docs/design/editor/       artboards de design do editor que o pkg/editor implementa
├─ apps/website/             site oficial em https://nsgo.games (TanStack Start + React)
├─ tools/benchmarks/          baseline de benchmarks e orçamentos de tamanho dos pacotes
├─ tools/               módulo de ferramentas para contribuidores (changelog, agenteval, gameschema, gameapi, pixelfxref)
└─ .github/changelog.d/         fragmentos do changelog de cada release
```

## Alvos e compatibilidade

| `game` | Go | NSGo | Alvos de build |
| --- | --- | --- | --- |
| `v0.5.1` | `1.27+` | `v0.4.0+` | macOS, iOS, Windows, Linux, Android, Web ([matriz de recursos](../../docs/en/platforms.md)) |

O suporte a recursos e a cobertura de testes na CI variam conforme o alvo; veja [Plataformas suportadas](../../docs/en/platforms.md) ([中文](../../docs/zh/platforms.md)) para a matriz por recurso, os alvos experimentais (HarmonyOS, tvOS, watchOS e miniprogramas) e os links para as lacunas pendentes no upstream. Consoles (Nintendo Switch, PlayStation e Xbox) estão fora do escopo: seus SDKs estão sob NDA e exigem toolchains de C, enquanto o NSGo e este repositório são Go puro, sem C escrito à mão. Veja [Build e publicação](../../docs/en/shipping.md) para assinatura, notarização, empacotamento para lojas e `nsgo check` entre alvos.

## Contribuição e licença

Contribuições são bem-vindas; veja [CONTRIBUTING.md](../CONTRIBUTING.md) para os comandos de teste locais, verificações entre alvos, convenções de código e diretrizes para pull requests.

Licenciado sob a [Licença Apache-2.0](../../LICENSE).
