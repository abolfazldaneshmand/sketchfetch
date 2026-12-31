package sketchfab

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
)

// --- material channel extraction ---

type UVTransform struct {
	Scale    [2]float64
	Offset   [2]float64
	Rotation float64
}

type WrapMode struct {
	WrapS string
	WrapT string
}

type ViewerMaterial struct {
	Name             string
	ID               string
	AlbedoUID        string
	NormalUID        string
	MetalnessUID     string
	RoughnessUID     string
	GlossUID         string
	SpecularUID      string
	AOUID            string
	OpacityUID       string
	EmitUID          string
	MetallicFactor   float64
	RoughnessFactor  float64
	NormalFlipY      bool
	DoubleSided      bool
	OpacityEnable    bool
	OpacityFactor    float64
	OpacityType      string
	BaseColor        [4]float64
	RoughnessIsGloss bool
	MetalnessFormat  string
	SkipMesh         bool
	Transmission     bool
	TexCoordUnits    map[string]int
	Wraps            map[string]WrapMode
	UVTransforms     map[string]UVTransform
}

func channelsOf(mat map[string]any) map[string]map[string]any {
	out := map[string]map[string]any{}
	ch := asMap(mat["channels"])
	for name, v := range ch {
		if m := asMap(v); m != nil {
			out[name] = m
		}
	}
	return out
}

func chanEnabled(ch map[string]map[string]any, name string) bool {
	c := ch[name]
	if c == nil {
		return false
	}
	if e, ok := c["enable"]; ok {
		if b, ok2 := e.(bool); ok2 {
			return b
		}
	}
	return false
}

func chanTextureUID(ch map[string]map[string]any, name string) string {
	c := ch[name]
	if c == nil {
		return ""
	}
	t := asMap(c["texture"])
	if t == nil {
		return ""
	}
	return strings.ToLower(asString(t["uid"]))
}

func getTexAny(ch map[string]map[string]any, names ...string) string {
	for _, n := range names {
		if uid := chanTextureUID(ch, n); uid != "" {
			return uid
		}
	}
	for _, n := range names {
		if c := ch[n]; c != nil {
			if _, has := c["texture"]; has {
				if uid := chanTextureUID(ch, n); uid != "" {
					return uid
				}
			}
		}
	}
	return ""
}

func chanFactor(ch map[string]map[string]any, name string, def float64) float64 {
	c := ch[name]
	if c == nil {
		return def
	}
	if e, has := c["enable"]; has {
		if b, ok := e.(bool); ok && !b {
			return def
		}
	}
	if f, ok := asFloat(c["factor"]); ok {
		return f
	}
	return def
}

func chanColor(ch map[string]map[string]any, name string) ([3]float64, bool) {
	var out [3]float64
	c := ch[name]
	if c == nil {
		return out, false
	}
	arr := asSlice(c["color"])
	if len(arr) < 3 {
		return out, false
	}
	for i := 0; i < 3; i++ {
		out[i], _ = asFloat(arr[i])
	}
	return out, true
}

