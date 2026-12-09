package launcher

import (
	"bytes"
	"embed"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

//go:embed assets/kiln/*.scene.yaml assets/kiln/*.jpg
var kilnExamplesFS embed.FS

// KilnExample describes one built-in real `.scene.yaml` example embedded for the Kiln modeling workspace.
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
			ID:       "pelican",
			NameZH:   "骑车鹈鹕",
			NameEN:   "Pelican on Bicycle",
			TagZH:    "角色 · 骨骼 · 24 帧",
			TagEN:    "Character · Rig · 24f",
			DescZH:   "带骨骼层级、CSG 车架、8 套 PBR 材质与 24 帧骑行循环动画的经典角色场景。",
			DescEN:   "Rigged character on a CSG bicycle with 8 PBR materials and 24-frame cycling animation.",
			MetaZH:   "3 图层 · 11 对象 · 8 材质",
			MetaEN:   "3 layers · 11 objects · 8 materials",
			FileName: "pelican.scene.yaml",
		},
		{
			ID:       "lantern-shrine",
			NameZH:   "灯笼神殿庭院",
			NameEN:   "Lantern Shrine",
			TagZH:    "场景 · 光照 · 3D",
			TagEN:    "Scene · Lighting · 3D",
			DescZH:   "朱红鸟居、青苔石阶、双石灯笼与秋枫组成的 3D 庭院微缩场景，含太阳光与暖色点光。",
			DescEN:   "Stylized 3D shrine courtyard with vermilion torii, mossy steps, warm lanterns, and maple foliage.",
			MetaZH:   "3 图层 · 10 对象 · 6 材质",
			MetaEN:   "3 layers · 10 objects · 6 materials",
			FileName: "lantern-shrine.scene.yaml",
		},
		{
			ID:       "knight-keep",
			NameZH:   "骑士堡垒道具组",
			NameEN:   "Knight Keep Props",
			TagZH:    "道具 · 模块化 · PBR",
			TagEN:    "Props · Modular · PBR",
			DescZH:   "低多边形骑士角色、符文剑、石门拱、金钥匙底座与铁火盆组成的 3D 动作冒险资产包。",
			DescEN:   "Modular action-adventure 3D asset kit with knight armor, rune blade, carved arch, and temple key.",
			MetaZH:   "3 图层 · 9 对象 · 6 材质",
			MetaEN:   "3 layers · 9 objects · 6 materials",
			FileName: "knight-keep.scene.yaml",
		},
		{
			ID:       "mech-drone",
			NameZH:   "轨道巡逻无人机",
			NameEN:   "Orbital Patrol Drone",
			TagZH:    "硬表面 · 科幻 · PBR",
			TagEN:    "Hard-Surface · Sci-Fi",
			DescZH:   "白陶瓷装甲、钴蓝合金壳体、高金属度机械关节与离子推进器组成的科幻硬表面资产。",
			DescEN:   "Hard-surface sci-fi patrol drone with ceramic plates, cobalt alloy armor, chrome joints, and ion thrusters.",
			MetaZH:   "3 图层 · 8 对象 · 6 材质",
			MetaEN:   "3 layers · 8 objects · 6 materials",
			FileName: "mech-drone.scene.yaml",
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

// materializeKilnExample writes the embedded real `.scene.yaml` file for id into the user cache
// directory so Kiln inspection, `kiln check`, lightmap baking, and glTF export run on a real file on disk.
func materializeKilnExample(id string) (string, error) {
	var target *KilnExample
	for _, ex := range DefaultKilnExamples() {
		if ex.ID == id {
			cp := ex
			target = &cp
			break
		}
	}
	if target == nil {
		return "", fmt.Errorf("unknown kiln example %q", id)
	}
	raw, err := kilnExamplesFS.ReadFile("assets/kiln/" + target.FileName)
	if err != nil {
		return "", fmt.Errorf("read embedded kiln scene %s: %w", target.FileName, err)
	}
	baseDir, err := os.UserCacheDir()
	if err != nil || baseDir == "" {
		baseDir = os.TempDir()
	}
	dir := filepath.Join(baseDir, "nsgo-launcher", "kiln-examples")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create kiln examples dir: %w", err)
	}
	dst := filepath.Join(dir, target.FileName)
	if existing, rerr := os.ReadFile(dst); rerr != nil || !bytes.Equal(existing, raw) {
		if err := os.WriteFile(dst, raw, 0o644); err != nil {
			return "", fmt.Errorf("write kiln example scene: %w", err)
		}
	}
	return dst, nil
}
