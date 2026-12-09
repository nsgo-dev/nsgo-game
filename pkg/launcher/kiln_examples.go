package launcher

import (
	"bytes"
	"embed"
	"fmt"
	"image"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/scenemodel"
)

//go:embed assets/kiln/*.scene.yaml assets/kiln/*.cutscene.yaml assets/kiln/*.jpg assets/kiln/materials/*.material.yaml assets/kiln/models/*.glb assets/kiln/models/*/*
var kilnExamplesFS embed.FS

// KilnExample describes one built-in real `.scene.yaml` 3D example embedded for the Kiln modeling workspace.
type KilnExample struct {
	ID       string
	NameZH   string
	NameEN   string
	TagZH    string
	TagEN    string
	DescZH   string
	DescEN   string
	MetaZH   string
	MetaEN   string
	FileName string
}

// DefaultKilnExamples returns the curated built-in Kiln 3D example scenes.
func DefaultKilnExamples() []KilnExample {
	return []KilnExample{
		{
			ID:       "battle-helmet",
			NameZH:   "战损科幻头盔",
			NameEN:   "Battle-Damaged Helmet",
			TagZH:    "glTF 2.0 · 全套 PBR 贴图",
			TagEN:    "glTF 2.0 · Full PBR Maps",
			DescZH:   "工业级高模战损头盔，含法线、金属粗糙度、环境光遮蔽与自发光面罩贴图，搭配暗调三点布光转台。",
			DescEN:   "Production-grade scuffed sci-fi helmet with normal, metallic-roughness, AO, and emissive HUD visor maps on a studio turntable.",
			MetaZH:   "15,452 面 · 5 张 PBR 贴图",
			MetaEN:   "15,452 tris · 5 PBR maps",
			FileName: "battle-helmet.scene.yaml",
		},
		{
			ID:       "lantern-shrine",
			NameZH:   "灯笼神殿庭院",
			NameEN:   "Lantern Shrine",
			TagZH:    "glTF 2.0 · KTX2 · 场景",
			TagEN:    "glTF 2.0 · KTX2 · Diorama",
			DescZH:   "带 KTX2 贴图的 3D 神殿微缩庭院，含月光平行阴影、水晶核心暖光与灵火点光。",
			DescEN:   "Textured glTF 2.0 3D shrine courtyard with moonlight shadows, glowing crystal core, and spirit wisp point light.",
			MetaZH:   "glTF 场景 · 4 灯光 · KTX2",
			MetaEN:   "glTF diorama · 4 lights · KTX2",
			FileName: "lantern-shrine.scene.yaml",
		},
		{
			ID:       "boombox",
			NameZH:   "复古立体声录音机",
			NameEN:   "Retro Stereo Boombox",
			TagZH:    "glTF 2.0 · 金属旧化 PBR",
			TagEN:    "glTF 2.0 · Weathered Metal PBR",
			DescZH:   "80 年代复古双卡带手提音响，含精细扬声器网孔、金属旋钮与做旧磨损法线/粗糙度/自发光贴图。",
			DescEN:   "1980s scuffed boombox with sculpted speaker grilles, cassette deck, normal, metallic-roughness, and emissive LED maps.",
			MetaZH:   "6,036 面 · 4 张 PBR 贴图",
			MetaEN:   "6,036 tris · 4 PBR maps",
			FileName: "boombox.scene.yaml",
		},
		{
			ID:       "vintage-lantern",
			NameZH:   "维多利亚黄铜街灯",
			NameEN:   "Victorian Brass Lantern",
			TagZH:    "glTF 2.0 · 复古铁艺 PBR",
			TagEN:    "glTF 2.0 · Wrought Iron PBR",
			DescZH:   "锻铁雕花灯柱与铜制玻璃提灯，附全套法线、金属粗糙度与灯芯自发光贴图，呈现月夜暖光氛围。",
			DescEN:   "Ornate wrought-iron lamppost and brass glass lantern with normal, metallic-roughness, and warm emissive flame maps.",
			MetaZH:   "5,394 面 · 4 张 PBR 贴图",
			MetaEN:   "5,394 tris · 4 PBR maps",
			FileName: "vintage-lantern.scene.yaml",
		},
		{
			ID:       "antique-camera",
			NameZH:   "复古黄铜皮腔相机",
			NameEN:   "Antique Bellows Camera",
			TagZH:    "glTF 2.0 · 高精机械光学",
			TagEN:    "glTF 2.0 · Precision Optical PBR",
			DescZH:   "2 万面高精度古董皮腔相机与木质三脚架，融合红木机身、皮革风箱、黄铜齿轮与玻璃镜头 6 张 PBR 贴图。",
			DescEN:   "20k-triangle antique folding bellows camera on a wooden tripod with mahogany, leather, brass hardware, and 6 PBR maps.",
			MetaZH:   "20,066 面 · 6 张 PBR 贴图",
			MetaEN:   "20,066 tris · 6 PBR maps",
			FileName: "antique-camera.scene.yaml",
		},
		{
			ID:       "glam-sofa",
			NameZH:   "丝绒鎏金沙发",
			NameEN:   "Glam Velvet Sofa",
			TagZH:    "glTF 2.0 · 丝绒织物光泽",
			TagEN:    "glTF 2.0 · Velvet Sheen PBR",
			DescZH:   "经典家具写生资产，青绿色丝绒面料搭配法线与环境光遮蔽贴图，底部配有雕刻鎏金木腿与展厅三点布光。",
			DescEN:   "Luxury teal velvet sofa lookdev with fabric normal and AO maps, gilded carved legs, and warm showroom lighting.",
			MetaZH:   "4,196 面 · 7 材质 · 展厅布光",
			MetaEN:   "4,196 tris · 7 materials · showroom",
			FileName: "glam-sofa.scene.yaml",
		},
		{
			ID:       "sneaker-lookdev",
			NameZH:   "运动鞋材质写生",
			NameEN:   "Sneaker Material Lookdev",
			TagZH:    "glTF 2.0 · 2.2 万面多材质",
			TagEN:    "glTF 2.0 · 22k Multi-Material",
			DescZH:   "2.27 万面写实级产品渲染样本，集成针织网面、缝线皮革、橡胶防滑鞋底与金属鞋眼 5 张高精贴图。",
			DescEN:   "22.7k-triangle product lookdev sneaker showcasing knit mesh, stitched leather, sculpted rubber tread, and 5 PBR maps.",
			MetaZH:   "22,700 面 · 5 张 PBR 贴图",
			MetaEN:   "22,700 tris · 5 PBR maps",
			FileName: "sneaker-lookdev.scene.yaml",
		},
		{
			ID:       "milk-truck",
			NameZH:   "复古送奶卡车",
			NameEN:   "Vintage Milk Truck",
			TagZH:    "glTF 2.0 · 载具模型",
			TagEN:    "glTF 2.0 · Textured Vehicle",
			DescZH:   "经典 Cesium 复古送奶车 3D 载具资产，含独立车轮节点、彩绘车身贴图与日光柏油路展台。",
			DescEN:   "Classic textured 3D vintage delivery truck with separate wheel nodes on a sunlit studio tarmac turntable.",
			MetaZH:   "2,856 面 · 4 材质 · 独立轮组",
			MetaEN:   "2,856 tris · 4 materials · wheels",
			FileName: "milk-truck.scene.yaml",
		},
		{
			ID:       "barramundi-fish",
			NameZH:   "深海鲈鱼生物雕塑",
			NameEN:   "Barramundi Fish Sculpt",
			TagZH:    "glTF 2.0 · 有机生物贴图",
			TagEN:    "glTF 2.0 · Organic PBR Sculpt",
			DescZH:   "写实海洋鱼类生物雕塑，通过细密鳞片法线与金属粗糙度贴图呈现虹彩反光，搭配深海青色轮廓光。",
			DescEN:   "Realistic organic fish sculpt with fine scale normal and metallic-roughness maps under deep-sea caustic rim lighting.",
			MetaZH:   "3,864 面 · 3 张 PBR 贴图",
			MetaEN:   "3,864 tris · 3 PBR maps",
			FileName: "barramundi-fish.scene.yaml",
		},
	}
}