// ParseViewerMaterials turns the viewer's options.materials channel map into
// structured material specs.
func ParseViewerMaterials(info *ModelInfo) map[string]*ViewerMaterial {
	out := map[string]*ViewerMaterial{}
	if info == nil || len(info.Options.Materials) == 0 {
		return out
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal(info.Options.Materials, &raw) != nil {
		return out
	}
	for id, rv := range raw {
		var mat map[string]any
		if json.Unmarshal(rv, &mat) != nil {
			continue
		}
		name := asString(mat["name"])
		if name == "" {
			name = id
		}
		ch := channelsOf(mat)
		getTex := func(n string) string { return chanTextureUID(ch, n) }
		albedo := getTex("AlbedoPBR")
		if albedo == "" {
			albedo = getTex("DiffusePBR")
		}
		if albedo == "" {
			albedo = getTex("DiffuseColor")
		}
		normal := getTex("NormalMap")
		if normal == "" {
			normal = getTex("BumpMap")
		}
		metalness := getTex("MetalnessPBR")
		roughness := getTex("RoughnessPBR")
		gloss := getTex("GlossinessPBR")
		specular := getTex("SpecularPBR")
		if specular == "" {
			specular = getTex("SpecularF0")
		}
		ao := getTex("AOPBR")
		if ao == "" {
			ao = getTex("CavityPBR")
		}
		opacity := getTex("Opacity")
		if opacity == "" {
			opacity = getTex("AlphaMask")
		}
		emit := getTex("EmitColor")

		metalF := chanFactor(ch, "MetalnessPBR", 0)
		roughF, hasRough := func() (float64, bool) {
			if c := ch["RoughnessPBR"]; c != nil {
				if f, ok := asFloat(c["factor"]); ok {
					return f, true
				}
			}
			return 0, false
		}()
		roughnessFactor := 0.9
		if hasRough {
			roughnessFactor = roughF
		} else {
			if c := ch["GlossinessPBR"]; c != nil {
				if f, ok := asFloat(c["factor"]); ok {
					roughnessFactor = math.Max(0, math.Min(1, 1-f))
				}
			}
		}
		opacityEnable := chanEnabled(ch, "Opacity") || chanEnabled(ch, "AlphaMask")
		opacityFactor := chanFactor(ch, "Opacity", 1)
		opacityType := ""
		if c := ch["Opacity"]; c != nil {
			opacityType = asString(c["type"])
		}
		if opacityType == "" {
			if c := ch["AlphaMask"]; c != nil {
				opacityType = asString(c["type"])
			}
		}
		normalFlipY := true
		if c := ch["NormalMap"]; c != nil {
			if f, ok := c["flipY"].(bool); ok {
				normalFlipY = f
			}
		}
		doubleSided := true
		if cf := asString(mat["cullFace"]); cf != "" {
			doubleSided = cf == "DISABLE"
		}
		transmission := opacityEnable && strings.Contains(strings.ToLower(opacityType), "refract")
		invisible := false
		albedoFactor := chanFactor(ch, "AlbedoPBR", 1)
		if opacityEnable && !transmission {
			if opacityFactor <= 0.01 || (opacityType == "additive" && albedoFactor <= 0.01) {
				invisible = true
			}
		}

		// Base colour follows the active workflow.
		base := [4]float64{1, 1, 1, 1}
		metalnessWorkflow := chanEnabled(ch, "MetalnessPBR")
		order := []string{"DiffuseColor", "DiffusePBR", "AlbedoPBR"}
		if metalnessWorkflow {
			order = []string{"AlbedoPBR", "DiffuseColor", "DiffusePBR"}
		}
		for _, cn := range order {
			c := ch[cn]
			if c == nil {
				continue
			}
			if e, has := c["enable"]; has {
				if b, ok := e.(bool); ok && !b {
					continue
				}
			}
			if col, ok := chanColor(ch, cn); ok {
				base[0], base[1], base[2] = col[0], col[1], col[2]
				break
			}
		}

		vm := &ViewerMaterial{
			Name:             name,
			ID:               id,
			AlbedoUID:        albedo,
			NormalUID:        normal,
			MetalnessUID:     metalness,
			RoughnessUID:     roughness,
			GlossUID:         gloss,
			SpecularUID:      specular,
			AOUID:            ao,
			OpacityUID:       opacity,
			EmitUID:          emit,
			MetallicFactor:   metalF,
			RoughnessFactor:  roughnessFactor,
			NormalFlipY:      normalFlipY,
			DoubleSided:      doubleSided,
			OpacityEnable:    opacityEnable,
			OpacityFactor:    opacityFactor,
			OpacityType:      opacityType,
			BaseColor:        base,
			RoughnessIsGloss: roughness == "" && gloss != "",
			MetalnessFormat:  "",
			SkipMesh:         invisible,
			Transmission:     transmission,
			TexCoordUnits:    map[string]int{},
			Wraps:            map[string]WrapMode{},
			UVTransforms:     map[string]UVTransform{},
		}
		if mt := ch["MetalnessPBR"]; mt != nil {
			if tex := asMap(mt["texture"]); tex != nil {
				vm.MetalnessFormat = strings.ToUpper(asString(tex["internalFormat"]))
			}
		}
		for _, c := range ch {
			tex := asMap(c["texture"])
			if tex == nil {
				continue
			}
			uid := strings.ToLower(asString(tex["uid"]))
			if uid == "" {
				continue
			}
			if u, ok := asInt(tex["texCoordUnit"]); ok {
				if _, exists := vm.TexCoordUnits[uid]; !exists {
					vm.TexCoordUnits[uid] = u
				}
			}
			if _, exists := vm.Wraps[uid]; !exists {
				ws, wt := asString(tex["wrapS"]), asString(tex["wrapT"])
				if ws != "" || wt != "" {
					if ws == "" {
						ws = "REPEAT"
					}
					if wt == "" {
						wt = "REPEAT"
					}
					vm.Wraps[uid] = WrapMode{WrapS: ws, WrapT: wt}
				}
			}
			if uvt := asMap(c["UVTransforms"]); uvt != nil {
				var t UVTransform
				t.Scale = [2]float64{1, 1}
				if s := asSlice(uvt["scale"]); len(s) >= 2 {
					t.Scale[0], _ = asFloat(s[0])
					t.Scale[1], _ = asFloat(s[1])
				}
				if o := asSlice(uvt["offset"]); len(o) >= 2 {
					t.Offset[0], _ = asFloat(o[0])
					t.Offset[1], _ = asFloat(o[1])
				}
				if r, ok := asFloat(uvt["rotation"]); ok {
					t.Rotation = r
				}
				if t.Scale[0] != 1 || t.Scale[1] != 1 || t.Offset[0] != 0 || t.Offset[1] != 0 || t.Rotation != 0 {
					if _, exists := vm.UVTransforms[uid]; !exists {
						vm.UVTransforms[uid] = t
					}
				}
			}
		}
		out[name] = vm
	}
	return out
}

// --- texture name classification ---

func classifyTextureName(filename string) string {
	base := strings.ToLower(textureBasename(filename))
	if base == "" {
		return "unknown"
	}
	stem := base
	if i := strings.LastIndex(stem, "."); i > 0 {
		stem = stem[:i]
	}
	packed := regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(stem, "")
	matches := func(p string, s string) bool { return regexp.MustCompile(p).MatchString(s) }
	if matches(`normalmap|normal_map|bumpmap|bump_map`, packed) || matches(`(?:^|_)(nrm|norm)(?:_|$)`, stem) {
		return "normal"
	}
	if matches(`specularmap|specmap|spec_map`, packed) || matches(`(?:^|_)(spec|specular)(?:_|$)`, stem) {
		return "specular"
	}
	if matches(`metallicroughness|metalrough|mrao`, packed) || matches(`(?:^|_)(orm)(?:_|$)`, stem) {
		return "metalrough"
	}
	if matches(`(?:^|_)(rough|roughness|metal|metallic)(?:_|$)`, stem) {
		return "metalrough"
	}
	if matches(`basecolor|base_color|albedo|diffuse`, packed) {
		return "albedo"
	}
	if matches(`emissive|emission`, packed) || matches(`(?:^|_)(emit|glow)(?:_|$)`, stem) {
		return "emissive"
	}
	if matches(`ambientocclusion|occlusion`, packed) || matches(`(?:^|_)(ao)(?:_|$)`, stem) {
		return "occlusion"
	}
	if matches(`lightmap`, packed) || matches(`(?:^|_)(lm)(?:_|$)`, stem) {
		return "lightmap"
	}
	if matches(`opacity|alphamask|cutout|glowmask`, packed) {
		return "alpha"
	}
	if matches(`_(orm|mrao|metallicroughness|metalrough)$`, stem) {
		return "metalrough"
	}
	if matches(`_(normal|nrm|norm)$`, stem) || matches(`_n$`, stem) {
		return "normal"
	}
	if matches(`_(diffuse|albedo|basecolor|base_color|col)$`, stem) || matches(`_d$`, stem) {
		return "albedo"
	}
	if matches(`_(emissive|emission|emit|glow)$`, stem) || matches(`_e$`, stem) {
		return "emissive"
	}
	if matches(`_(ao|occlusion|ambientocclusion)$`, stem) || matches(`_ao$`, stem) {
		return "occlusion"
	}
	if matches(`_(lightmap|lm)$`, stem) || matches(`lm_final`, stem) {
		return "lightmap"
	}
	if matches(`_(opacity|alpha|mask|cutout|glowmask)$`, stem) || matches(`_(an|m)$`, stem) {
		return "alpha"
	}
	if matches(`_s$`, stem) || matches(`_(spec|specular)$`, stem) {
		return "specular"
	}
	norm := "_" + regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(stem, "_") + "_"
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(norm, "_"+w+"_") {
				return true
			}
		}
		return false
	}
	if has("lightmap", "lm") {
		return "lightmap"
	}
	if has("ao", "occlusion", "cavity") {
		return "occlusion"
	}
	if has("normal", "nrm", "norm") {
		return "normal"
	}
	if has("metal", "metallic", "rough", "roughness", "orm", "mrao") {
		return "metalrough"
	}
	if has("emissive", "emiss", "emit", "glow") {
		return "emissive"
	}
	if has("albedo", "diffuse", "basecolor", "atlas", "diff") {
		return "albedo"
	}
	if has("spec", "specular") {
		return "specular"
	}
	return "unknown"
}

