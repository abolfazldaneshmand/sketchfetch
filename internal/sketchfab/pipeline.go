package sketchfab

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type Options struct {
	OutDir         string
	NoTextures     bool
	KeepRaw        bool
	SaveTextures   bool
	MaxTextureEdge int
	Logf           func(string, ...any)
}

type Result struct {
	UID            string
	Name           string
	GLBPath        string
	OutDir         string
	MeshCount      int
	SkippedCount   int
	ImageCount     int
	TextureCount   int
	AnimationCount int
	Bytes          int
}

func sanitizeName(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "model"
	}
	s = regexp.MustCompile(`[\\/:*?"<>|]+`).ReplaceAllString(s, "_")
	s = strings.ReplaceAll(s, " ", "_")
	if len(s) > 80 {
		s = s[:80]
	}
	return s
}

// DownloadModel runs the whole pipeline: scrape the viewer, decrypt the model
// payloads, fetch textures and convert the scene to a self-contained GLB.
func DownloadModel(input string, opts Options) (*Result, error) {
	logf := opts.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	uid := ExtractUID(input)
	if uid == "" {
		return nil, errors.New("could not find a 32-hex Sketchfab model id in the input")
	}
	logf("uid: %s", uid)
	vd, err := FetchViewerData(uid)
	if err != nil {
		return nil, err
	}
	name := sanitizeName(vd.Info.Name)
	if name == "" {
		name = uid
	}
	logf("model: %s (%s)", vd.Info.Name, uid)
	if vd.DiterB() == "" {
		return nil, errors.New("this model is not in the encrypted .binz format (or is private)")
	}
	osgURL, modelURL, wireURL := vd.BinzURLs()
	logf("fetching decrypt key…")
	candidates := StaticKeyCandidates(vd.EmbedHTML)
	logf("candidate keys: %d", len(candidates))
	diterB := vd.DiterB()

	logf("downloading scene payload…")
	encOsg, err := DownloadBytes(osgURL)
	if err != nil {
		return nil, fmt.Errorf("scene payload: %w", err)
	}
	var key string
	var osgJSON []byte
	for _, cand := range candidates {
		out, derr := DecryptBinz(encOsg, diterB, cand)
		if derr != nil {
			continue
		}
		if !json.Valid(out) {
			continue
		}
		key = cand
		osgJSON = out
		break
	}
	if osgJSON == nil {
		return nil, fmt.Errorf("decrypt scene failed for all %d candidate key(s)", len(candidates))
	}
	logf("key: %s…", key[:8])
	var doc map[string]any
	if err := json.Unmarshal(osgJSON, &doc); err != nil {
		return nil, fmt.Errorf("parse osgjs: %w", err)
	}
	logf("scene: %d bytes", len(osgJSON))

	logf("downloading geometry payload…")
	encModel, err := DownloadBytes(modelURL)
	if err != nil {
		return nil, fmt.Errorf("geometry payload: %w", err)
	}
	polyBin, err := DecryptBinz(encModel, diterB, key)
	if err != nil {
		return nil, fmt.Errorf("decrypt geometry: %w", err)
	}
	logf("geometry: %d bytes", len(polyBin))

	var wireBin []byte
	if encWire, werr := DownloadBytes(wireURL); werr == nil && len(encWire) > 0 {
		if wb, derr := DecryptBinz(encWire, diterB, key); derr == nil {
			wireBin = wb
			logf("wireframe: %d bytes", len(wb))
		}
	}

	// Download animation keyframe payloads (gzip-compressed BinaryFrames).
	animBins := map[string][]byte{}
	if len(vd.Animations) > 0 {
		logf("downloading %d animation(s)…", len(vd.Animations))
		for _, ai := range vd.Animations {
			if ai.URL == "" {
				continue
			}
			ab, aerr := DownloadBytes(ai.URL)
			if aerr != nil {
				logf("animation download warning (%s): %v", ai.Name, aerr)
				continue
			}
			if len(ab) >= 2 && ab[0] == 0x1f && ab[1] == 0x8b {
				zr, zerr := gzip.NewReader(bytes.NewReader(ab))
				if zerr == nil {
					if raw, rerr := io.ReadAll(zr); rerr == nil {
						ab = raw
					}
					_ = zr.Close()
				}
			}
			animBins[strings.ToLower(ai.UID)] = ab
		}
	}

	vm := ParseViewerMaterials(vd.Info)
	logf("viewer materials: %d", len(vm))

	var textures []*DownloadedTexture
	if !opts.NoTextures && len(vd.Textures) > 0 {
		logf("downloading %d texture set(s)…", len(vd.Textures))
		textures, err = DownloadTextures(uid, vd.Textures, opts.MaxTextureEdge, 3, logf)
		if err != nil {
			logf("texture download warning: %v", err)
		}
		logf("textures ready: %d", len(textures))
	}

	// Pre-flip normal maps that the viewer flags as flipY (DirectX → OpenGL).
	normalUIDs := map[string]bool{}
	flipNormalUIDs := map[string]bool{}
	anySpec := false
	for _, spec := range vm {
		if spec == nil {
			continue
		}
		anySpec = true
		if spec.NormalUID != "" && spec.NormalFlipY {
			normalUIDs[spec.NormalUID] = true
			flipNormalUIDs[spec.NormalUID] = true
		}
		if spec.NormalUID != "" {
			normalUIDs[spec.NormalUID] = true
		}
	}
	for _, t := range textures {
		isNormal := classifyTextureName(t.Name) == "normal"
		if !isNormal {
			tu := strings.ToLower(t.UID)
			if normalUIDs[tu] {
				isNormal = true
			}
			for _, iu := range t.ImageUIDs {
				if normalUIDs[strings.ToLower(iu)] {
					isNormal = true
				}
			}
		}
		if !isNormal {
			continue
		}
		shouldFlip := !anySpec || flipNormalUIDs[strings.ToLower(t.UID)]
		if len(flipNormalUIDs) == 0 {
			shouldFlip = true
		}
		if shouldFlip {
			if flipped, ferr := FlipNormalGreen(t.Data); ferr == nil {
				t.NormalData = flipped
			} else {
				logf("normal flip failed for %s: %v", t.Name, ferr)
			}
		}
	}

	axis, axisNode := axisRotationFor(doc)
	sd, err := CollectSceneData(doc, polyBin, wireBin, axis, axisNode)
	if err != nil {
		return nil, err
	}
	geoms := sd.Geometries
	logf("geometries: %d", len(geoms))
	if len(sd.Skeletons) > 0 {
		logf("skeletons: %d", len(sd.Skeletons))
	}
	clips := ParseAnimations(sd.Doc, animBins)
	if len(clips) > 0 {
		logf("animation clips: %d", len(clips))
	}

	mats := buildResolvedMaterials(geoms, vm, textures)
	glb, stats, err := BuildGLBScene(geoms, mats, textures, sd.Skeletons, sd.Poses, clips)
	if err != nil {
		return nil, err
	}

	outDir := opts.OutDir
	if outDir == "" {
		outDir = name
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, err
	}
	glbPath := filepath.Join(outDir, name+".glb")
	if err := os.WriteFile(glbPath, glb, 0o644); err != nil {
		return nil, err
	}
	if opts.KeepRaw {
		rawDir := filepath.Join(outDir, "raw")
		_ = os.MkdirAll(rawDir, 0o755)
		_ = os.WriteFile(filepath.Join(rawDir, "file.osgjs.json"), osgJSON, 0o644)
		_ = os.WriteFile(filepath.Join(rawDir, "model_file.bin"), polyBin, 0o644)
		if wireBin != nil {
			_ = os.WriteFile(filepath.Join(rawDir, "model_file_wireframe.bin"), wireBin, 0o644)
		}
	}
	if opts.SaveTextures && len(textures) > 0 {
		texDir := filepath.Join(outDir, "textures")
		_ = os.MkdirAll(texDir, 0o755)
		for _, t := range textures {
			_ = os.WriteFile(filepath.Join(texDir, t.Name), t.Data, 0o644)
			logf("saved texture: textures/%s", t.Name)
		}
	}
	// Write a machine-readable manifest of everything that was produced.
	texNames := make([]string, 0, len(textures))
	for _, t := range textures {
		texNames = append(texNames, t.Name)
	}
	manifest := map[string]any{
		"uid":          uid,
		"name":         vd.Info.Name,
		"author":       vd.Info.User.DisplayName,
		"viewer_url":   vd.Info.ViewerURL,
		"license":      vd.Info.License.FullName,
		"vertex_count": vd.Info.VertexCount,
		"face_count":   vd.Info.FaceCount,
		"glb":          filepath.Base(glbPath),
		"meshes":       stats["meshes"],
		"skipped":      stats["skipped"],
		"images":       stats["images"],
		"materials":    stats["materials"],
		"animations":   stats["animations"],
		"textures":     texNames,
		"raw_saved":    opts.KeepRaw,
	}
	if mb, merr := json.MarshalIndent(manifest, "", "  "); merr == nil {
		_ = os.WriteFile(filepath.Join(outDir, "manifest.json"), mb, 0o644)
	}
	res := &Result{
		UID:          uid,
		Name:         vd.Info.Name,
		GLBPath:      glbPath,
		OutDir:       outDir,
		TextureCount: len(textures),
		Bytes:        len(glb),
	}
	if v, ok := stats["meshes"].(int); ok {
		res.MeshCount = v
	}
	if v, ok := stats["skipped"].(int); ok {
		res.SkippedCount = v
	}
	if v, ok := stats["images"].(int); ok {
		res.ImageCount = v
	}
	if v, ok := stats["animations"].(int); ok {
		res.AnimationCount = v
	}
	return res, nil
}
