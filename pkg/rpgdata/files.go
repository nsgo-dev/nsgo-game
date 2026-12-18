package rpgdata

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

// Standard filenames for one-file-per-category RPG databases loaded by LoadDir and LoadFS.
const (
	ClassesFileName = "classes.yaml"
	ActorsFileName  = "actors.yaml"
	SkillsFileName  = "skills.yaml"
	EnemiesFileName = "enemies.yaml"
	TroopsFileName  = "troops.yaml"
)

const (
	fixClassesFile = "write classes.yaml as version: 1 YAML with a classes list"
	fixActorsFile  = "write actors.yaml as version: 1 YAML with an actors list"
	fixSkillsFile  = "write skills.yaml as version: 1 YAML with a skills list"
	fixEnemiesFile = "write enemies.yaml as version: 1 YAML with an enemies list"
	fixTroopsFile  = "write troops.yaml as version: 1 YAML with a troops list"
)

// ClassesFile is the per-category YAML file holding classes (classes.yaml).
type ClassesFile struct {
	Version int     `yaml:"version"`
	Classes []Class `yaml:"classes,omitempty"`
}

// ActorsFile is the per-category YAML file holding actors (actors.yaml).
type ActorsFile struct {
	Version int     `yaml:"version"`
	Actors  []Actor `yaml:"actors,omitempty"`
}

// SkillsFile is the per-category YAML file holding skills (skills.yaml).
type SkillsFile struct {
	Version int     `yaml:"version"`
	Skills  []Skill `yaml:"skills,omitempty"`
}

// EnemiesFile is the per-category YAML file holding enemies (enemies.yaml).
type EnemiesFile struct {
	Version int     `yaml:"version"`
	Enemies []Enemy `yaml:"enemies,omitempty"`
}

// TroopsFile is the per-category YAML file holding troops (troops.yaml).
type TroopsFile struct {
	Version int     `yaml:"version"`
	Troops  []Troop `yaml:"troops,omitempty"`
}

// ParseClasses decodes and validates a standalone classes.yaml file. Cross-references to skills are checked when combined in a Database via LoadDir/LoadFS or Database.Validate.
func ParseClasses(data []byte) (*ClassesFile, error) {
	f, err := parseClasses(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixClassesFile)
	}
	return f, nil
}

func parseClasses(data []byte) (*ClassesFile, error) {
	var f ClassesFile
	if err := decodeStrictYAML(data, &f, "classes file", fixClassesFile); err != nil {
		return nil, err
	}
	if err := f.Validate(); err != nil {
		return nil, err
	}
	return &f, nil
}

// Validate checks the version and class-local rules of f.
func (f *ClassesFile) Validate() error {
	if f == nil {
		return loaderr.Errorf("", fixClassesFile, "rpgdata: nil classes file")
	}
	if f.Version != CurrentVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version to %d", CurrentVersion), "rpgdata: unsupported version %d (want %d)", f.Version, CurrentVersion)
	}
	_, err := validateClasses(f.Classes, nil)
	return err
}

// EncodeClasses validates f and encodes it deterministically as 2-space YAML.
func EncodeClasses(f *ClassesFile) ([]byte, error) {
	if err := f.Validate(); err != nil {
		return nil, err
	}
	return encodeYAML(f)
}

// ParseActors decodes and validates a standalone actors.yaml file. Cross-references to classes are checked when combined in a Database.
func ParseActors(data []byte) (*ActorsFile, error) {
	f, err := parseActors(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixActorsFile)
	}
	return f, nil
}

func parseActors(data []byte) (*ActorsFile, error) {
	var f ActorsFile
	if err := decodeStrictYAML(data, &f, "actors file", fixActorsFile); err != nil {
		return nil, err
	}
	if err := f.Validate(); err != nil {
		return nil, err
	}
	return &f, nil
}