func resolveUIDToBase(uid string, textures []*DownloadedTexture) string {
	if uid == "" {
		return ""
	}
	u := strings.ToLower(uid)
	for _, t := range textures {
		if t.UID != "" && strings.ToLower(t.UID) == u {
			return t.Name
		}
		for _, id := range t.ImageUIDs {
			if strings.ToLower(id) == u {
				return t.Name
			}
		}
		if strings.Contains(strings.ToLower(t.Name), u) {
			return t.Name
		}
	}
	return ""
}

func identityKey(name string) string {
	s := name
	if parts := strings.Split(s, "/"); len(parts) > 0 {
		s = parts[len(parts)-1]
	}
	s = regexp.MustCompile(`(?i)^[a-f0-9]{32}_`).ReplaceAllString(s, "")
	if i := strings.LastIndex(s, "."); i > 0 {
		s = s[:i]
	}
	s = regexp.MustCompile(`(?i)^MI_`).ReplaceAllString(s, "")
	s = regexp.MustCompile(`(?i)^T_`).ReplaceAllString(s, "")
	s = regexp.MustCompile(`(?i)^TX_`).ReplaceAllString(s, "")
	s = regexp.MustCompile(`(?i)_(d|n|orm|mrao|e|ao|s|m|an|normal|diffuse|albedo|emissive|glowmask|mask|opacity)$`).ReplaceAllString(s, "")
	s = regexp.MustCompile(`_\d$`).ReplaceAllString(s, "")
	s = strings.ToLower(s)
	s = regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(s, "_")
	s = strings.Trim(s, "_")
	return s
}

func findViewerMaterial(vm map[string]*ViewerMaterial, matName, geomName string) *ViewerMaterial {
	if len(vm) == 0 {
		return nil
	}
	if matName != "" {
		if m, ok := vm[matName]; ok {
			return m
		}
	}
	cand := []string{matName, geomName}
	for _, raw := range cand {
		id := identityKey(raw)
		if id == "" || id == "unnamed" {
			continue
		}
		for k, v := range vm {
			if identityKey(k) == id {
				return v
			}
		}
	}
	return nil
}

// --- resolved material for glTF ---

type ResolvedMaterial struct {
	Name            string
	Albedo          string
	Normal          string
	Metalness       string
	Emissive        string
	Occlusion       string
	Alpha           string
	BaseColor       [4]float64
	MetallicFactor  float64
	RoughnessFactor float64
	DoubleSided     bool
	AlphaMode       string
	AlphaCutoff     float64
	NormalFlipY     bool
	Transmission    bool
	Skip            bool
	TexCoordUnits   map[string]int
	Wraps           map[string]WrapMode
	UVTransforms    map[string]UVTransform
	UVUnits         []int
	RoleTexCoord    map[string]int
}

