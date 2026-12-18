package editor

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/genjob"
	"github.com/nsgo-dev/nsgo/core"
)

// assetGenJobsDir is deliberately below .game, which is ignored by generated
// projects. A job never writes into the authored project tree before Pick.
func assetGenJobsDir(root string) string {
	return filepath.Join(root, ".game", "generated")
}

func assetGenJobDir(root, id string) string { return filepath.Join(assetGenJobsDir(root), id) }

func assetGenFingerprint(args map[string]any, referenceHashes map[string]string) string {
	// JSON sorts map keys and gives us a stable representation of the request
	// contract. Reference bytes are represented by their hashes, never paths.
	v := struct {
		Args       map[string]any    `json:"args"`
		References map[string]string `json:"references"`
	}{Args: args, References: referenceHashes}
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func assetGenRequestID(fingerprint string) string {
	if len(fingerprint) > 48 {
		fingerprint = fingerprint[:48]
	}
	return "gen-" + fingerprint
}

func writeAssetGenFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".job-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

func persistAssetGenJob(root string, req *AssetGenerationRequest, state genjob.State, phase, failure string) error {
	if strings.TrimSpace(root) == "" || req == nil || req.ID == "" {
		return nil
	}
	fingerprint := req.fingerprint
	if fingerprint == "" {
		fingerprint = reqFingerprint(req)
	}
	job := &genjob.Job{
		Version: genjob.CurrentVersion, RequestID: req.ID, Generator: req.Generator, Tool: "generate_asset",
		Kind: string(req.Kind), Target: req.TargetPath, Parameters: map[string]string{
			"model": req.Model, "prompt": req.Prompt, "references": strings.Join(req.References, "\n"),
		}, Fingerprint: fingerprint, State: state, Phase: phase, RemoteTask: req.RemoteTask, Error: failure,
	}
	for _, c := range req.Candidates {
		name := fmt.Sprintf("candidate-%s%s", c.ID, assetGenJobFileExt(c.MimeType))
		jc := genjob.Candidate{FileName: name, MediaType: c.MimeType, Bytes: int64(len(c.CleanBytes)), SHA256: sha256Hex(c.CleanBytes)}
		if len(c.CleanBytes) > 0 {
			if err := writeAssetGenFile(filepath.Join(assetGenJobDir(root, req.ID), name), c.CleanBytes); err != nil {
				return err
			}
		}
		// Secondary files (maps, material, atlas, tileset drafts) are stored too, so a candidate recovered after a restart or a dedup hit picks exactly what it would have picked before.
		for k, f := range c.ExtraFiles {
			extraName := fmt.Sprintf("candidate-%s-%d%s", c.ID, k+1, assetGenJobFileExt(f.MimeType))
			if err := writeAssetGenFile(filepath.Join(assetGenJobDir(root, req.ID), extraName), f.Data); err != nil {
				return err
			}
			jc.Files = append(jc.Files, genjob.File{FileName: extraName, Path: f.Path, MediaType: f.MimeType, Bytes: int64(len(f.Data)), SHA256: sha256Hex(f.Data)})
		}
		job.Candidates = append(job.Candidates, jc)
	}
	encoded, err := genjob.Encode(job)
	if err != nil {
		return err
	}
	return writeAssetGenFile(filepath.Join(assetGenJobDir(root, req.ID), "job.yaml"), encoded)
}

func assetGenJobFileExt(mimeType string) string {
	switch mimeType {
	case "image/png":
		return ".png"
	case "audio/wav":
		return ".wav"
	case "model/gltf-binary":
		return ".glb"
	case "application/yaml":
		return ".yaml"
	case "application/json":
		return ".json"
	}
	return ".bin"
}

func reqFingerprint(req *AssetGenerationRequest) string {
	if req == nil {
		return ""
	}
	args := map[string]any{"target": req.TargetPath, "kind": string(req.Kind), "prompt": req.Prompt, "model": req.Model, "count": req.Count}
	return assetGenFingerprint(args, req.ReferenceHashes)
}

func (e *Editor) loadAssetGenJobsForProject() {
	if e == nil || e.ProjectPath == "" {
		return
	}
	root := filepath.Dir(e.ProjectPath)
	entries, err := os.ReadDir(assetGenJobsDir(root))
	if err != nil {
		return
	}
	var dirs []string
	for _, entry := range entries {
		if entry.IsDir() {
			dirs = append(dirs, entry.Name())
		}
	}
	sort.Strings(dirs)
	for _, id := range dirs {
		jobData, err := os.ReadFile(filepath.Join(assetGenJobDir(root, id), "job.yaml"))
		if err != nil {
			continue
		}
		job, err := genjob.Parse(jobData)
		if err != nil {
			continue
		}
		if job.State == genjob.StateRunning || job.State == genjob.StateQueued {
			job.State, job.Phase, job.Error = genjob.StateFailed, "interrupted", "editor restarted before generation completed"
			if b, encErr := genjob.Encode(job); encErr == nil {
				_ = writeAssetGenFile(filepath.Join(assetGenJobDir(root, id), "job.yaml"), b)
			}
			continue
		}
		if job.State != genjob.StateCompleted {
			continue
		}
		req, ok := e.assetGenRequestFromJob(root, job)
		if !ok {
			continue
		}
		e.assetGen.mu.Lock()
		e.ensureAssetGenLocked()
		e.assetGen.requests = append(e.assetGen.requests, req)
		e.assetGen.nextSeq++
		e.assetGen.mu.Unlock()
	}
	if len(dirs) > 0 {
		e.notify()
	}
}

func (e *Editor) assetGenRequestFromJob(root string, job *genjob.Job) (*AssetGenerationRequest, bool) {
	if job == nil {
		return nil, false
	}
	req := &AssetGenerationRequest{ID: job.RequestID, TargetPath: job.Target, Kind: AssetGeneratorKind(job.Kind), Generator: job.Generator, Model: job.Parameters["model"], Prompt: job.Parameters["prompt"], RemoteTask: job.RemoteTask, Status: AssetGenPending, ReferenceHashes: map[string]string{}, fingerprint: job.Fingerprint}
	if refs := job.Parameters["references"]; refs != "" {
		req.References = strings.Split(refs, "\n")
	}
	for i, c := range job.Candidates {
		data, ok := readAssetGenJobFile(root, job.RequestID, c.FileName, c.Bytes, c.SHA256)
		if !ok {
			return nil, false
		}
		cand := GeneratedCandidate{ID: candidateLetter(i), MimeType: c.MediaType, CleanBytes: data}
		switch req.Kind {
		case AssetGenImages, AssetGenTextures, AssetGenTiles:
			decoded, err := decodeUntrustedImage(data)
			if err != nil {
				return nil, false
			}
			cand.Width, cand.Height, cand.Pixels, cand.Image = decoded.width, decoded.height, decoded.rgba, imageToSource(decoded.rgba)
			cand.ColorCount, cand.HasAntiAliasing = decoded.colorCount, decoded.hasAntiAliasing
		case AssetGenModels:
			decoded, err := decodeUntrustedModelCandidate(data, false)
			if err != nil {
				return nil, false
			}
			cand.Width, cand.Height, cand.Pixels, cand.Image = decoded.previewRGBA.Bounds().Dx(), decoded.previewRGBA.Bounds().Dy(), decoded.previewRGBA, imageToSource(decoded.previewRGBA)
			cand.ModelTriangles, cand.ModelVertices, cand.ModelTextures, cand.ModelMaxTextureDim = decoded.triangles, decoded.vertices, decoded.textures, decoded.maxTextureDim
			cand.ModelBoundsMin = [3]float32{decoded.bounds.Min.X, decoded.bounds.Min.Y, decoded.bounds.Min.Z}
			cand.ModelBoundsMax = [3]float32{decoded.bounds.Max.X, decoded.bounds.Max.Y, decoded.bounds.Max.Z}
			cand.ModelAnimations, cand.ModelDoc = decoded.animations, decoded.doc
		case AssetGenAnimation:
			if isGLBPayload(data) {
				decoded, err := decodeUntrustedModelCandidate(data, true)
				if err != nil {
					return nil, false
				}
				cand.Width, cand.Height, cand.Pixels, cand.Image = decoded.previewRGBA.Bounds().Dx(), decoded.previewRGBA.Bounds().Dy(), decoded.previewRGBA, imageToSource(decoded.previewRGBA)
				cand.ModelTriangles, cand.ModelVertices, cand.ModelTextures, cand.ModelMaxTextureDim = decoded.triangles, decoded.vertices, decoded.textures, decoded.maxTextureDim
				cand.ModelBoundsMin = [3]float32{decoded.bounds.Min.X, decoded.bounds.Min.Y, decoded.bounds.Min.Z}
				cand.ModelBoundsMax = [3]float32{decoded.bounds.Max.X, decoded.bounds.Max.Y, decoded.bounds.Max.Z}
				cand.ModelAnimations, cand.ModelDoc = decoded.animations, decoded.doc
			} else {
				decoded, err := decodeUntrustedImage(data)
				if err != nil {
					return nil, false
				}
				cand.Width, cand.Height, cand.Pixels, cand.Image = decoded.width, decoded.height, decoded.rgba, imageToSource(decoded.rgba)
				cand.ColorCount, cand.HasAntiAliasing = decoded.colorCount, decoded.hasAntiAliasing
			}
		}
		if !restoreAssetGenExtraFiles(root, job, c.Files, &cand) {
			return nil, false
		}
		req.Candidates = append(req.Candidates, cand)
	}
	if len(req.Candidates) > 0 {
		req.SelectedCandidateID = req.Candidates[0].ID
	}
	return req, true
}

func readAssetGenJobFile(root, requestID, name string, size int64, sum string) ([]byte, bool) {
	if size > maxGeneratedTotalDecodedBytes {
		return nil, false
	}
	data, err := readBoundedAssetFile(filepath.Join(assetGenJobDir(root, requestID), name), maxGeneratedTotalDecodedBytes)
	if err != nil || int64(len(data)) != size || sha256Hex(data) != sum {
		return nil, false
	}
	return data, true
}

// restoreAssetGenExtraFiles reads a recovered candidate's secondary files, checks each against its recorded size and hash, re-validates its content as the kind decoders produced it, and restores the kind metadata (tile grid, sprite frames) the files carry. A file that fails any check drops the whole request, as a damaged primary file does.
func restoreAssetGenExtraFiles(root string, job *genjob.Job, files []genjob.File, cand *GeneratedCandidate) bool {
	if len(files) == 0 {
		return true
	}
	target, err := cleanAssetTargetPath(job.Target)
	if err != nil {
		return false
	}
	stem := assetTargetStem(target)
	for _, f := range files {
		rel, err := cleanAssetTargetPath(f.Path)
		// Secondary files are always named from the target's stem; anything else in a job record was not written by the editor.
		if err != nil || rel == target || !strings.HasPrefix(rel, stem) {
			return false
		}
		data, ok := readAssetGenJobFile(root, job.RequestID, f.FileName, f.Bytes, f.SHA256)
		if !ok {
			return false
		}
		lower := strings.ToLower(rel)
		switch {
		case f.MediaType == "image/png":
			if _, err := decodeUntrustedImage(data); err != nil {
				return false
			}
		case f.MediaType == "application/yaml" && strings.HasSuffix(lower, ".material.yaml"):
			if _, err := resource.ParseAs[*resource.Material](data); err != nil {
				return false
			}
		case f.MediaType == "application/yaml" && strings.HasSuffix(lower, ".tileset.yaml"):
			doc, err := tilemap.ParseTileset(data)
			if err != nil {
				return false
			}
			cand.TileWidth, cand.TileHeight, cand.TileColumns, cand.TileCount = doc.TileWidth, doc.TileHeight, doc.Columns, doc.TileCount
			cand.TerrainNames = nil
			for _, terrain := range doc.Terrains {
				cand.TerrainNames = append(cand.TerrainNames, terrain.Name)
			}
		case f.MediaType == "application/json" && strings.HasSuffix(lower, ".json"):
			if cand.Pixels == nil || !restoreSpriteStripMetadata(data, cand) {
				return false
			}
		default:
			return false
		}
		cand.ExtraFiles = append(cand.ExtraFiles, GeneratedAssetFile{Path: rel, MimeType: f.MediaType, Data: data})
	}
	return true
}

// restoreSpriteStripMetadata validates a sprite strip atlas written by decodeUntrustedSpriteStripAnimation against the candidate's image and restores its frame count, frame size, frame rate and clip name.
func restoreSpriteStripMetadata(data []byte, cand *GeneratedCandidate) bool {
	if _, err := sprite.LoadAtlas(core.ImageSource{Pixels: cand.Pixels}, data); err != nil {
		return false
	}
	var doc struct {
		Frames []struct {
			Frame struct {
				W int `json:"w"`
				H int `json:"h"`
			} `json:"frame"`
			Duration int `json:"duration"`
		} `json:"frames"`
		Meta struct {
			FrameTags []struct {
				Name string `json:"name"`
			} `json:"frameTags"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(data, &doc); err != nil || len(doc.Frames) < 2 || len(doc.Frames) > maxGeneratedAnimationFrames || len(doc.Meta.FrameTags) == 0 {
		return false
	}
	first := doc.Frames[0]
	cand.AnimFrameCount = len(doc.Frames)
	cand.AnimFrameWidth, cand.AnimFrameHeight = first.Frame.W, first.Frame.H
	cand.AnimFPS = defaultAnimationFPS
	if first.Duration > 0 {
		cand.AnimFPS = max(1, int(math.Round(1000.0/float64(first.Duration))))
	}
	cand.AnimClipName = doc.Meta.FrameTags[0].Name
	return true
}

func imageToSource(img *image.RGBA) core.ImageSource { return core.ImageSource{Pixels: img} }

var errAssetGenJobFingerprint = errors.New("editor: generation request already exists with different inputs")

func loadAssetGenCompleted(root, id, fingerprint string) (*genjob.Job, error) {
	data, err := os.ReadFile(filepath.Join(assetGenJobDir(root, id), "job.yaml"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	job, err := genjob.Parse(data)
	if err != nil {
		return nil, err
	}
	if job.Fingerprint != fingerprint {
		return nil, errAssetGenJobFingerprint
	}
	return job, nil
}
