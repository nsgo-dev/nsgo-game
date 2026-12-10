<h1 align="center">
  <img src="../../.github/banner.webp" alt="NSGo Game: oyunlarınızı Go ile yazın, tek kod tabanını altı derleme hedefine yayınlayın" width="100%">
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
  <a href="README.ru.md">Русский</a> |
  <a href="README.it.md">Italiano</a> |
  <a href="README.vi.md">Tiếng Việt</a> |
  <a href="README.id.md">Bahasa Indonesia</a> |
  <strong>Türkçe</strong>
</p>

<p align="center">
  <strong><a href="https://nsgo.dev">NSGo</a> için saf Go ile yazılmış bir 2D ve 3D oyun motoru ve gerçek zamanlı 3D araç takımı: macOS, iOS, Windows, Linux, Android ve Web için tek kod tabanı.</strong>
</p>

<p align="center">
  <a href="https://github.com/nsgo-dev/game/releases/latest"><img alt="Release" src="https://img.shields.io/github/v/release/nsgo-dev/game"></a>
  <a href="https://pkg.go.dev/github.com/nsgo-dev/game"><img alt="Go Reference" src="https://pkg.go.dev/badge/github.com/nsgo-dev/game.svg"></a>
  <a href="../../LICENSE"><img alt="License" src="https://img.shields.io/badge/license-Apache--2.0-blue"></a>
</p>

<p align="center">
  <a href="https://nsgo.games">Web sitesi</a> ·
  <a href="https://nsgo.games/docs/">Belgeler</a> ·
  <a href="https://nsgo.games/zh/docs/">中文文档</a> ·
  <a href="https://nsgo.games/playground/">Playground</a> ·
  <a href="https://nsgo.games/showcase/">Vitrin</a> ·
  <a href="https://nsgo.games/docs/api/">API Başvurusu</a> ·
  <a href="https://nsgo.games/llms.txt">llms.txt</a>
</p>

---