func buildResolvedMaterials(geoms []*ProcessedGeometry, vm map[string]*ViewerMaterial, textures []*DownloadedTexture) []*ResolvedMaterial {
	// global fallback by name classification
	type classSet struct{ albedo, normal, unknown []string }
	var cls classSet
	for _, t := range textures {
		c := classifyTextureName(t.Name)
		switch c {
		case "albedo":
			cls.albedo = append(cls.albedo, t.Name)
		case "normal":
			cls.normal = append(cls.normal, t.Name)
		case "unknown":
			cls.unknown = append(cls.unknown, t.Name)
		}
	}
	pick := func(xs []string) string {
		if len(xs) > 0 {
			return xs[0]
		}
		return ""
	}
	globalAlbedo := pick(cls.albedo)
	if globalAlbedo == "" {
		globalAlbedo = pick(cls.unknown)
	}

	out := make([]*ResolvedMaterial, 0, len(geoms))
	for _, g := range geoms {
		rm := &ResolvedMaterial{
			Name:            g.Name,
			BaseColor:       [4]float64{1, 1, 1, 1},
			RoughnessFactor: 0.9,
			DoubleSided:     true,
			AlphaMode:       "OPAQUE",
			NormalFlipY:     true,
			TexCoordUnits:   map[string]int{},
			Wraps:           map[string]WrapMode{},
			UVTransforms:    map[string]UVTransform{},
			UVUnits:         g.UVUnits,
			RoleTexCoord:    map[string]int{},
		}
		spec := findViewerMaterial(vm, g.MaterialName, g.Name)
		if spec == nil && len(vm) == 1 {
			for _, only := range vm {
				spec = only
			}
		}
		if spec != nil {
			rm.Name = spec.Name
			if spec.SkipMesh {
				rm.Skip = true
			}
			if spec.AlbedoUID == "" && spec.OpacityUID == "" && g.Mode == "TRIANGLES" {
				lname := strings.ToLower(g.MaterialName + " " + g.Name)
				if regexp.MustCompile(`hair|line|brow|lash`).MatchString(lname) {
					rm.Skip = true
				}
			}
			albedo := resolveUIDToBase(spec.AlbedoUID, textures)
			alpha := resolveUIDToBase(spec.OpacityUID, textures)
			usedOpacityAsAlbedo := albedo == "" && alpha != ""
			if usedOpacityAsAlbedo {
				albedo = alpha
			}
			metal := resolveUIDToBase(spec.MetalnessUID, textures)
			if metal != "" && classifyTextureName(metal) == "albedo" {
				metal = ""
			}
			metallicFactor := spec.MetallicFactor
			if spec.MetalnessUID != "" && metal == "" {
				metallicFactor = 0
			}
			rm.Albedo = albedo
			rm.Normal = resolveUIDToBase(spec.NormalUID, textures)
			rm.Metalness = metal
			if metal != "" {
				// Separate metalness/roughness maps are not packed to ORM here.
				rm.Metalness = ""
			}
			rm.Emissive = resolveUIDToBase(spec.EmitUID, textures)
			rm.Occlusion = resolveUIDToBase(spec.AOUID, textures)
			rm.Alpha = alpha
			rm.MetallicFactor = metallicFactor
			rm.RoughnessFactor = spec.RoughnessFactor
			rm.DoubleSided = spec.DoubleSided
			rm.NormalFlipY = spec.NormalFlipY
			rm.Transmission = spec.Transmission
			if usedOpacityAsAlbedo || albedo == "" {
				rm.BaseColor = spec.BaseColor
			} else {
				rm.BaseColor = [4]float64{1, 1, 1, 1}
			}
			if spec.Transmission {
				rm.AlphaMode = "OPAQUE"
				rm.DoubleSided = false
			} else if spec.OpacityEnable && strings.Contains(strings.ToLower(spec.OpacityType), "dither") {
				rm.AlphaMode = "BLEND"
			} else if spec.OpacityEnable && alpha != "" {
				ot := strings.ToLower(spec.OpacityType)
				switch {
				case strings.Contains(ot, "mask"), strings.Contains(ot, "cutout"):
					rm.AlphaMode = "MASK"
					rm.AlphaCutoff = 0.5
				case ot == "" || ot == "alphablend" || ot == "blend" || ot == "additive":
					rm.AlphaMode = "BLEND"
				default:
					rm.AlphaMode = "OPAQUE"
				}
			}
			// uv transforms & wraps for roles
			at := func(uid string) (WrapMode, bool) {
				if uid == "" {
					return WrapMode{}, false
				}
				w, ok := spec.Wraps[uid]
				return w, ok
			}
			if w, ok := at(spec.AlbedoUID); ok {
				rm.Wraps["albedo"] = w
			}
			if w, ok := at(spec.NormalUID); ok {
				rm.Wraps["normal"] = w
			}
			if w, ok := at(spec.EmitUID); ok {
				rm.Wraps["emissive"] = w
			}
			if w, ok := at(spec.AOUID); ok {
				rm.Wraps["occlusion"] = w
			}
			if t, ok := spec.UVTransforms[spec.AlbedoUID]; ok && spec.AlbedoUID != "" {
				rm.UVTransforms["albedo"] = t
			}
			if t, ok := spec.UVTransforms[spec.NormalUID]; ok && spec.NormalUID != "" {
				rm.UVTransforms["normal"] = t
			}
			unitIndex := func(uid string) int {
				if uid == "" {
					return 0
				}
				unit, ok := spec.TexCoordUnits[uid]
				if !ok {
					return 0
				}
				for i, u := range g.UVUnits {
					if u == unit {
						return i
					}
				}
				return 0
			}
			albedoUID := spec.AlbedoUID
			if usedOpacityAsAlbedo {
				albedoUID = spec.OpacityUID
			}
			rm.RoleTexCoord["albedo"] = unitIndex(albedoUID)
			rm.RoleTexCoord["normal"] = unitIndex(spec.NormalUID)
			rm.RoleTexCoord["emissive"] = unitIndex(spec.EmitUID)
			rm.RoleTexCoord["occlusion"] = unitIndex(spec.AOUID)
			out = append(out, rm)
			continue
		}
		// no viewer spec: use filename classification
		rm.Albedo = globalAlbedo
		rm.Normal = pick(cls.normal)
		if g.TextureFiles != nil {
			for _, ref := range g.TextureFiles {
				base := textureBasename(ref)
				found := false
				for _, t := range textures {
					if strings.EqualFold(t.Name, base) || strings.Contains(ref, t.UID) {
						found = true
						break
					}
				}
				if !found {
					continue
				}
				switch classifyTextureName(base) {
				case "normal":
					rm.Normal = base
				case "emissive":
					rm.Emissive = base
				case "occlusion":
					rm.Occlusion = base
				case "metalrough":
					// not bound as ORM
				default:
					rm.Albedo = base
				}
			}
		}
		out = append(out, rm)
	}
	return out
}

// --- glTF builder ---

type gltfBuilder struct {
	json       map[string]any
	bin        bytes.Buffer
	images     map[string]int
	textures   map[string]int
	matCache   map[string]int
	texByName  map[string]*DownloadedTexture
	extensions map[string]bool
}

func mimeFromBytes(b []byte) string {
	if len(b) >= 8 && b[0] == 0x89 && b[1] == 0x50 && b[2] == 0x4e && b[3] == 0x47 {
		return "image/png"
	}
	if len(b) >= 3 && b[0] == 0xff && b[1] == 0xd8 && b[2] == 0xff {
		return "image/jpeg"
	}
	if len(b) >= 12 && string(b[0:4]) == "RIFF" && string(b[8:12]) == "WEBP" {
		return "image/webp"
	}
	return "image/png"
}

func pad4(b []byte, fill byte) []byte {
	n := (len(b) + 3) / 4 * 4
	if n == len(b) {
		return b
	}
	out := make([]byte, n)
	for i := range out {
		out[i] = fill
	}
	copy(out, b)
	return out
}

func (b *gltfBuilder) addBufferView(data []byte, target int, byteStride int) int {
	padded := pad4(data, 0)
	offset := b.bin.Len()
	b.bin.Write(padded)
	bv := map[string]any{
		"buffer":     0,
		"byteOffset": offset,
		"byteLength": len(data),
	}
	if target != 0 {
		bv["target"] = target
	}
	if byteStride > 0 {
		bv["byteStride"] = byteStride
	}
	arr := b.json["bufferViews"].([]any)
	b.json["bufferViews"] = append(arr, bv)
	return len(arr)
}

func (b *gltfBuilder) addAccessorF32(data []float32, itemSize int, wantMinMax bool) int {
	buf := make([]byte, len(data)*4)
	for i, v := range data {
		binary.LittleEndian.PutUint32(buf[i*4:], math.Float32bits(v))
	}
	byteStride := 0
	if itemSize > 1 {
		byteStride = itemSize * 4
	}
	bv := b.addBufferView(buf, 34962, byteStride)
	count := len(data) / itemSize
	types := map[int]string{1: "SCALAR", 2: "VEC2", 3: "VEC3", 4: "VEC4", 16: "MAT4"}
	acc := map[string]any{
		"bufferView":    bv,
		"componentType": 5126,
		"count":         count,
		"type":          types[itemSize],
	}
	if wantMinMax {
		mins := make([]float64, itemSize)
		maxs := make([]float64, itemSize)
		for j := 0; j < itemSize; j++ {
			mins[j] = math.Inf(1)
			maxs[j] = math.Inf(-1)
		}
		for i := 0; i < count; i++ {
			for j := 0; j < itemSize; j++ {
				v := float64(data[i*itemSize+j])
				if v < mins[j] {
					mins[j] = v
				}
				if v > maxs[j] {
					maxs[j] = v
				}
			}
		}
		acc["min"] = mins
		acc["max"] = maxs
	}
	arr := b.json["accessors"].([]any)
	b.json["accessors"] = append(arr, acc)
	return len(arr)
}