// Validate checks the version and actor-local rules of f.
func (f *ActorsFile) Validate() error {
	if f == nil {
		return loaderr.Errorf("", fixActorsFile, "rpgdata: nil actors file")
	}
	if f.Version != CurrentVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version to %d", CurrentVersion), "rpgdata: unsupported version %d (want %d)", f.Version, CurrentVersion)
	}
	return validateActors(f.Actors, nil)
}

// EncodeActors validates f and encodes it deterministically as 2-space YAML.
func EncodeActors(f *ActorsFile) ([]byte, error) {
	if err := f.Validate(); err != nil {
		return nil, err
	}
	return encodeYAML(f)
}

// ParseSkills decodes and validates a standalone skills.yaml file.
func ParseSkills(data []byte) (*SkillsFile, error) {
	f, err := parseSkills(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixSkillsFile)
	}
	return f, nil
}

func parseSkills(data []byte) (*SkillsFile, error) {
	var f SkillsFile
	if err := decodeStrictYAML(data, &f, "skills file", fixSkillsFile); err != nil {
		return nil, err
	}
	if err := f.Validate(); err != nil {
		return nil, err
	}
	return &f, nil
}

// Validate checks the version and skill rules of f.
func (f *SkillsFile) Validate() error {
	if f == nil {
		return loaderr.Errorf("", fixSkillsFile, "rpgdata: nil skills file")
	}
	if f.Version != CurrentVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version to %d", CurrentVersion), "rpgdata: unsupported version %d (want %d)", f.Version, CurrentVersion)
	}
	_, err := validateSkills(f.Skills)
	return err
}

// EncodeSkills validates f and encodes it deterministically as 2-space YAML.
func EncodeSkills(f *SkillsFile) ([]byte, error) {
	if err := f.Validate(); err != nil {
		return nil, err
	}
	return encodeYAML(f)
}

// ParseEnemies decodes and validates a standalone enemies.yaml file. Cross-references to skills are checked when combined in a Database.
func ParseEnemies(data []byte) (*EnemiesFile, error) {
	f, err := parseEnemies(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixEnemiesFile)
	}
	return f, nil
}

func parseEnemies(data []byte) (*EnemiesFile, error) {
	var f EnemiesFile
	if err := decodeStrictYAML(data, &f, "enemies file", fixEnemiesFile); err != nil {
		return nil, err
	}
	if err := f.Validate(); err != nil {
		return nil, err
	}
	return &f, nil
}

// Validate checks the version and enemy-local rules of f.
func (f *EnemiesFile) Validate() error {
	if f == nil {
		return loaderr.Errorf("", fixEnemiesFile, "rpgdata: nil enemies file")
	}
	if f.Version != CurrentVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version to %d", CurrentVersion), "rpgdata: unsupported version %d (want %d)", f.Version, CurrentVersion)
	}
	_, err := validateEnemies(f.Enemies, nil)
	return err
}

// EncodeEnemies validates f and encodes it deterministically as 2-space YAML.
func EncodeEnemies(f *EnemiesFile) ([]byte, error) {
	if err := f.Validate(); err != nil {
		return nil, err
	}
	return encodeYAML(f)
}

// ParseTroops decodes and validates a standalone troops.yaml file. Cross-references to enemies are checked when combined in a Database.
func ParseTroops(data []byte) (*TroopsFile, error) {
	f, err := parseTroops(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixTroopsFile)
	}
	return f, nil
}

func parseTroops(data []byte) (*TroopsFile, error) {
	var f TroopsFile
	if err := decodeStrictYAML(data, &f, "troops file", fixTroopsFile); err != nil {
		return nil, err
	}
	if err := f.Validate(); err != nil {
		return nil, err
	}
	return &f, nil
}

// Validate checks the version and troop-local rules of f.
func (f *TroopsFile) Validate() error {
	if f == nil {
		return loaderr.Errorf("", fixTroopsFile, "rpgdata: nil troops file")
	}
	if f.Version != CurrentVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version to %d", CurrentVersion), "rpgdata: unsupported version %d (want %d)", f.Version, CurrentVersion)
	}
	return validateTroops(f.Troops, nil)
}