var (
	kilnImgOnce sync.Once
	kilnImgMap  map[string][]byte
)

func kilnExampleImage(id string) ([]byte, bool) {
	kilnImgOnce.Do(func() {
		examples := DefaultKilnExamples()
		kilnImgMap = make(map[string][]byte, len(examples))
		for _, ex := range examples {
			data, err := kilnExamplesFS.ReadFile("assets/kiln/" + ex.ID + ".jpg")
			if err == nil && len(data) > 0 {
				kilnImgMap[ex.ID] = data
			}
		}
	})
	data, ok := kilnImgMap[id]
	return data, ok
}

// kilnExamplesAssetFS returns a sub-FS rooted at assets/kiln so scene paths like `models/lantern_shrine.glb` and `materials/stone_warm.material.yaml` resolve directly.
func kilnExamplesAssetFS() fs.FS {
	sub, err := fs.Sub(kilnExamplesFS, "assets/kiln")
	if err != nil {
		return kilnExamplesFS
	}
	return sub
}

// renderKilnExampleImage renders an embedded example `.scene.yaml` via NSGo's real `scenemodel.RenderImage` so thumbnails are pixel-accurate renders of the exact 3D scene opened in the Kiln viewport.
func renderKilnExampleImage(id string, w, h int) (*image.RGBA, error) {
	var fileName string
	for _, ex := range DefaultKilnExamples() {
		if ex.ID == id {
			fileName = ex.FileName
			break
		}
	}
	if fileName == "" {
		return nil, fmt.Errorf("unknown kiln example %q", id)
	}
	sub := kilnExamplesAssetFS()
	raw, err := fs.ReadFile(sub, fileName)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", fileName, err)
	}
	doc, err := sceneformat.ParseWith(raw, sceneformat.ParseOptions{File: fileName})
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", fileName, err)
	}
	assets := scenemodel.NewAssets(sub)
	return scenemodel.RenderImage(doc, assets, scenemodel.RenderImageOptions{
		Width:   w,
		Height:  h,
		Shading: scenemodel.ShadingLit,
		MSAA:    4,
	})
}