func (b *gltfBuilder) addAccessorF32Anim(data []float32, itemSize int, wantMinMax bool) int {
	buf := make([]byte, len(data)*4)
	for i, v := range data {
		binary.LittleEndian.PutUint32(buf[i*4:], math.Float32bits(v))
	}
	bv := b.addBufferView(buf, 0, 0)
	count := len(data) / itemSize
	types := map[int]string{1: "SCALAR", 2: "VEC2", 3: "VEC3", 4: "VEC4"}
	acc := map[string]any{
		"bufferView":    bv,
		"componentType": 5126,
		"count":         count,
		"type":          types[itemSize],
	}
	if wantMinMax {
		mins := make([]float64, itemSize)
		maxs := make([]float64, itemSize)
		for j := 0; j < itemSize; j++ {
			mins[j] = math.Inf(1)
			maxs[j] = math.Inf(-1)
		}
		for i := 0; i < count; i++ {
			for j := 0; j < itemSize; j++ {
				v := float64(data[i*itemSize+j])
				if v < mins[j] {
					mins[j] = v
				}
				if v > maxs[j] {
					maxs[j] = v
				}
			}
		}
		acc["min"] = mins
		acc["max"] = maxs
	}
	arr := b.json["accessors"].([]any)
	b.json["accessors"] = append(arr, acc)
	return len(arr)
}

func (b *gltfBuilder) addAccessorU16(data []uint16, itemSize int) int {
	buf := make([]byte, len(data)*2)
	for i, v := range data {
		binary.LittleEndian.PutUint16(buf[i*2:], v)
	}
	bv := b.addBufferView(buf, 34962, 0)
	types := map[int]string{1: "SCALAR", 2: "VEC2", 3: "VEC3", 4: "VEC4"}
	acc := map[string]any{
		"bufferView":    bv,
		"componentType": 5123,
		"count":         len(data) / itemSize,
		"type":          types[itemSize],
	}
	arr := b.json["accessors"].([]any)
	b.json["accessors"] = append(arr, acc)
	return len(arr)
}

func (b *gltfBuilder) addAccessorMat4(data []float32) int {
	buf := make([]byte, len(data)*4)
	for i, v := range data {
		binary.LittleEndian.PutUint32(buf[i*4:], math.Float32bits(v))
	}
	bv := b.addBufferView(buf, 0, 0)
	acc := map[string]any{
		"bufferView":    bv,
		"componentType": 5126,
		"count":         len(data) / 16,
		"type":          "MAT4",
	}
	arr := b.json["accessors"].([]any)
	b.json["accessors"] = append(arr, acc)
	return len(arr)
}

func (b *gltfBuilder) addAccessorU32(data []uint32) int {
	buf := make([]byte, len(data)*4)
	for i, v := range data {
		binary.LittleEndian.PutUint32(buf[i*4:], v)
	}
	bv := b.addBufferView(buf, 34963, 0)
	acc := map[string]any{
		"bufferView":    bv,
		"componentType": 5125,
		"count":         len(data),
		"type":          "SCALAR",
	}
	arr := b.json["accessors"].([]any)
	b.json["accessors"] = append(arr, acc)
	return len(arr)
}

var glWrap = map[string]int{"REPEAT": 10497, "CLAMP_TO_EDGE": 33071, "MIRRORED_REPEAT": 33648}

func (b *gltfBuilder) addTextureByName(name string, flipNormal bool, wrap *WrapMode) int {
	if name == "" {
		return -1
	}
	tex := b.texByName[strings.ToLower(name)]
	if tex == nil {
		for k, t := range b.texByName {
			if strings.EqualFold(textureBasename(k), name) {
				tex = t
				break
			}
		}
	}
	if tex == nil {
		return -1
	}
	sampler := 10497<<16 | 10497
	wrapS, wrapT := 10497, 10497
	if wrap != nil {
		if v, ok := glWrap[wrap.WrapS]; ok {
			wrapS = v
		}
		if v, ok := glWrap[wrap.WrapT]; ok {
			wrapT = v
		}
		sampler = wrapS<<16 | wrapT
	}
	// allocate sampler if needed
	samplers := b.json["samplers"].([]any)
	samplerIdx := 0
	foundSampler := false
	for i, s := range samplers {
		sm := s.(map[string]any)
		if sm["wrapS"].(int) == wrapS && sm["wrapT"].(int) == wrapT {
			samplerIdx = i
			foundSampler = true
			break
		}
	}
	if !foundSampler {
		samplers = append(samplers, map[string]any{"magFilter": 9729, "minFilter": 9729, "wrapS": wrapS, "wrapT": wrapT})
		b.json["samplers"] = samplers
		samplerIdx = len(samplers) - 1
	}
	_ = sampler
	imgKey := strings.ToLower(tex.Name) + "|" + fmt.Sprintf("%v", flipNormal)
	imgIdx, ok := b.images[imgKey]
	if !ok {
		data := tex.Data
		if flipNormal && tex.NormalData != nil {
			data = tex.NormalData
		}
		mime := mimeFromBytes(data)
		bv := b.addBufferView(data, 0, 0)
		imgs := b.json["images"].([]any)
		b.json["images"] = append(imgs, map[string]any{
			"bufferView": bv,
			"mimeType":   mime,
			"name":       tex.Name,
		})
		imgIdx = len(imgs)
		b.images[imgKey] = imgIdx
	}
	texKey := imgKey + "|" + fmt.Sprintf("%d", samplerIdx)
	if ti, ok := b.textures[texKey]; ok {
		return ti
	}
	textures := b.json["textures"].([]any)
	b.json["textures"] = append(textures, map[string]any{
		"source":  imgIdx,
		"sampler": samplerIdx,
	})
	idx := len(textures)
	b.textures[texKey] = idx
	return idx
}

func (b *gltfBuilder) texInfo(role string, idx int, tc int, mat *ResolvedMaterial) map[string]any {
	info := map[string]any{"index": idx}
	if tc != 0 {
		info["texCoord"] = tc
	}
	if t, ok := mat.UVTransforms[role]; ok {
		ext := map[string]any{}
		if t.Offset[0] != 0 || t.Offset[1] != 0 {
			ext["offset"] = []float64{t.Offset[0], t.Offset[1]}
		}
		if t.Rotation != 0 {
			ext["rotation"] = t.Rotation
		}
		if t.Scale[0] != 1 || t.Scale[1] != 1 {
			ext["scale"] = []float64{t.Scale[0], t.Scale[1]}
		}
		if len(ext) > 0 {
			info["extensions"] = map[string]any{"KHR_texture_transform": ext}
			b.extensions["KHR_texture_transform"] = true
		}
	}
	return info
}