// EncodeTroops validates f and encodes it deterministically as 2-space YAML.
func EncodeTroops(f *TroopsFile) ([]byte, error) {
	if err := f.Validate(); err != nil {
		return nil, err
	}
	return encodeYAML(f)
}

type loadedSource struct {
	file string
	data []byte
}

// LoadDir reads per-category YAML files (classes.yaml, actors.yaml, skills.yaml, enemies.yaml, troops.yaml) from dir, merges them into a Database and validates all cross-references. Missing category files are treated as empty, but at least one category file must exist. Any error is returned as a *loaderr.Error pointing to the offending file, field path and line.
func LoadDir(dir string) (*Database, error) {
	return LoadDirWithRefs(dir, ExternalRefs{})
}

// LoadDirWithRefs behaves like LoadDir and also checks cross-references against refs (stats traits, inventory items/slots, loot tables), locating errors to the originating category file and line.
func LoadDirWithRefs(dir string, refs ExternalRefs) (*Database, error) {
	read := func(name string) (string, []byte, bool, error) {
		full := filepath.Join(dir, name)
		data, err := os.ReadFile(full)
		if errors.Is(err, os.ErrNotExist) {
			return full, nil, false, nil
		}
		if err != nil {
			return full, nil, false, err
		}
		return full, data, true, nil
	}
	return loadCategoryFiles(dir, read, refs)
}

// LoadFS reads per-category YAML files (classes.yaml, actors.yaml, skills.yaml, enemies.yaml, troops.yaml) from dir within fsys, merges them into a Database and validates all cross-references.
func LoadFS(fsys fs.FS, dir string) (*Database, error) {
	return LoadFSWithRefs(fsys, dir, ExternalRefs{})
}

// LoadFSWithRefs behaves like LoadFS and also checks cross-references against refs, locating errors to the originating category file and line.
func LoadFSWithRefs(fsys fs.FS, dir string, refs ExternalRefs) (*Database, error) {
	if fsys == nil {
		return nil, loaderr.Errorf("", fixDatabase, "rpgdata: nil filesystem")
	}
	read := func(name string) (string, []byte, bool, error) {
		full := name
		if dir != "" && dir != "." {
			full = path.Join(dir, name)
		}
		data, err := fs.ReadFile(fsys, full)
		if errors.Is(err, fs.ErrNotExist) {
			return full, nil, false, nil
		}
		if err != nil {
			return full, nil, false, err
		}
		return full, data, true, nil
	}
	return loadCategoryFiles(dir, read, refs)
}

