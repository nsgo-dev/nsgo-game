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

//go:embed assets/kiln/*.scene.yaml assets/kiln/*.cutscene.yaml assets/kiln/*.jpg assets/kiln/materials/*.material.yaml assets/kiln/models/*.glb assets/kiln/models/helmet/*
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
			ID:       "mech-drone",
			NameZH:   "轨道巡逻无人机",
			NameEN:   "Orbital Patrol Drone",
			TagZH:    "硬表面 · 科幻 · 清漆 PBR",
			TagEN:    "Hard-Surface · Clearcoat PBR",
			DescZH:   "倒角白陶瓷机身、钴蓝合金护甲、布尔凹槽青色光学镜头与双离子推进器组成的科幻硬表面 3D 模型。",
			DescEN:   "Hard-surface sci-fi patrol drone with beveled ceramic hull, cobalt armor, recessed cyan optic, and ion thrusters.",
			MetaZH:   "3 图层 · 硬表面 CSG · 6 材质",
			MetaEN:   "3 layers · hard-surface CSG · 6 materials",
			FileName: "mech-drone.scene.yaml",
		},
		{
			ID:       "knight-keep",
			NameZH:   "骑士堡垒塔楼",
			NameEN:   "Knight Keep Tower",
			TagZH:    "CSG 布尔 · 建筑 · 阴影",
			TagEN:    "CSG Boolean · Architecture",
			DescZH:   "纯 YAML CSG 布尔建模的夜色堡垒塔楼，含倒角城垛、拱门镂空、双火盆暖光与金色神殿钥匙。",
			DescEN:   "CSG-carved stone keep tower with beveled battlements, arched doorway, twin braziers, banner, and golden key.",
			MetaZH:   "3 图层 · CSG 建模 · 8 材质",
			MetaEN:   "3 layers · CSG meshes · 8 materials",
			FileName: "knight-keep.scene.yaml",
		},
	}
}

var (
	kilnImgOnce sync.Once
	kilnImgMap  map[string][]byte
)

func kilnExampleImage(id string) ([]byte, bool) {
	kilnImgOnce.Do(func() {
		kilnImgMap = make(map[string][]byte, 4)
		for _, ex := range DefaultKilnExamples() {
			data, err := kilnExamplesFS.ReadFile("assets/kiln/" + ex.ID + ".jpg")
			if err == nil && len(data) > 0 {
				kilnImgMap[ex.ID] = data
			}
		}
	})
	data, ok := kilnImgMap[id]
	return data, ok
}

// kilnExamplesAssetFS returns a sub-FS rooted at assets/kiln so scene paths like
// `models/lantern_shrine.glb` and `materials/stone_warm.material.yaml` resolve directly.
func kilnExamplesAssetFS() fs.FS {
	sub, err := fs.Sub(kilnExamplesFS, "assets/kiln")
	if err != nil {
		return kilnExamplesFS
	}
	return sub
}

// renderKilnExampleImage renders an embedded example `.scene.yaml` via NSGo's real `scenemodel.RenderImage`
// so thumbnails are pixel-accurate renders of the exact 3D scene opened in the Kiln viewport.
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
)

func kilnExamplesCacheDir() string {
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

// materializeKilnExample writes the embedded real `.scene.yaml` and all supporting `.material.yaml`
// and `.glb` assets into the user cache directory so Kiln GPU viewport, inspection, `kiln check`,
// lightmap baking, and glTF export all operate on genuine files on disk.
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
		// Skip top-level gallery preview JPEGs; keep model textures (e.g. models/helmet/*.jpg),
		// .scene.yaml, .material.yaml, .gltf, .bin, and .glb files.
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