func (b *gltfBuilder) materialIndex(mat *ResolvedMaterial, geomUVUnits []int) int {
	key := fmt.Sprintf("a:%s|n:%s|m:%s|e:%s|o:%s|al:%s|bc:%v|mf:%v|rf:%v|ds:%v|am:%s|ac:%v|fl:%v|tr:%v|tc:%v",
		mat.Albedo, mat.Normal, mat.Metalness, mat.Emissive, mat.Occlusion, mat.Alpha,
		mat.BaseColor, mat.MetallicFactor, mat.RoughnessFactor, mat.DoubleSided, mat.AlphaMode, mat.AlphaCutoff, mat.NormalFlipY, mat.Transmission, mat.RoleTexCoord)
	if idx, ok := b.matCache[key]; ok {
		return idx
	}
	glmat := map[string]any{
		"name":        mat.Name,
		"doubleSided": mat.DoubleSided,
		"alphaMode":   mat.AlphaMode,
	}
	if mat.AlphaMode == "MASK" {
		glmat["alphaCutoff"] = mat.AlphaCutoff
	}
	pbr := map[string]any{
		"baseColorFactor": []float64{mat.BaseColor[0], mat.BaseColor[1], mat.BaseColor[2], mat.BaseColor[3]},
		"metallicFactor":  mat.MetallicFactor,
		"roughnessFactor": mat.RoughnessFactor,
	}
	if mat.Albedo != "" {
		if idx := b.addTextureByName(mat.Albedo, false, wrapFor(mat, "albedo")); idx >= 0 {
			pbr["baseColorTexture"] = b.texInfo("albedo", idx, mat.RoleTexCoord["albedo"], mat)
		}
	}
	if mat.Normal != "" {
		if idx := b.addTextureByName(mat.Normal, mat.NormalFlipY, wrapFor(mat, "normal")); idx >= 0 {
			glmat["normalTexture"] = b.texInfo("normal", idx, mat.RoleTexCoord["normal"], mat)
			glmat["normalTexture"].(map[string]any)["scale"] = 1
		}
	}
	if mat.Emissive != "" {
		if idx := b.addTextureByName(mat.Emissive, false, wrapFor(mat, "emissive")); idx >= 0 {
			glmat["emissiveTexture"] = b.texInfo("emissive", idx, mat.RoleTexCoord["emissive"], mat)
			glmat["emissiveFactor"] = []float64{1, 1, 1}
		}
	}
	if mat.Occlusion != "" {
		if idx := b.addTextureByName(mat.Occlusion, false, wrapFor(mat, "occlusion")); idx >= 0 {
			glmat["occlusionTexture"] = b.texInfo("occlusion", idx, mat.RoleTexCoord["occlusion"], mat)
			glmat["occlusionTexture"].(map[string]any)["strength"] = 1
		}
	}
	glmat["pbrMetallicRoughness"] = pbr
	if mat.Transmission {
		glmat["extensions"] = map[string]any{"KHR_materials_transmission": map[string]any{"transmissionFactor": 1}}
		b.extensions["KHR_materials_transmission"] = true
	}
	mats := b.json["materials"].([]any)
	b.json["materials"] = append(mats, glmat)
	idx := len(mats)
	b.matCache[key] = idx
	return idx
}

func wrapFor(mat *ResolvedMaterial, role string) *WrapMode {
	if w, ok := mat.Wraps[role]; ok {
		return &w
	}
	return nil
}

// BuildGLB converts processed geometries and materials into an embedded GLB.
func BuildGLB(geoms []*ProcessedGeometry, mats []*ResolvedMaterial, textures []*DownloadedTexture) ([]byte, map[string]any, error) {
	return BuildGLBScene(geoms, mats, textures, nil, nil, nil)
}