func loadCategoryFiles(dir string, read func(name string) (string, []byte, bool, error), refs ExternalRefs) (*Database, error) {
	db := &Database{Version: CurrentVersion}
	sources := map[string]loadedSource{}
	found := 0

	if full, data, ok, err := read(SkillsFileName); err != nil {
		return nil, loaderr.Locate(err, full, nil, fixSkillsFile)
	} else if ok {
		found++
		sources["skills"] = loadedSource{file: full, data: data}
		sf, err := parseSkills(data)
		if err != nil {
			return nil, loaderr.Locate(err, full, data, fixSkillsFile)
		}
		db.Skills = sf.Skills
	}

	if full, data, ok, err := read(ClassesFileName); err != nil {
		return nil, loaderr.Locate(err, full, nil, fixClassesFile)
	} else if ok {
		found++
		sources["classes"] = loadedSource{file: full, data: data}
		cf, err := parseClasses(data)
		if err != nil {
			return nil, loaderr.Locate(err, full, data, fixClassesFile)
		}
		db.Classes = cf.Classes
	}

	if full, data, ok, err := read(ActorsFileName); err != nil {
		return nil, loaderr.Locate(err, full, nil, fixActorsFile)
	} else if ok {
		found++
		sources["actors"] = loadedSource{file: full, data: data}
		af, err := parseActors(data)
		if err != nil {
			return nil, loaderr.Locate(err, full, data, fixActorsFile)
		}
		db.Actors = af.Actors
	}

	if full, data, ok, err := read(EnemiesFileName); err != nil {
		return nil, loaderr.Locate(err, full, nil, fixEnemiesFile)
	} else if ok {
		found++
		sources["enemies"] = loadedSource{file: full, data: data}
		ef, err := parseEnemies(data)
		if err != nil {
			return nil, loaderr.Locate(err, full, data, fixEnemiesFile)
		}
		db.Enemies = ef.Enemies
	}

	if full, data, ok, err := read(TroopsFileName); err != nil {
		return nil, loaderr.Locate(err, full, nil, fixTroopsFile)
	} else if ok {
		found++
		sources["troops"] = loadedSource{file: full, data: data}
		tf, err := parseTroops(data)
		if err != nil {
			return nil, loaderr.Locate(err, full, data, fixTroopsFile)
		}
		db.Troops = tf.Troops
	}

	if found == 0 {
		return nil, loaderr.Locate(
			loaderr.Errorf("", fixDatabase, "rpgdata: no category files found in %q", dir),
			dir, nil, fixDatabase,
		)
	}
	if err := db.Validate(); err != nil {
		return nil, locateCategoryError(err, sources)
	}
	if err := db.ValidateRefs(refs); err != nil {
		return nil, locateCategoryError(err, sources)
	}
	return db, nil
}

func locateCategoryError(err error, sources map[string]loadedSource) error {
	var le *loaderr.Error
	if errors.As(err, &le) && le.Field != "" {
		cat := categoryOfField(le.Field)
		if src, ok := sources[cat]; ok {
			return loaderr.Locate(err, src.file, src.data, fixDatabase)
		}
	}
	return err
}

func categoryOfField(field string) string {
	for _, cat := range []string{"classes", "actors", "skills", "enemies", "troops"} {
		if field == cat || strings.HasPrefix(field, cat+"[") || strings.HasPrefix(field, cat+".") {
			return cat
		}
	}
	return ""
}

// SaveDir validates d and writes deterministic per-category YAML files into dir for every non-empty category (classes.yaml, actors.yaml, skills.yaml, enemies.yaml, troops.yaml), creating dir if needed.
func SaveDir(dir string, d *Database) error {
	if err := d.Validate(); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("rpgdata: create directory %q: %w", dir, err)
	}
	type entry struct {
		name  string
		empty bool
		write func() ([]byte, error)
	}
	files := []entry{
		{ClassesFileName, len(d.Classes) == 0, func() ([]byte, error) {
			return EncodeClasses(&ClassesFile{Version: CurrentVersion, Classes: d.Classes})
		}},
		{ActorsFileName, len(d.Actors) == 0, func() ([]byte, error) {
			return EncodeActors(&ActorsFile{Version: CurrentVersion, Actors: d.Actors})
		}},
		{SkillsFileName, len(d.Skills) == 0, func() ([]byte, error) {
			return EncodeSkills(&SkillsFile{Version: CurrentVersion, Skills: d.Skills})
		}},
		{EnemiesFileName, len(d.Enemies) == 0, func() ([]byte, error) {
			return EncodeEnemies(&EnemiesFile{Version: CurrentVersion, Enemies: d.Enemies})
		}},
		{TroopsFileName, len(d.Troops) == 0, func() ([]byte, error) {
			return EncodeTroops(&TroopsFile{Version: CurrentVersion, Troops: d.Troops})
		}},
	}
	for _, f := range files {
		if f.empty {
			continue
		}
		raw, err := f.write()
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, f.name), raw, 0o644); err != nil {
			return fmt.Errorf("rpgdata: write %s: %w", f.name, err)
		}
	}
	return nil
}