var (
	kilnMaterializeMu   sync.Mutex
	kilnMaterializedDir = map[string]bool{}
	// kilnExamplesCacheBase replaces the user cache directory as the parent of the materialized examples when set; tests point it at a temporary directory.
	kilnExamplesCacheBase string
)

func kilnExamplesCacheDir() string {
	if kilnExamplesCacheBase != "" {
		return filepath.Join(kilnExamplesCacheBase, "nsgo-launcher", "kiln-examples")
	}
	baseDir, err := os.UserCacheDir()
	if err != nil || baseDir == "" {
		baseDir = os.TempDir()
	}
	return filepath.Join(baseDir, "nsgo-launcher", "kiln-examples")
}

func findKilnExample(id string) (KilnExample, bool) {
	for _, ex := range DefaultKilnExamples() {
		if ex.ID == id {
			return ex, true
		}
	}
	return KilnExample{}, false
}

// materializeKilnExample writes the embedded real `.scene.yaml` and all supporting `.material.yaml` and `.glb` assets into the user cache directory so Kiln GPU viewport, inspection, `kiln check`, lightmap baking, and glTF export all operate on genuine files on disk.
func materializeKilnExample(id string) (string, error) {
	target, ok := findKilnExample(id)
	if !ok {
		return "", fmt.Errorf("unknown kiln example %q", id)
	}
	dir := kilnExamplesCacheDir()
	dstScene := filepath.Join(dir, target.FileName)

	kilnMaterializeMu.Lock()
	alreadySynced := kilnMaterializedDir[dir]
	kilnMaterializeMu.Unlock()
	if alreadySynced {
		if _, err := os.Stat(dstScene); err == nil {
			return dstScene, nil
		}
	}

	kilnMaterializeMu.Lock()
	defer kilnMaterializeMu.Unlock()
	if kilnMaterializedDir[dir] {
		if _, err := os.Stat(dstScene); err == nil {
			return dstScene, nil
		}
	}

	sub := kilnExamplesAssetFS()

	// Sync all supporting materials, models, and the requested scene file once per process.
	err := fs.WalkDir(sub, ".", func(rel string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if rel == "." {
				return os.MkdirAll(dir, 0o755)
			}
			return os.MkdirAll(filepath.Join(dir, rel), 0o755)
		}
		// Skip top-level gallery preview JPEGs; keep model textures (e.g. models/helmet/*.jpg), .scene.yaml, .material.yaml, .gltf, .bin, and .glb files.
		if filepath.Dir(rel) == "." && filepath.Ext(rel) == ".jpg" {
			return nil
		}
		raw, rerr := fs.ReadFile(sub, rel)
		if rerr != nil {
			return rerr
		}
		dst := filepath.Join(dir, rel)
		if existing, eerr := os.ReadFile(dst); eerr != nil || !bytes.Equal(existing, raw) {
			if werr := os.WriteFile(dst, raw, 0o644); werr != nil {
				return werr
			}
		}
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("materialize kiln examples: %w", err)
	}
	kilnMaterializedDir[dir] = true
	return dstScene, nil
}