// BuildGLBScene exports meshes together with skeleton skins and animation clips.
func BuildGLBScene(geoms []*ProcessedGeometry, mats []*ResolvedMaterial, textures []*DownloadedTexture, skeletons []*Skeleton, poses []*PoseNode, clips []*AnimationClip) ([]byte, map[string]any, error) {
	b := &gltfBuilder{
		json: map[string]any{
			"asset":       map[string]any{"version": "2.0", "generator": "pengu-sketchfetch"},
			"scene":       0,
			"scenes":      []any{map[string]any{"nodes": []any{}}},
			"nodes":       []any{},
			"meshes":      []any{},
			"accessors":   []any{},
			"bufferViews": []any{},
			"buffers":     []any{},
			"materials":   []any{},
			"textures":    []any{},
			"images":      []any{},
			"samplers":    []any{map[string]any{"magFilter": 9729, "minFilter": 9729, "wrapS": 10497, "wrapT": 10497}},
		},
		images:     map[string]int{},
		textures:   map[string]int{},
		matCache:   map[string]int{},
		texByName:  map[string]*DownloadedTexture{},
		extensions: map[string]bool{},
	}
	boneNodeByName := map[string]int{}
	poseNodeByName := map[string]int{}
	for _, sk := range skeletons {
		sk.NodeByName = map[string]int{}
		for _, b := range sk.Bones {
			b.NodeIndex = -1
		}
	}
	// Create animated object transform nodes.
	for _, pn := range poses {
		if pn.Parent != nil {
			continue
		}
		container := map[string]any{
			"name":     "AnimatedGroup",
			"matrix":   mat4ToSlice(mat4Multiply(mat4FromAxis(pn.Axis), pn.ParentPlacement)),
			"children": []any{},
		}
		nodes := b.json["nodes"].([]any)
		b.json["nodes"] = append(nodes, container)
		pn.ContainerNode = len(nodes)
		poseNode := map[string]any{
			"name":        pn.Name,
			"translation": []float64{pn.Translation[0], pn.Translation[1], pn.Translation[2]},
			"rotation":    []float64{pn.Rotation[0], pn.Rotation[1], pn.Rotation[2], pn.Rotation[3]},
			"scale":       []float64{pn.Scale[0], pn.Scale[1], pn.Scale[2]},
			"children":    []any{},
		}
		nodes = b.json["nodes"].([]any)
		b.json["nodes"] = append(nodes, poseNode)
		pn.GLTFNode = len(nodes)
		b.json["nodes"].([]any)[pn.ContainerNode].(map[string]any)["children"] = []any{pn.GLTFNode}
		poseNodeByName[pn.Name] = pn.GLTFNode
		for _, alias := range pn.Aliases {
			if alias != "" {
				poseNodeByName[alias] = pn.GLTFNode
			}
		}
	}
	for _, pn := range poses {
		if pn.Parent == nil {
			continue
		}
		parentNode := b.json["nodes"].([]any)[pn.Parent.GLTFNode].(map[string]any)
		container := map[string]any{
			"name":     "AnimatedGroup",
			"matrix":   mat4ToSlice(pn.ParentPlacement),
			"children": []any{},
		}
		nodes := b.json["nodes"].([]any)
		b.json["nodes"] = append(nodes, container)
		pn.ContainerNode = len(nodes)
		parentNode["children"] = append(parentNode["children"].([]any), pn.ContainerNode)
		poseNode := map[string]any{
			"name":        pn.Name,
			"translation": []float64{pn.Translation[0], pn.Translation[1], pn.Translation[2]},
			"rotation":    []float64{pn.Rotation[0], pn.Rotation[1], pn.Rotation[2], pn.Rotation[3]},
			"scale":       []float64{pn.Scale[0], pn.Scale[1], pn.Scale[2]},
			"children":    []any{},
		}
		nodes = b.json["nodes"].([]any)
		b.json["nodes"] = append(nodes, poseNode)
		pn.GLTFNode = len(nodes)
		b.json["nodes"].([]any)[pn.ContainerNode].(map[string]any)["children"] = []any{pn.GLTFNode}
		poseNodeByName[pn.Name] = pn.GLTFNode
		for _, alias := range pn.Aliases {
			if alias != "" {
				poseNodeByName[alias] = pn.GLTFNode
			}
		}
	}
	for _, t := range textures {
		b.texByName[strings.ToLower(t.Name)] = t
	}
	// Create a container, skeleton node and joint nodes for every skeleton.
	for _, sk := range skeletons {
		P := mat4Multiply(mat4FromAxis(sk.Axis), sk.Placement)
		containerNode := map[string]any{
			"name":     "SkinnedModel",
			"matrix":   mat4ToSlice(P),
			"children": []any{},
		}
		nodes := b.json["nodes"].([]any)
		b.json["nodes"] = append(nodes, containerNode)
		sk.ContainerNode = len(nodes)
		rootNode := map[string]any{
			"name":     "Skeleton",
			"matrix":   mat4ToSlice(sk.CInv),
			"children": []any{},
		}
		nodes = b.json["nodes"].([]any)
		b.json["nodes"] = append(nodes, rootNode)
		sk.RootNode = len(nodes)
		containerNode["children"] = []any{sk.RootNode}
		for _, bone := range sk.Bones {
			bn := map[string]any{
				"name":        bone.Name,
				"translation": []float64{bone.Translation[0], bone.Translation[1], bone.Translation[2]},
				"rotation":    []float64{bone.Rotation[0], bone.Rotation[1], bone.Rotation[2], bone.Rotation[3]},
				"scale":       []float64{bone.Scale[0], bone.Scale[1], bone.Scale[2]},
				"children":    []any{},
			}
			nodes = b.json["nodes"].([]any)
			b.json["nodes"] = append(nodes, bn)
			bone.NodeIndex = len(nodes)
			sk.NodeByName[bone.Name] = bone.NodeIndex
			boneNodeByName[bone.Name] = bone.NodeIndex
		}
		for alias, bi := range sk.BoneByName {
			if bi >= 0 && bi < len(sk.Bones) {
				boneNodeByName[alias] = sk.Bones[bi].NodeIndex
			}
		}
		rootChildren := b.json["nodes"].([]any)[sk.RootNode].(map[string]any)["children"].([]any)
		for i, bone := range sk.Bones {
			if bone.Parent >= 0 {
				pn := b.json["nodes"].([]any)[sk.Bones[bone.Parent].NodeIndex].(map[string]any)
				pn["children"] = append(pn["children"].([]any), bone.NodeIndex)
			} else {
				rootChildren = append(rootChildren, bone.NodeIndex)
			}
			_ = i
		}
		b.json["nodes"].([]any)[sk.RootNode].(map[string]any)["children"] = rootChildren
		// Build the shared skin for this skeleton.
		joints := make([]any, 0, len(sk.Bones))
		ibm := make([]float32, 0, len(sk.Bones)*16)
		for _, bone := range sk.Bones {
			joints = append(joints, bone.NodeIndex)
			for _, v := range bone.IBM {
				ibm = append(ibm, float32(v))
			}
		}
		ibmAcc := b.addAccessorMat4(ibm)
		skins := []any{}
		if existing, ok := b.json["skins"].([]any); ok {
			skins = existing
		}
		skins = append(skins, map[string]any{
			"joints":              joints,
			"inverseBindMatrices": ibmAcc,
			"skeleton":            sk.RootNode,
		})
		b.json["skins"] = skins
		sk.SkinIndex = len(skins) - 1
	}

	meshCount := 0
	skipped := 0
	sceneNodes := []any{}
	seenSkinnedContainers := map[int]bool{}
	for gi, g := range geoms {
		var mat *ResolvedMaterial
		if gi < len(mats) {
			mat = mats[gi]
		}
		if mat == nil {
			mat = &ResolvedMaterial{Name: g.Name, BaseColor: [4]float64{1, 1, 1, 1}, RoughnessFactor: 0.9, DoubleSided: true, AlphaMode: "OPAQUE"}
		}
		if mat.Skip {
			skipped++
			continue
		}
		attrs := map[string]any{}
		var posAcc, normAcc, tanAcc int = -1, -1, -1
		uvAccs := map[int]int{}
		if pos := g.Attributes["POSITION"]; pos != nil {
			posAcc = b.addAccessorF32(pos.Data, pos.ItemSize, true)
			attrs["POSITION"] = posAcc
			_ = posAcc
		}
		if nrm := g.Attributes["NORMAL"]; nrm != nil {
			normAcc = b.addAccessorF32(nrm.Data, nrm.ItemSize, false)
			attrs["NORMAL"] = normAcc
		}
		if tan := g.Attributes["TANGENT"]; tan != nil {
			tanAcc = b.addAccessorF32(tan.Data, tan.ItemSize, false)
			attrs["TANGENT"] = tanAcc
		}
		_ = normAcc
		_ = tanAcc
		for k, a := range g.Attributes {
			if strings.HasPrefix(k, "TEXCOORD_") {
				u := tfoo(k)
				uvAccs[u] = b.addAccessorF32(a.Data, a.ItemSize, false)
				attrs[k] = uvAccs[u]
			}
		}
		if g.Skin != nil && g.Skin.Skeleton != nil {
			attrs["JOINTS_0"] = b.addAccessorU16(g.Skin.Joints, 4)
			attrs["WEIGHTS_0"] = b.addAccessorF32(g.Skin.Weights, 4, false)
		}
		var idxAcc int
		if len(g.Indices) > 0 {
			idxAcc = b.addAccessorU32(g.Indices)
		}
		prim := map[string]any{"attributes": attrs, "mode": 4}
		if len(g.Indices) > 0 {
			prim["indices"] = idxAcc
		}
		if g.Mode == "LINES" {
			prim["mode"] = 1
		} else if g.Mode == "POINTS" {
			prim["mode"] = 0
		}
		mi := b.materialIndex(mat, g.UVUnits)
		prim["material"] = mi
		meshIdx := len(b.json["meshes"].([]any))
		b.json["meshes"] = append(b.json["meshes"].([]any), map[string]any{
			"name":       g.Name,
			"primitives": []any{prim},
		})
		nodeIdx := len(b.json["nodes"].([]any))
		nodeObj := map[string]any{
			"name": g.Name,
			"mesh": meshIdx,
		}
		if g.Skin != nil && g.Skin.Skeleton != nil {
			sk := g.Skin.Skeleton
			nodeObj["skin"] = sk.SkinIndex
			b.json["nodes"] = append(b.json["nodes"].([]any), nodeObj)
			cc := b.json["nodes"].([]any)[sk.ContainerNode].(map[string]any)
			cc["children"] = append(cc["children"].([]any), nodeIdx)
			if !seenSkinnedContainers[sk.ContainerNode] {
				seenSkinnedContainers[sk.ContainerNode] = true
				sceneNodes = append(sceneNodes, sk.ContainerNode)
			}
		} else if g.Pose != nil {
			b.json["nodes"] = append(b.json["nodes"].([]any), nodeObj)
			pnode := b.json["nodes"].([]any)[g.Pose.GLTFNode].(map[string]any)
			pnode["children"] = append(pnode["children"].([]any), nodeIdx)
			if !seenSkinnedContainers[g.Pose.ContainerNode] {
				seenSkinnedContainers[g.Pose.ContainerNode] = true
				sceneNodes = append(sceneNodes, g.Pose.ContainerNode)
			}
		} else {
			b.json["nodes"] = append(b.json["nodes"].([]any), nodeObj)
			sceneNodes = append(sceneNodes, nodeIdx)
		}
		meshCount++
	}
	b.json["scenes"] = []any{map[string]any{"nodes": sceneNodes}}
	// Encode animation clips targeting the joint nodes above.
	if len(clips) > 0 {
		var glAnims []any
		for _, clip := range clips {
			var samplers []any
			var channels []any
			for _, ch := range clip.Channels {
				nodeIdx, ok := boneNodeByName[ch.BoneName]
				if !ok {
					nodeIdx, ok = poseNodeByName[ch.BoneName]
				}
				if !ok {
					continue
				}
				inAcc := b.addAccessorF32Anim(ch.Times, 1, true)
				vals := ch.Values
				if ch.Path == "rotation" {
					vals = append([]float32(nil), vals...)
					for i := 0; i+3 < len(vals); i += 4 {
						l := math.Sqrt(float64(vals[i]*vals[i] + vals[i+1]*vals[i+1] + vals[i+2]*vals[i+2] + vals[i+3]*vals[i+3]))
						if l > 1e-8 {
							vals[i] = float32(float64(vals[i]) / l)
							vals[i+1] = float32(float64(vals[i+1]) / l)
							vals[i+2] = float32(float64(vals[i+2]) / l)
							vals[i+3] = float32(float64(vals[i+3]) / l)
						}
					}
				}
				outAcc := b.addAccessorF32Anim(vals, ch.ItemSize, false)
				samplerIdx := len(samplers)
				samplers = append(samplers, map[string]any{
					"input":         inAcc,
					"output":        outAcc,
					"interpolation": "LINEAR",
				})
				channels = append(channels, map[string]any{
					"sampler": samplerIdx,
					"target": map[string]any{
						"node": nodeIdx,
						"path": ch.Path,
					},
				})
			}
			if len(channels) > 0 {
				glAnims = append(glAnims, map[string]any{
					"name":     clip.Name,
					"samplers": samplers,
					"channels": channels,
				})
			}
		}
		if len(glAnims) > 0 {
			b.json["animations"] = glAnims
		}
	}
	if len(b.extensions) > 0 {
		var used []string
		for k := range b.extensions {
			used = append(used, k)
		}
		b.json["extensionsUsed"] = used
	}
	b.json["buffers"] = []any{map[string]any{"byteLength": (b.bin.Len() + 3) / 4 * 4}}
	if meshCount == 0 {
		return nil, nil, errors.New("GLB has zero meshes")
	}
	glb := packGLB(b.json, b.bin.Bytes())
	animCount := 0
	if a, ok := b.json["animations"].([]any); ok {
		animCount = len(a)
	}
	stats := map[string]any{
		"meshes":     meshCount,
		"skipped":    skipped,
		"images":     len(b.json["images"].([]any)),
		"materials":  len(b.json["materials"].([]any)),
		"animations": animCount,
		"bytes":      len(glb),
	}
	return glb, stats, nil
}