**NSGo Game** (`github.com/nsgo-dev/game`), [NSGo](https://github.com/nsgo-dev/nsgo) uygulamalarında eksiksiz 2D ve 3D oyunlar geliştirip yayınlamak için gereken her şeyi sağlar; tamamen Go ile, elle yazılmış tek satır C olmadan.

Oyununuz tek bir NSGo görünümüne (`Canvas`, piksel arabelleği, shader veya GPU görünümü) çizilirken HUD, duraklatma ekranları, diyaloglar ve ayarlar yerel tipografi, giriş yöntemleri ve erişilebilirlikle sıradan yerel NSGo görünümleri olarak kalır. Her paket bağımsız olarak içe aktarılır ve yalnızca NSGo'nun genel API'sini kullanır; bu nedenle bir paketi içe aktarmayan uygulamaya o paketten hiçbir şey bağlanmaz.

## Öne Çıkanlar

- **Saf Go, altı derleme hedefi**: Tek bir Go kod tabanını **macOS, iOS, Windows, Linux, Android ve Web** için yayınlayın; elle yazılmış C veya `cgo` yok ([Platform Desteği](../../docs/en/platforms.md)).
- **Çizilen oyun, yerel arayüz**: Oyun dünyanızı tek bir görünümde 60 fps'de veya ekranın yenileme hızında işlerken skorlar, menüler ve diyaloglar yerel NSGo görünümleri olarak kalır.
- **2D ve 3D ortak bir temelde**: Sabit adımlı `gameloop.Loop`, giriş eylemleri, ses mikseri, varlıklar, kayıtlar ve sahne geçişleri 2D ile 3D arasında ortaktır; ikisini tek bir oyunda serbestçe birleştirebilirsiniz.
- **Oyunların ötesinde 3D**: 3D sahneleri temel şekiller, glTF modelleri ve CSG katılarıyla metin dosyalarında tanımlayın, ileri geri sarılabilen ara sahne zaman çizelgelerinde oynatın ve GPU'da ya da pencere olmadan headless olarak render edin; [Kiln](https://github.com/nsgo-dev/kiln-app) gibi araçlar da aynı paketlerle çalışır ([scenemodel](../../docs/en/scenemodel.md), [render3d](../../docs/en/render3d.md), [cutscene](../../docs/en/cutscene.md)).
- **Görsel 2D ve 3D sahne düzenleyicisi**: `go tool game editor` canlı görüntü alanı, sahne hiyerarşisi, denetçi, dönüşüm gizmoları, varlık tarayıcısı ve Go eklenti API'si sunan düzenleyiciyi açar ([Düzenleyici Kılavuzu](../../docs/en/editor.md)).
- **Her şey düz metin YAML**: Sahneler, prefab'lar, malzemeler, animasyonlar, veri tabloları, mermi desenleri, görevler, giriş eşlemeleri ve proje ayarları sürümlü, şemayla doğrulanan YAML dosyalarıdır; Git'te incelemesi kolay, hem insanların hem de yapay zekâ ajanlarının düzenlemesi rahattır ([Dosya Biçimleri](../../docs/en/formats.md)).
- **Yapay zekâ kodlama ajanları için tasarlandı**: `llms.txt` / `llms-full.txt`, JSON Şemaları, [`game/mcp`](../../docs/en/mcp.md) üzerinden çalışma zamanında sahne incelemesi, deterministik [`statedump`](../../docs/en/statedump.md) farkları ve kurulabilir bir [Agent Skill](../../docs/en/agent-skill.md) ile gelir.
- **141 modüler paket ve 23 başlangıç şablonu**: Sprite'lar, karo haritaları ve katı cisim fiziğinden glTF PBR işlemeye, özel sunuculara ve kendi sunucunuzda barındırılan liderlik tablolarına kadar; her paket belgelenmiş ve `stable` ya da `experimental` olarak işaretlenmiştir ([API Kararlılığı](../../docs/en/stability.md)).

## Hızlı Başlangıç

**Go 1.27+** ve **NSGo `v0.4.0+`** gerekir (iOS derlemeleri için macOS ve Xcode gerekir).

```sh
# 1. Yeni bir oyun projesi oluşturun (17 türden birini seçmek için -template <name> ekleyin)
go run github.com/nsgo-dev/game/cmd/game@latest new mygame

# 2. Kaydettiğinizde sıcak yeniden yüklemeyle yerel olarak çalıştırın
cd mygame
go tool nsgo dev

# 3. Tarayıcıda çalıştırın (WebAssembly)
go tool nsgo dev -target web
```

Ya da bağımsız masaüstü uygulaması **NSGo Game Editor**'ü [GitHub Releases](https://github.com/nsgo-dev/game/releases/latest) sayfasından indirin (macOS `.dmg`, Windows `-setup.exe`, Linux `.AppImage`/`.deb`/`.pkg.tar.gz`; proje oluşturmak, oyun çalıştırmak ve dışa aktarım derlemek için [go.dev/dl](https://go.dev/dl/) adresinden **Go 1.27+** gerekir), Go üzerinden başlatın veya kodlama ajanı becerisini kurun:

```sh
# Bağımsız NSGo Game Editor'ü kurun (macOS / Linux)
curl -fsSL https://github.com/nsgo-dev/game/releases/latest/download/install.sh | sh

# Ya da sahne düzenleyicisini doğrudan Go ile çalıştırın
go run github.com/nsgo-dev/game/cmd/game@latest editor

# Kodlama ajanları için Agent Skill'i kurun
bunx skills add nsgo-dev/game
```

Adım adım anlatımın tamamı için [Başlarken](../../docs/en/getting-started.md) ([中文](../../docs/zh/getting-started.md)) sayfasına bakın ya da boş bir projeden yayınlanmış bir oyuna uzanan 9 bölümlük [Eğitim: Star Catcher](../../docs/en/tutorial.md) ([中文](../../docs/zh/tutorial.md)) içeriğini izleyin.

## Paketlere Genel Bakış

`github.com/nsgo-dev/game` içinden yalnızca ihtiyacınız olanı içe aktarın. 141 paketin tamamını içeren etkileşimli kataloğa [nsgo.games/packages](https://nsgo.games/packages/) adresinden göz atın veya [API Kararlılığı](../../docs/en/stability.md) ([中文](../../docs/zh/stability.md)) sayfasına bakın.

| Alan | Temel Paketler |
| --- | --- |
| **2D Çekirdek** | `gameloop` ([Loop](../../docs/en/loop.md)), `sprite`, `tilemap`, `tilemap/tileshape`, `scene`, `sceneformat`, `screen`, `input`, `sound`, `text`, `assets`, `resource`, `save`, `math2d`, `random`, `mempool`, `spatial`, `loaderr` ([Hatalar](../../docs/en/errors.md)) |
| **Fizik ve Navigasyon** | `physics` ([2D Katı Cisim](../../docs/en/physics2d-rigid.md)), `physics3d`, `ai`, `ai/cover3d`, `ai/perception3d`, `pathfind`, `pathfind/navbake`, `pathfind3d`, `pathfind3d/navbake3d`, `vehicle3d` |
| **3D ve İşleme** | `math3d`, `scene3d`, `render3d`, `gltf`, `ktx2`, `scenemodel`, `anim3d`, `world3d`, `voxel` ([Blender Kılavuzu](../../docs/en/3d-models-blender.md)) |
| **Animasyon ve Görsel Efektler** | `tween`, `motion`, `animclip`, `skeletal`, `particles`, `pixelfx`, `lights2d`, `postfx`, `cutscene`, `quality`, `sessionstats` |
| **Oynanış ve Tür Kitleri** | `flow`, `dialogue`, `entities`, `platformer`, `rooms`, `worldmap`, `fog`, `procgen`, `stats`, `tags`, `inventory`, `ability`, `cues`, `quest`, `loot`, `rpgdata`, `battle`, `spawn`, `cards`, `bullets`, `fighting`, `framedata`, `rts`, `rhythm`, `idle`, `vn`, `undo`, `cards/deck`, `farming`, `gametime`, `hostbridge`, `match3`, `mergegame`, `placement`, `progression` |
| **Arayüz, Yerelleştirme ve Erişilebilirlik** | `gameui`, `l10n`, `a11y` |
| **Çok Oyunculu ve Çevrim İçi** | `online/netplay`, `online/gameserver`, `online/accounts`, `online/cloudsave`, `online/leaderboard`, `online/leaderboard/selfhost`, `online/achievements`, `online/presence`, `online/steam`, `online/steamworks`, `online/eos`, `online/liveops`, `online/admin`, `online/audit`, `online/servicehealth`, `online/backend`, `online/wsclient`, `online/economy`, `online/records`, `online/social`, `online/realtime`, `online/lan`, `online/portmap`, `online/antiaddiction`, `modding`, `gameplugin` |
| **Düzenleyici, Araçlar ve Test** | `editor`, `project`, `tooling/refs`, `tooling/gamedebug`, `mcp`, `replay`, `statedump`, `tooling/playtest`, `gametest`, `softraster`, `placeholder`, `datatable`, `jsonschema`, `importsettings`, `tooling/library` |

## Başlangıç Şablonları

`go run github.com/nsgo-dev/game/cmd/game@latest new -template <name> mygame` (veya `nsgo init -template github.com/nsgo-dev/game/template/<name>`) ile 17 türden birinde çalışan ve test edilmiş bir oyun iskeleti oluşturun. Ayrıntılar için `go run github.com/nsgo-dev/game/cmd/game@latest new -list` komutunu çalıştırın veya [Şablonlar](../../docs/en/templates.md) ([中文](../../docs/zh/templates.md)) sayfasını okuyun.

| 2D Şablonlar | Açıklama | 3D ve Özel Şablonlar | Açıklama |
| --- | --- | --- | --- |
| `starter` | Dokunarak puan toplanan minimal 2D başlangıç şablonu (varsayılan) | `action3d` | Yörünge kamerası ve harmanlanmış animasyonlara sahip üçüncü şahıs 3D aksiyon macerası |
| `platformer2d` | Coyote time, zıplama arabelleği ve odalara sahip yan kaydırmalı platform oyunu | `fps3d` | Hitscan/mermili silahlar ve yapay zekâ dalgalarıyla birinci şahıs 3D nişancı arenası |
| `rpg2d` | Dallanan diyaloglar, envanter, görevler ve kayıtlarla yukarıdan bakışlı RPG | `racing3d` | Rakipler, kontrol noktaları ve en iyi tur hayaletiyle raycast araçlı 3D pist yarışı |
| `roguelike2d` | Tohumlu, 5 katlı, BSP mağaraları ve ganimet tablolarına sahip sıra tabanlı roguelike | `fighting2d` | Hareket girdileri, kombolar, kare verisi ve CPU rakibiyle bire bir 2D dövüş oyunu |
| `towerdefense2d` | Yükseltilebilir kuleler, YAML ile tanımlı düşman dalgaları, ekonomi ve canlar | `cards2d` | YAML destesi ve dağıtımlarla sürükle-bırak tek oyunculu kart oyunu |
| `rts2d` | Savaş sisi, akış alanları ve kontrol gruplarıyla gerçek zamanlı strateji çatışması | `puzzle2d` | YAML seviyeleri, geri al/yinele ve yıldız puanlarıyla ızgara tabanlı kaydırmalı bulmaca |
| `shmup2d` | YAML mermi desenleri, dalgalar ve 3 aşamalı boss içeren dikey nişancı oyunu | `rhythm` | Ritim haritaları, ses saati ve gecikme kalibrasyonuyla 4 şeritli ritim oyunu |
| `idle` | Üreticiler, yükseltmeler, büyük sayılar, çevrim dışı ilerleme ve prestij | `visualnovel` | Geçmiş, kayıtlar ve EN/中文 desteğiyle Yarn Spinner tabanlı dallanan görsel roman |
| `coop2d` | Yetkili sunucu taraflı ortak oda kuralları: oda kodları, davet bağlantıları, yeniden katılma, canlandırma ve yeniden doğma (henüz aktarım katmanı yok) | | |
| `versus2d` | Rollback netcode ile çevrim içi bire bir düello: oyunun kendi sunduğu bir röle üzerinden oda kodları ve davet bağlantıları, rövanşlar ve yerel karşılaşma | | |

## Oynanabilir Örnekler

Örnekleri doğrudan tarayıcınızda [Playground](https://nsgo.games/playground/) üzerinde deneyin veya `go tool nsgo dev ./examples/<name>` ile yerel olarak çalıştırın.

| Örnek | Tür / Odak | Kaynak |
| --- | --- | --- |
| **Cave Run** | Yerel HUD ve menülere sahip yan kaydırmalı 2D platform oyunu | [`examples/caverun`](../../examples/caverun/) |
| **Crypt Quest** | Altı hedefin tamamında çalışan, yukarıdan bakışlı karo tabanlı zindan macerası | [`examples/cryptquest`](../../examples/cryptquest/) |
| **Starburst** | Parçacıklar, fizik ve girdi içeren twin-stick arena nişancı oyunu | [`examples/starburst`](../../examples/starburst/) |
| **Fountain** | 5.000 canlı parçacığı sürekli tutan parçacık stres testi | [`examples/fountain`](../../examples/fountain/) |
| **Slide Gem** | Dokunmatik öncelikli, hiçbir harici varlık kullanmayan 6×6 kaydırmalı match-3 | [`examples/slidegem`](../../examples/slidegem/) |
| **Lantern 3D** | glTF dioraması, PBR aydınlatma ve ortak girdi/ses ile 2D ↔ 3D sahne geçişi | [`examples/lantern3d`](../../examples/lantern3d/) |
| **Field Medic** | Kendi sahne düzenleyicisi ve düzenleyici eklentisiyle gelen küçük bir oyun | [`examples/fieldmedic`](../../examples/fieldmedic/) |
| **Star Catcher** | 9 bölümlük adım adım eğitimin eksiksiz oyunu | [`examples/tutorial`](../../examples/tutorial/) |
| **Observatory** | Seçimler, geçmiş, otomatik ilerleme ve atlama özellikli iki karakterli görsel roman sahnesi | [`examples/observatory`](../../examples/observatory/) |
| **Dedicated Server** | NSGo uygulaması veya cgo olmadan sade bir Go sürecinde sabit adımlı maç (`nsgo dev` değil, `go build`) | [`examples/dedicatedserver`](../../examples/dedicatedserver/) |

## Belgeler

| Konu | English | 简体中文 |
| --- | --- | --- |
| Genel Bakış ve Mimari | [Overview](../../docs/en/index.md) | [概览](../../docs/zh/index.md) |
| Kurulum ve İlk Oyun | [Getting Started](../../docs/en/getting-started.md) | [快速开始](../../docs/zh/getting-started.md) |
| 9 Bölümlük Adım Adım Anlatım | [Tutorial: Star Catcher](../../docs/en/tutorial.md) | [教程：Star Catcher](../../docs/zh/tutorial.md) |
| Görsel Sahne Düzenleyicisi | [Scene Editor](../../docs/en/editor.md) | [场景编辑器](../../docs/zh/editor.md) |
| Düz Metin YAML Biçimleri ve Şemalar | [File Formats](../../docs/en/formats.md) · [Schemas](../../docs/en/schemas.md) | [文件格式](../../docs/zh/formats.md) · [Schema](../../docs/zh/schemas.md) |
| Başlangıç Şablonları ve CLI | [Templates](../../docs/en/templates.md) · [CLI](../../docs/en/cli.md) | [模板](../../docs/zh/templates.md) · [命令行](../../docs/zh/cli.md) |
| 3D ve Blender İş Akışı | [3D Models from Blender](../../docs/en/3d-models-blender.md) | [从 Blender 导入 3D 模型](../../docs/zh/3d-models-blender.md) |
| Yapay Zekâ Ajanları ve MCP | [MCP](../../docs/en/mcp.md) · [Agent Skill](../../docs/en/agent-skill.md) | [MCP](../../docs/zh/mcp.md) · [智能体技能](../../docs/zh/agent-skill.md) |
| Başka Bir Motordan Geçiş | [Godot](../../docs/en/from-godot.md) · [Unity](../../docs/en/from-unity.md) · [Unreal Engine](../../docs/en/from-unreal.md) · [Ebitengine](../../docs/en/from-ebitengine.md) · [GameMaker](../../docs/en/from-gamemaker.md) · [Construct](../../docs/en/from-construct.md) · [RPG Maker](../../docs/en/from-rpgmaker.md) | [Godot](../../docs/zh/from-godot.md) · [Unity](../../docs/zh/from-unity.md) · [Unreal Engine](../../docs/zh/from-unreal.md) · [Ebitengine](../../docs/zh/from-ebitengine.md) · [GameMaker](../../docs/zh/from-gamemaker.md) · [Construct](../../docs/zh/from-construct.md) · [RPG Maker](../../docs/zh/from-rpgmaker.md) |
| API Kararlılığı, Platformlar ve Yayınlama | [API Stability](../../docs/en/stability.md) · [Platform Support](../../docs/en/platforms.md) · [Building & Shipping](../../docs/en/shipping.md) · [Shipping on Steam](../../docs/en/steam.md) | [API 稳定性](../../docs/zh/stability.md) · [平台支持](../../docs/zh/platforms.md) · [构建与发布](../../docs/zh/shipping.md) · [发布到 Steam](../../docs/zh/steam.md) |

## Depo Yapısı

```text
game/
├─ go.mod / go.work     Go modülü github.com/nsgo-dev/game (kök dizinde Go dosyası yok; kütüphane paketleri pkg/ altında)
├─ cmd/                 kullanıcılara dağıtılan ikili dosyalar (game, nsgo-game, editor ve servis daemon'ları)
├─ internal/            alt ağaçlar arasında paylaşılan yardımcılar, CLI uygulaması, yalnızca depoya özel kütüphaneler, depo genelindeki denetimler ve sizeprobe CI fikstürü
├─ pkg/                 kütüphane paketleri (github.com/nsgo-dev/game/pkg/<name>)
│  ├─ online/           çevrim içi servisler ve netplay
│  ├─ tooling/          sürüm derlemesine bağlanmayan derleme ve geliştirme araçları
│  └─ editor/           sahne düzenleyicisi (theme/, keychain/, editorcmd/, editormcp/, internal/<feature>/)
├─ template/            game new / nsgo init için Go modülü olarak 23 başlangıç şablonu
├─ examples/            oynanabilir örnek oyunlar, özel sunucu ve görsel roman örnekleri ile 9 bölümlük eğitim
├─ library/             paylaşılan varlık, eklenti ve şablon kütüphanesi dizini
├─ skills/              Agent Skills paketi (bunx skills add nsgo-dev/game)
├─ docs/                iki dilli site belgeleri (en/ ve zh/)
├─ docs/design/editor/       pkg/editor'ün uyguladığı düzenleyici tasarım çizim tahtaları
├─ apps/website/             https://nsgo.games adresindeki resmi site (TanStack Start + React)
├─ tools/benchmarks/          kıyaslama referans değerleri ve paket boyutu bütçeleri
├─ tools/               katkıda bulunanlar için araç modülü (changelog, agenteval, gameschema, gameapi, pixelfxref)
└─ .github/changelog.d/         sürüm değişiklik günlüğü parçaları
```

## Hedefler ve Uyumluluk

| `game` | Go | NSGo | Derleme hedefleri |
| --- | --- | --- | --- |
| `v0.5.1` | `1.27+` | `v0.4.0+` | macOS, iOS, Windows, Linux, Android, Web ([özellik matrisi](../../docs/en/platforms.md)) |

Özellik desteği ve CI test kapsamı hedefe göre değişir; özellik bazında matris, deneysel hedefler (HarmonyOS, tvOS, watchOS ve mini programlar) ve upstream'deki eksiklerin bağlantıları için [Platform Desteği](../../docs/en/platforms.md) ([中文](../../docs/zh/platforms.md)) sayfasına bakın. Konsollar (Nintendo Switch, PlayStation ve Xbox) kapsam dışıdır: SDK'ları gizlilik sözleşmesine (NDA) tabidir ve C araç zincirleri gerektirir; NSGo ve bu depo ise elle yazılmış C içermeyen saf Go'dur. İmzalama, noter onayı, mağaza paketleme ve hedefler arası `nsgo check` için [Derleme ve Yayınlama](../../docs/en/shipping.md) sayfasına bakın.

## Katkı ve Lisans

Katkılarınızı bekliyoruz; yerel test komutları, hedefler arası denetimler, kodlama kuralları ve pull request yönergeleri için [CONTRIBUTING.md](../CONTRIBUTING.md) dosyasına bakın.

[Apache-2.0 Lisansı](../../LICENSE) ile lisanslanmıştır.