func tfoo(k string) int {
	var n int
	fmt.Sscanf(k, "TEXCOORD_%d", &n)
	return n
}

func packGLB(jsonObj map[string]any, bin []byte) []byte {
	jsonBytes, _ := json.Marshal(jsonObj)
	jsonPadded := pad4(jsonBytes, 0x20)
	binPadded := pad4(bin, 0)
	total := 12 + 8 + len(jsonPadded) + 8 + len(binPadded)
	out := make([]byte, total)
	binary.LittleEndian.PutUint32(out[0:], 0x46546c67)
	binary.LittleEndian.PutUint32(out[4:], 2)
	binary.LittleEndian.PutUint32(out[8:], uint32(total))
	o := 12
	binary.LittleEndian.PutUint32(out[o:], uint32(len(jsonPadded)))
	binary.LittleEndian.PutUint32(out[o+4:], 0x4e4f534a)
	o += 8
	copy(out[o:], jsonPadded)
	o += len(jsonPadded)
	binary.LittleEndian.PutUint32(out[o:], uint32(len(binPadded)))
	binary.LittleEndian.PutUint32(out[o+4:], 0x004e4942)
	o += 8
	copy(out[o:], binPadded)
	return out
}

func mat4ToSlice(m Mat4) []float64 {
	out := make([]float64, 16)
	copy(out, m[:])
	return out
}
