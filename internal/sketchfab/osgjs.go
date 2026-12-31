package sketchfab

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
)

// --- generic JSON helpers ---

func asMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return nil
}

func asSlice(v any) []any {
	if s, ok := v.([]any); ok {
		return s
	}
	return nil
}

func asString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case nil:
		return ""
	default:
		return fmt.Sprintf("%v", x)
	}
}

func asFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err == nil {
			return f, true
		}
	case nil:
		return 0, false
	}
	return 0, false
}

func asInt(v any) (int, bool) {
	f, ok := asFloat(v)
	if !ok {
		return 0, false
	}
	return int(f), true
}

func firstKey(m map[string]any) string {
	for k := range m {
		return k
	}
	return ""
}

// --- Matrix helpers (column-major 4x4) ---

type Mat4 [16]float64

func identityMat4() Mat4 {
	return Mat4{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1}
}

func mat4FromSlice(v any) (Mat4, bool) {
	arr := asSlice(v)
	if len(arr) != 16 {
		return identityMat4(), false
	}
	var m Mat4
	for i := 0; i < 16; i++ {
		f, _ := asFloat(arr[i])
		m[i] = f
	}
	return m, true
}

func mat4Multiply(a, b Mat4) Mat4 {
	var out Mat4
	for c := 0; c < 4; c++ {
		for r := 0; r < 4; r++ {
			sum := 0.0
			for k := 0; k < 4; k++ {
				sum += a[k*4+r] * b[c*4+k]
			}
			out[c*4+r] = sum
		}
	}
	return out
}

func isIdentityMat4(m Mat4) bool {
	id := identityMat4()
	for i := 0; i < 16; i++ {
		if math.Abs(m[i]-id[i]) > 1e-9 {
			return false
		}
	}
	return true
}

func mat3FromMat4(m Mat4) [9]float64 {
	return [9]float64{m[0], m[1], m[2], m[4], m[5], m[6], m[8], m[9], m[10]}
}

func mat3Multiply(a, b [9]float64) [9]float64 {
	var out [9]float64
	for c := 0; c < 3; c++ {
		for r := 0; r < 3; r++ {
			sum := 0.0
			for k := 0; k < 3; k++ {
				sum += a[k*3+r] * b[c*3+k]
			}
			out[c*3+r] = sum
		}
	}
	return out
}

func mat3Transpose(m [9]float64) [9]float64 {
	return [9]float64{m[0], m[3], m[6], m[1], m[4], m[7], m[2], m[5], m[8]}
}

func normalMatrixFromMat4(m Mat4) [9]float64 {
	a := mat3FromMat4(m)
	det := a[0]*(a[4]*a[8]-a[5]*a[7]) - a[3]*(a[1]*a[8]-a[2]*a[7]) + a[6]*(a[1]*a[5]-a[2]*a[4])
	if math.IsNaN(det) || math.IsInf(det, 0) || math.Abs(det) < 1e-12 {
		return a
	}
	inv := [9]float64{
		(a[4]*a[8] - a[5]*a[7]) / det,
		(a[2]*a[7] - a[1]*a[8]) / det,
		(a[1]*a[5] - a[2]*a[4]) / det,
		(a[5]*a[6] - a[3]*a[8]) / det,
		(a[0]*a[8] - a[2]*a[6]) / det,
		(a[2]*a[3] - a[0]*a[5]) / det,
		(a[3]*a[7] - a[4]*a[6]) / det,
		(a[1]*a[6] - a[0]*a[7]) / det,
		(a[0]*a[4] - a[1]*a[3]) / det,
	}
	return mat3Transpose(inv)
}

var zupToYup = [9]float64{1, 0, 0, 0, 0, -1, 0, 1, 0}

func isAxisWrapper(m Mat4) bool {
	k := m[0]
	if !(k > 1e-9) || math.IsNaN(k) || math.IsInf(k, 0) {
		return false
	}
	eps := 1e-4 * math.Max(1, k)
	near := func(a, b float64) bool { return math.Abs(a-b) <= eps }
	if !near(m[12], 0) || !near(m[13], 0) || !near(m[14], 0) {
		return false
	}
	if !near(m[1], 0) || !near(m[2], 0) || !near(m[4], 0) || !near(m[8], 0) {
		return false
	}
	c := m[5]
	sn := m[6]
	if !near(m[10], c) || !near(m[9], -sn) {
		return false
	}
	if !near(math.Hypot(c, sn), k) {
		return false
	}
	return !(near(k, 1) && near(c, 1) && near(sn, 0))
}

func outermostMatrixNode(v any, depth int) map[string]any {
	if v == nil || depth > 40 {
		return nil
	}
	switch x := v.(type) {
	case []any:
		for _, item := range x {
			if hit := outermostMatrixNode(item, depth+1); hit != nil {
				return hit
			}
		}
	case map[string]any:
		for _, val := range x {
			if m := asMap(val); m != nil {
				if mat := asSlice(m["Matrix"]); len(mat) == 16 {
					return m
				}
			}
			if hit := outermostMatrixNode(val, depth+1); hit != nil {
				return hit
			}
		}
	}
	return nil
}

func axisRotationFor(doc map[string]any) ([9]float64, map[string]any) {
	node := outermostMatrixNode(doc, 0)
	var conv [9]float64 = [9]float64{1, 0, 0, 0, 1, 0, 0, 0, 1}
	if node != nil {
		if m, ok := mat4FromSlice(node["Matrix"]); ok && isAxisWrapper(m) {
			conv = mat3FromMat4(m)
			return mat3Multiply(zupToYup, conv), node
		}
	}
	return zupToYup, nil
}

// --- Binary array codecs ---

type intArray struct {
	vals   []int64
	floats []float32
	isFlt  bool
}

func readVarints(bin []byte, offset int, count int, signed bool) ([]int64, error) {
	if offset < 0 || offset > len(bin) {
		return nil, errors.New("varint offset out of range")
	}
	out := make([]int64, count)
	o := offset
	for i := 0; i < count; i++ {
		var s uint64
		var shift uint
		for {
			if o >= len(bin) {
				return nil, errors.New("varint stream overflow")
			}
			b := bin[o]
			o++
			s |= uint64(b&127) << shift
			shift += 7
			if b&128 == 0 {
				break
			}
		}
		v := int64(s)
		if signed {
			v = int64(s>>1) ^ -int64(s&1)
		}
		out[i] = v
	}
	return out, nil
}

func readTypedInts(bin []byte, offset, count int, typeName string) ([]int64, error) {
	size := 0
	switch typeName {
	case "Uint8Array":
		size = 1
	case "Uint16Array", "Int16Array":
		size = 2
	case "Uint32Array", "Int32Array":
		size = 4
	default:
		return nil, fmt.Errorf("unknown integer type: %s", typeName)
	}
	if offset < 0 || offset+size*count > len(bin) {
		return nil, fmt.Errorf("buffer slice out of range (%s offset=%d count=%d len=%d)", typeName, offset, count, len(bin))
	}
	out := make([]int64, count)
	for i := 0; i < count; i++ {
		p := offset + i*size
		switch typeName {
		case "Uint8Array":
			out[i] = int64(bin[p])
		case "Uint16Array":
			out[i] = int64(binary.LittleEndian.Uint16(bin[p:]))
		case "Int16Array":
			out[i] = int64(int16(binary.LittleEndian.Uint16(bin[p:])))
		case "Uint32Array":
			out[i] = int64(binary.LittleEndian.Uint32(bin[p:]))
		case "Int32Array":
			out[i] = int64(int32(binary.LittleEndian.Uint32(bin[p:])))
		}
	}
	return out, nil
}

func readFloatsRaw(bin []byte, offset, count int) ([]float32, error) {
	if offset < 0 || offset+4*count > len(bin) {
		return nil, fmt.Errorf("float slice out of range (offset=%d count=%d len=%d)", offset, count, len(bin))
	}
	out := make([]float32, count)
	for i := 0; i < count; i++ {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(bin[offset+4*i:]))
	}
	return out, nil
}

func readAttrArray(bin []byte, def map[string]any, typeName string, itemSize int) (*intArray, error) {
	offset, _ := asInt(def["Offset"])
	size, _ := asInt(def["Size"])
	became := size * itemSize
	if asString(def["Encoding"]) == "varint" {
		signed := !strings.HasPrefix(typeName, "U")
		vals, err := readVarints(bin, offset, became, signed)
		if err != nil {
			return nil, err
		}
		return &intArray{vals: vals}, nil
	}
	switch typeName {
	case "Float32Array":
		fl, err := readFloatsRaw(bin, offset, became)
		if err != nil {
			return nil, err
		}
		return &intArray{floats: fl, isFlt: true}, nil
	default:
		vals, err := readTypedInts(bin, offset, became, typeName)
		if err != nil {
			return nil, err
		}
		return &intArray{vals: vals}, nil
	}
}

func (a *intArray) asFloats() []float32 {
	if a.isFlt {
		return a.floats
	}
	out := make([]float32, len(a.vals))
	for i, v := range a.vals {
		out[i] = float32(v)
	}
	return out
}

func (a *intArray) asInts() []int64 {
	if !a.isFlt {
		return a.vals
	}
	out := make([]int64, len(a.floats))
	for i, v := range a.floats {
		out[i] = int64(v)
	}
	return out
}

// --- Geometry codecs ---

func deltaDecodeInPlace(arr []int64, start int) {
	if start < 0 || start >= len(arr) {
		return
	}
	prev := arr[start]
	for i := start + 1; i < len(arr); i++ {
		v := arr[i]
		prev = prev + ((v >> 1) ^ -(v & 1))
		arr[i] = prev
	}
}

func expectedRenumber(arr []int64, state *int64) {
	n := *state
	for i, v := range arr {
		o := n - v
		arr[i] = o
		if n <= o {
			n = o + 1
		}
	}
	*state = n
}

func triStripToTriangles(indices []int64) []uint32 {
	if len(indices) < 3 {
		return nil
	}
	out := make([]uint32, 0, len(indices))
	for i := 0; i+2 < len(indices); i++ {
		a, b, c := indices[i], indices[i+1], indices[i+2]
		if a == b || b == c || a == c {
			continue
		}
		if i%2 == 0 {
			out = append(out, uint32(a), uint32(b), uint32(c))
		} else {
			out = append(out, uint32(b), uint32(a), uint32(c))
		}
	}
	return out
}

func looseTrianglesToTriangles(indices []int64) []uint32 {
	var out []uint32
	for i := 0; i+2 < len(indices); i += 3 {
		a, b, c := indices[i], indices[i+1], indices[i+2]
		if a == b || b == c || a == c {
			continue
		}
		out = append(out, uint32(a), uint32(b), uint32(c))
	}
	return out
}

func implicitDecode(encoded, output []int64, startIdx int, useExpected bool) {
	if len(encoded) < 3 {
		return
	}
	r := encoded[2]
	maskLen := int(encoded[1])
	masks := encoded[3:]
	idx := startIdx
	padBits := maskLen*32 - len(output)
	for u := 0; u < maskLen; u++ {
		var c uint32
		if u < len(masks) {
			c = uint32(masks[u])
		}
		h := u * 32
		dStart := 0
		if u == maskLen-1 {
			dStart = padBits
		}
		if dStart < 0 {
			dStart = 0
		}
		for d := dStart; d < 32; d++ {
			if h < len(output) {
				if c&(1<<uint(31-d)) != 0 {
					if idx < len(encoded) {
						output[h] = encoded[idx]
					}
					idx++
				} else {
					output[h] = r
					if !useExpected {
						r++
					}
				}
			}
			h++
		}
	}
}

func parallelogramPredict(data []float32, itemSize int, stripIndices []int64) []float32 {
	vertCount := len(data) / itemSize
	visited := make([]bool, vertCount)
	okIdx := func(v int64) bool { return v >= 0 && int(v) < vertCount }
	if len(stripIndices) < 3 {
		return data
	}
	for i := 0; i < 3; i++ {
		if okIdx(stripIndices[i]) {
			visited[stripIndices[i]] = true
		}
	}
	numStrip := len(stripIndices) - 1
	for i := 2; i < numStrip; i++ {
		a, b, c, d := stripIndices[i-2], stripIndices[i-1], stripIndices[i], stripIndices[i+1]
		if !okIdx(d) || !okIdx(a) || !okIdx(b) || !okIdx(c) {
			continue
		}
		if !visited[d] {
			visited[d] = true
			ai, bi, ci, di := int(a)*itemSize, int(b)*itemSize, int(c)*itemSize, int(d)*itemSize
			for j := 0; j < itemSize; j++ {
				data[di+j] = data[di+j] + data[bi+j] + data[ci+j] - data[ai+j]
			}
		}
	}
	return data
}

func parallelogramPredictInts(data []int64, itemSize int, stripIndices []int64) []int64 {
	vertCount := len(data) / itemSize
	visited := make([]bool, vertCount)
	okIdx := func(v int64) bool { return v >= 0 && int(v) < vertCount }
	if len(stripIndices) < 3 {
		return data
	}
	for i := 0; i < 3; i++ {
		if okIdx(stripIndices[i]) {
			visited[stripIndices[i]] = true
		}
	}
	numStrip := len(stripIndices) - 1
	for i := 2; i < numStrip; i++ {
		a, b, c, d := stripIndices[i-2], stripIndices[i-1], stripIndices[i], stripIndices[i+1]
		if !okIdx(a) || !okIdx(b) || !okIdx(c) || !okIdx(d) {
			continue
		}
		if !visited[d] {
			visited[d] = true
			ai, bi, ci, di := int(a)*itemSize, int(b)*itemSize, int(c)*itemSize, int(d)*itemSize
			for j := 0; j < itemSize; j++ {
				data[di+j] = data[di+j] + data[bi+j] + data[ci+j] - data[ai+j]
			}
		}
	}
	return data
}

func dequantize(encoded []int64, bbl, h []float32, itemSize int) []float32 {
	count := len(encoded) / itemSize
	out := make([]float32, len(encoded))
	for i := 0; i < count; i++ {
		base := i * itemSize
		for j := 0; j < itemSize; j++ {
			if j < len(bbl) {
				out[base+j] = bbl[j] + float32(encoded[base+j])*h[j]
			}
		}
	}
	return out
}

func dequantizeFloats(encoded []float32, bbl, h []float32, itemSize int) []float32 {
	count := len(encoded) / itemSize
	out := make([]float32, len(encoded))
	for i := 0; i < count; i++ {
		base := i * itemSize
		for j := 0; j < itemSize; j++ {
			if j < len(bbl) {
				out[base+j] = bbl[j] + encoded[base+j]*h[j]
			}
		}
	}
	return out
}

func decodeSpherical(encoded []int64, output []float32, itemSize int, epsilon, nphi float64, hasThird bool) {
	if epsilon == 0 {
		epsilon = 0.25
	}
	if nphi == 0 {
		nphi = 720
	}
	const PI = 3.14159265359
	const HALF_ANGLE_STEP = 4.7938362584151635e-5
	cosEps := math.Cos(0.01745329251 * epsilon)
	dPhi := PI / (nphi - 1)
	dGamma := 1.57079632679 / (nphi - 1)
	stride := 2
	if hasThird {
		stride = 3
	}
	count := len(encoded) / stride
	for i := 0; i < count; i++ {
		outIdx := i * itemSize
		inIdx := i * stride
		S := encoded[inIdx]
		x := encoded[inIdx+1]
		if itemSize == 4 && !hasThird {
			if S&1024 != 0 {
				output[outIdx+3] = -1
			} else {
				output[outIdx+3] = 1
			}
			S &^= 1024
		}
		A0 := float64(S) * dPhi
		R := math.Cos(A0)
		w := math.Sin(A0)
		A1 := A0 + dGamma
		den := w * math.Sin(A1)
		if den < 1e-5 {
			den = 1e-5
		}
		E := (cosEps - R*math.Cos(A1)) / den
		if E > 1 {
			E = 1
		} else if E < -1 {
			E = -1
		}
		acosE := math.Acos(E)
		if acosE < 1e-5 {
			acosE = 1e-5
		}
		P := (6.28318530718 * float64(x)) / math.Ceil(PI/acosE)
		dx := w * math.Cos(P)
		dy := w * math.Sin(P)
		dz := R
		if hasThird {
			half := HALF_ANGLE_STEP * float64(encoded[inIdx+2])
			s := math.Sin(half)
			output[outIdx] = float32(s * dx)
			output[outIdx+1] = float32(s * dy)
			output[outIdx+2] = float32(s * dz)
			output[outIdx+3] = float32(math.Cos(half))
		} else {
			output[outIdx] = float32(dx)
			output[outIdx+1] = float32(dy)
			output[outIdx+2] = float32(dz)
		}
	}
}

// --- Processed mesh model ---

type GAttr struct {
	Data     []float32
	ItemSize int
	Count    int
}

type SkinData struct {
	Skeleton    *Skeleton
	Joints      []uint16
	Weights     []float32
	VertexCount int
}

type PoseNode struct {
	Name            string
	Aliases         []string
	Translation     [3]float64
	Rotation        [4]float64
	Scale           [3]float64
	ParentPlacement Mat4
	Axis            [9]float64
	Parent          *PoseNode
	ChildrenPoses   []*PoseNode
	GLTFNode        int
	ContainerNode   int
}

type ProcessedGeometry struct {
	Name         string
	Mode         string
	Attributes   map[string]*GAttr
	Indices      []uint32
	PointCount   int
	MaterialName string
	StateSet     string
	TextureFiles []string
	UVUnits      []int
	Skin         *SkinData
	Pose         *PoseNode
}

func (g *ProcessedGeometry) applyPlacement(m Mat4) {
	if isIdentityMat4(m) {
		return
	}
	nm := normalMatrixFromMat4(m)
	if pos := g.Attributes["POSITION"]; pos != nil && pos.ItemSize >= 3 {
		d := pos.Data
		for i := 0; i+2 < len(d); i += pos.ItemSize {
			x, y, z := float64(d[i]), float64(d[i+1]), float64(d[i+2])
			d[i] = float32(m[0]*x + m[4]*y + m[8]*z + m[12])
			d[i+1] = float32(m[1]*x + m[5]*y + m[9]*z + m[13])
			d[i+2] = float32(m[2]*x + m[6]*y + m[10]*z + m[14])
		}
	}
	for _, key := range []string{"NORMAL", "TANGENT"} {
		a := g.Attributes[key]
		if a == nil || a.ItemSize < 3 {
			continue
		}
		d := a.Data
		for i := 0; i+2 < len(d); i += a.ItemSize {
			x, y, z := float64(d[i]), float64(d[i+1]), float64(d[i+2])
			nx := nm[0]*x + nm[3]*y + nm[6]*z
			ny := nm[1]*x + nm[4]*y + nm[7]*z
			nz := nm[2]*x + nm[5]*y + nm[8]*z
			l := math.Hypot(nx, math.Hypot(ny, nz))
			if l > 1e-12 {
				nx /= l
				ny /= l
				nz /= l
			}
			d[i] = float32(nx)
			d[i+1] = float32(ny)
			d[i+2] = float32(nz)
		}
	}
}

func (g *ProcessedGeometry) applyAxisRotation(m [9]float64) {
	for _, key := range []string{"POSITION", "NORMAL", "TANGENT"} {
		a := g.Attributes[key]
		if a == nil || a.ItemSize < 3 {
			continue
		}
		isDirection := key != "POSITION"
		d := a.Data
		for i := 0; i+2 < len(d); i += a.ItemSize {
			x, y, z := float64(d[i]), float64(d[i+1]), float64(d[i+2])
			nx := m[0]*x + m[3]*y + m[6]*z
			ny := m[1]*x + m[4]*y + m[7]*z
			nz := m[2]*x + m[5]*y + m[8]*z
			if isDirection {
				l := math.Hypot(nx, math.Hypot(ny, nz))
				if l > 1e-12 {
					nx /= l
					ny /= l
					nz /= l
				}
			}
			d[i] = float32(nx)
			d[i+1] = float32(ny)
			d[i+2] = float32(nz)
		}
	}
}

func uvQuantBox(meta map[string]any, uvSuffix string) (bbl, h []float32, ok bool) {
	own := "uv_" + uvSuffix + "_"
	if _, has := meta[own+"bbl_x"]; has {
		bx, _ := asFloat(meta[own+"bbl_x"])
		by, _ := asFloat(meta[own+"bbl_y"])
		hx, _ := asFloat(meta[own+"h_x"])
		hy, _ := asFloat(meta[own+"h_y"])
		return []float32{float32(bx), float32(by)}, []float32{float32(hx), float32(hy)}, true
	}
	donor := -1
	for k := range meta {
		if strings.HasPrefix(k, "uv_") && strings.HasSuffix(k, "_bbl_x") {
			mid := k[3 : len(k)-len("_bbl_x")]
			if n, err := strconv.Atoi(mid); err == nil {
				if donor == -1 || n < donor {
					donor = n
				}
			}
		}
	}
	if donor == -1 {
		return nil, nil, false
	}
	p := fmt.Sprintf("uv_%d_", donor)
	bx, _ := asFloat(meta[p+"bbl_x"])
	by, _ := asFloat(meta[p+"bbl_y"])
	hx, _ := asFloat(meta[p+"h_x"])
	hy, _ := asFloat(meta[p+"h_y"])
	return []float32{float32(bx), float32(by)}, []float32{float32(hx), float32(hy)}, true
}

const (
	triDelta    = 1
	triExpected = 2
	triImplicit = 4
	triAttrFlag = 16
)

func processGeometry(geom map[string]any, polyBin, wireBin []byte, axis [9]float64, placement Mat4, skipAxis bool) (*ProcessedGeometry, error) {
	res := &ProcessedGeometry{
		Name:       asString(geom["Name"]),
		Mode:       "TRIANGLES",
		Attributes: map[string]*GAttr{},
	}
	if res.Name == "" {
		res.Name = "unnamed"
	}
	meta := map[string]any{}
	if udc := asMap(geom["UserDataContainer"]); udc != nil {
		for _, v := range asSlice(udc["Values"]) {
			vm := asMap(v)
			if vm == nil {
				continue
			}
			name := asString(vm["Name"])
			val := vm["Value"]
			if f, ok := asFloat(val); ok {
				meta[name] = f
			} else {
				meta[name] = asString(val)
			}
		}
	}
	metaInt := func(key string) int {
		if v, ok := meta[key]; ok {
			if f, ok2 := asFloat(v); ok2 {
				return int(f)
			}
		}
		return 0
	}

	triMode := metaInt("triangle_mode")
	attrFlags := metaInt("attributes")
	hasTriAttr := attrFlags&triAttrFlag != 0

	var triChunks [][]uint32
	var lineChunks [][]uint32
	var stripIndices []int64
	var expState int64 = 0
	if v, ok := meta["expectedState"]; ok {
		if f, ok2 := asFloat(v); ok2 {
			expState = int64(f)
		}
	}

	for _, primAny := range asSlice(geom["PrimitiveSetList"]) {
		prim := asMap(primAny)
		if prim == nil {
			continue
		}
		draw := asMap(prim[firstKey(prim)])
		if draw == nil {
			continue
		}
		if asString(draw["Mode"]) == "POINTS" {
			res.Mode = "POINTS"
			cnt, _ := asInt(draw["Count"])
			res.PointCount += cnt
			continue
		}
		idxInfo := asMap(draw["Indices"])
		if idxInfo == nil {
			continue
		}
		mode := asString(draw["Mode"])
		isLines := mode == "LINES"
		if !isLines && mode != "TRIANGLE_STRIP" && mode != "TRIANGLES" {
			continue
		}
		arrInfo := asMap(idxInfo["Array"])
		if arrInfo == nil {
			continue
		}
		arrType := firstKey(arrInfo)
		arrDef := asMap(arrInfo[arrType])
		isWireframe := strings.Contains(asString(arrDef["File"]), "wireframe")
		if isLines && isWireframe {
			continue
		}
		binSrc := polyBin
		if isWireframe {
			binSrc = wireBin
		}
		if binSrc == nil {
			continue
		}
		if isLines {
			res.Mode = "LINES"
			ia, err := readAttrArray(binSrc, arrDef, arrType, 1)
			if err != nil {
				return nil, err
			}
			vals := ia.asInts()
			u := make([]uint32, len(vals))
			for i, v := range vals {
				u[i] = uint32(v)
			}
			lineChunks = append(lineChunks, u)
			continue
		}
		isStrip := mode == "TRIANGLE_STRIP"
		ia, err := readAttrArray(binSrc, arrDef, arrType, 1)
		if err != nil {
			return nil, err
		}
		indices := append([]int64(nil), ia.asInts()...)
		if !hasTriAttr {
			if isStrip {
				stripIndices = indices
				triChunks = append(triChunks, triStripToTriangles(indices))
			} else {
				triChunks = append(triChunks, looseTrianglesToTriangles(indices))
			}
			continue
		}
		out := indices
		startIdx := 0
		if triMode&triImplicit != 0 && isStrip && len(indices) > 1 {
			startIdx = 3 + int(indices[1])
			outLen := int(indices[0])
			if outLen < 0 {
				outLen = 0
			}
			out = make([]int64, outLen)
		}
		if triMode&triDelta != 0 {
			deltaDecodeInPlace(indices, startIdx)
		}
		if triMode&triImplicit != 0 && isStrip {
			implicitDecode(indices, out, startIdx, triMode&triExpected != 0)
		}
		if triMode&triExpected != 0 {
			expectedRenumber(out, &expState)
		}
		if isStrip {
			stripIndices = out
			triChunks = append(triChunks, triStripToTriangles(out))
		} else {
			triChunks = append(triChunks, looseTrianglesToTriangles(out))
		}
	}

	if res.Mode == "LINES" {
		var merged []uint32
		for _, c := range lineChunks {
			merged = append(merged, c...)
		}
		res.Indices = merged
	}
	var triMerged []uint32
	for _, c := range triChunks {
		triMerged = append(triMerged, c...)
	}
	if len(triMerged) > 0 {
		res.Indices = triMerged
		res.Mode = "TRIANGLES"
	}
	if len(res.Indices) == 0 && res.Mode != "POINTS" {
		return res, nil
	}

	vaList := asMap(geom["VertexAttributeList"])
	uvUnitsMap := map[string]bool{}
	rawUV := map[string]*GAttr{}
	for attrName, attrAny := range vaList {
		attrDef := asMap(attrAny)
		if attrDef == nil {
			continue
		}
		arrInfo := asMap(attrDef["Array"])
		if arrInfo == nil {
			continue
		}
		arrType := firstKey(arrInfo)
		arrDef := asMap(arrInfo[arrType])
		isWireframe := strings.Contains(asString(arrDef["File"]), "wireframe")
		binSrc := polyBin
		if isWireframe {
			binSrc = wireBin
		}
		if binSrc == nil {
			continue
		}
		itemSize := 1
		if n, ok := asInt(attrDef["ItemSize"]); ok && n > 0 {
			itemSize = n
		}
		ia, err := readAttrArray(binSrc, arrDef, arrType, itemSize)
		if err != nil {
			return nil, err
		}
		count, _ := asInt(arrDef["Size"])

		switch {
		case attrName == "Vertex":
			vtxMode := metaInt("vertex_mode")
			dataFloat := ia.asFloats()
			dataInt := ia.asInts()
			if vtxMode&2 != 0 && stripIndices != nil {
				if ia.isFlt {
					dataFloat = parallelogramPredict(dataFloat, itemSize, stripIndices)
				} else {
					dataInt = parallelogramPredictInts(dataInt, itemSize, stripIndices)
				}
			}
			var finalData []float32
			if attrFlags&1 != 0 || vtxMode&1 != 0 {
				if _, has := meta["vtx_bbl_x"]; has {
					bbl := make([]float32, 0, itemSize)
					h := make([]float32, 0, itemSize)
					for _, ax := range []string{"x", "y", "z"} {
						if bv, ok := asFloat(meta["vtx_bbl_"+ax]); ok {
							bbl = append(bbl, float32(bv))
							hv, _ := asFloat(meta["vtx_h_"+ax])
							h = append(h, float32(hv))
						}
					}
					if ia.isFlt {
						finalData = dequantizeFloats(dataFloat, bbl, h, itemSize)
					} else {
						finalData = dequantize(dataInt, bbl, h, itemSize)
					}
				}
			}
			if finalData == nil {
				finalData = dataFloat
			}
			res.Attributes["POSITION"] = &GAttr{Data: finalData, ItemSize: itemSize, Count: count}
		case attrName == "Normal":
			if attrFlags&2 != 0 {
				eps, _ := asFloat(meta["epsilon"])
				nphi, _ := asFloat(meta["nphi"])
				out := make([]float32, count*3)
				decodeSpherical(ia.asInts(), out, 3, eps, nphi, false)
				res.Attributes["NORMAL"] = &GAttr{Data: out, ItemSize: 3, Count: count}
			} else {
				res.Attributes["NORMAL"] = &GAttr{Data: ia.asFloats(), ItemSize: itemSize, Count: count}
			}
		case attrName == "Tangent":
			if attrFlags&32 != 0 {
				eps, _ := asFloat(meta["epsilon"])
				nphi, _ := asFloat(meta["nphi"])
				out := make([]float32, count*4)
				decodeSpherical(ia.asInts(), out, 4, eps, nphi, false)
				res.Attributes["TANGENT"] = &GAttr{Data: out, ItemSize: 4, Count: count}
			}
		case strings.HasPrefix(attrName, "TexCoord"):
			uvSuffix := strings.TrimPrefix(attrName, "TexCoord")
			uvMode := metaInt("vertex_mode")
			if v, ok := meta["uv_"+uvSuffix+"_mode"]; ok {
				if f, ok2 := asFloat(v); ok2 {
					uvMode = int(f)
				}
			}
			dataFloat := ia.asFloats()
			dataInt := ia.asInts()
			if uvMode&2 != 0 && stripIndices != nil {
				if ia.isFlt {
					dataFloat = parallelogramPredict(dataFloat, itemSize, stripIndices)
				} else {
					dataInt = parallelogramPredictInts(dataInt, itemSize, stripIndices)
				}
			}
			var data []float32
			if bbl, h, ok := uvQuantBox(meta, uvSuffix); ok && (attrFlags&4 != 0 || uvMode&1 != 0) {
				if ia.isFlt {
					data = dequantizeFloats(dataFloat, bbl, h, itemSize)
				} else {
					data = dequantize(dataInt, bbl, h, itemSize)
				}
			} else {
				if ia.isFlt {
					data = dataFloat
				} else {
					data = make([]float32, len(dataInt))
					for i, v := range dataInt {
						data[i] = float32(v)
					}
				}
			}
			maxAbs := float32(0)
			for _, v := range data {
				if a := float32(math.Abs(float64(v))); a > maxAbs {
					maxAbs = a
				}
			}
			if maxAbs < 1e-6 {
				continue
			}
			rawUV[uvSuffix] = &GAttr{Data: data, ItemSize: itemSize, Count: count}
			uvUnitsMap[uvSuffix] = true
		case attrName == "Color":
			// Vertex colours are skipped: they are usually an engine tint, and
			// glTF multiplies them by the base colour texture.
		}
	}
	// map UV sets to continuous TEXCOORD_n in numeric unit order
	var suffixes []string
	for s := range uvUnitsMap {
		suffixes = append(suffixes, s)
	}
	sort.Slice(suffixes, func(i, j int) bool {
		a, _ := strconv.Atoi(suffixes[i])
		b, _ := strconv.Atoi(suffixes[j])
		return a < b
	})
	for idx, s := range suffixes {
		res.Attributes[fmt.Sprintf("TEXCOORD_%d", idx)] = rawUV[s]
		unit, _ := strconv.Atoi(s)
		res.UVUnits = append(res.UVUnits, unit)
	}

	if ss := asMap(geom["StateSet"]); ss != nil {
		if ssObj := asMap(ss["osg.StateSet"]); ssObj != nil {
			res.StateSet = asString(ssObj["Name"])
			for _, a := range asSlice(ssObj["AttributeList"]) {
				am := asMap(a)
				if am == nil {
					continue
				}
				if mat := asMap(am["osg.Material"]); mat != nil {
					if n := asString(mat["Name"]); n != "" {
						res.MaterialName = n
					}
				}
			}
			if res.MaterialName == "" {
				res.MaterialName = res.StateSet
			}
			for _, unit := range asSlice(ssObj["TextureAttributeList"]) {
				entries := asSlice(unit)
				if entries == nil {
					entries = []any{unit}
				}
				for _, entry := range entries {
					em := asMap(entry)
					if em == nil {
						continue
					}
					tex := asMap(em["osg.Texture"])
					if tex == nil {
						tex = asMap(em["osg.Texture2D"])
					}
					if tex != nil {
						if f := asString(tex["File"]); f != "" {
							res.TextureFiles = append(res.TextureFiles, f)
						}
					}
				}
			}
		}
	}

	res.applyPlacement(placement)
	if !skipAxis {
		res.applyAxisRotation(axis)
	}
	return res, nil
}

// --- Tree traversal, UID reference resolution ---

func buildUIDMap(v any, m map[int]map[string]any) {
	switch x := v.(type) {
	case map[string]any:
		if uidv, ok := x["UniqueID"]; ok && len(x) > 1 {
			if uid, ok2 := asInt(uidv); ok2 {
				m[uid] = x
			}
		}
		for _, val := range x {
			buildUIDMap(val, m)
		}
	case []any:
		for _, item := range x {
			buildUIDMap(item, m)
		}
	}
}

func resolveRefs(v any, m map[int]map[string]any) any {
	switch x := v.(type) {
	case map[string]any:
		if uidv, ok := x["UniqueID"]; ok && len(x) == 1 {
			if uid, ok2 := asInt(uidv); ok2 {
				if target, ok3 := m[uid]; ok3 {
					return target
				}
			}
			return x
		}
		for k, val := range x {
			x[k] = resolveRefs(val, m)
		}
	case []any:
		for i, val := range x {
			x[i] = resolveRefs(val, m)
		}
	}
	return v
}

func isWireframeGeom(geom map[string]any) bool {
	prims := asSlice(geom["PrimitiveSetList"])
	if len(prims) == 0 {
		return false
	}
	sawLines := false
	for _, p := range prims {
		pm := asMap(p)
		if pm == nil {
			continue
		}
		dt := asMap(pm[firstKey(pm)])
		if dt == nil || asString(dt["Mode"]) != "LINES" {
			continue
		}
		sawLines = true
		idx := asMap(dt["Indices"])
		if idx == nil {
			continue
		}
		arr := asMap(idx["Array"])
		if arr == nil {
			continue
		}
		def := asMap(arr[firstKey(arr)])
		if def == nil || !strings.Contains(asString(def["File"]), "wireframe") {
			return false
		}
	}
	return sawLines
}

type geometryCollector struct {
	polyBin   []byte
	wireBin   []byte
	axis      [9]float64
	axisPtr   map[string]any
	seen      map[int]bool
	out       []*ProcessedGeometry
	skeletons []*Skeleton
	poses     []*PoseNode
}

type SceneData struct {
	Geometries []*ProcessedGeometry
	Skeletons  []*Skeleton
	Poses      []*PoseNode
	Doc        map[string]any
}

func containsSkeletonOrRig(v any) bool {
	switch x := v.(type) {
	case []any:
		for _, item := range x {
			if containsSkeletonOrRig(item) {
				return true
			}
		}
	case map[string]any:
		if _, ok := x["osgAnimation.Skeleton"]; ok {
			return true
		}
		if _, ok := x["osgAnimation.RigGeometry"]; ok {
			return true
		}
		for _, val := range x {
			if containsSkeletonOrRig(val) {
				return true
			}
		}
	}
	return false
}

func animatedMatrixNode(x map[string]any) (string, bool) {
	cbs := asSlice(x["UpdateCallbacks"])
	for _, cbAny := range cbs {
		cb := asMap(cbAny)
		if cb == nil {
			continue
		}
		if umt := asMap(cb["osgAnimation.UpdateMatrixTransform"]); umt != nil {
			return asString(umt["Name"]), true
		}
	}
	return "", false
}

func (c *geometryCollector) collectPoseChildren(v any, depth int, acc Mat4, parentPose *PoseNode, topPose *PoseNode) {
	if v == nil || depth > 60 {
		return
	}
	switch x := v.(type) {
	case []any:
		for _, item := range x {
			c.collectPoseChildren(item, depth+1, acc, parentPose, topPose)
		}
	case map[string]any:
		if alias, ok := animatedMatrixNode(x); ok {
			local, _ := mat4FromSlice(x["Matrix"])
			if local == (Mat4{}) {
				local = identityMat4()
			}
			t, q, sc := decomposeMat4(local)
			pn := &PoseNode{
				Name:            asString(x["Name"]),
				Aliases:         []string{alias},
				Translation:     t,
				Rotation:        q,
				Scale:           sc,
				ParentPlacement: mat4Multiply(acc, mat4Inverse(local)),
				Axis:            c.axis,
				Parent:          parentPose,
			}
			if pn.Name == "" {
				pn.Name = alias
			}
			c.poses = append(c.poses, pn)
			if parentPose != nil {
				parentPose.ChildrenPoses = append(parentPose.ChildrenPoses, pn)
			}
			c.collectPoseChildren(x["Children"], depth+1, identityMat4(), pn, pn)
			return
		}
		if rig := asMap(x["osgAnimation.RigGeometry"]); rig != nil {
			return
		}
		if g := asMap(x["osg.Geometry"]); g != nil {
			c.acceptPoseGeometry(g, acc, topPose)
		}
		for _, val := range x {
			acc2 := acc
			if vm := asMap(val); vm != nil {
				if mat, ok := mat4FromSlice(vm["Matrix"]); ok {
					acc2 = mat4Multiply(acc, mat)
				}
			}
			c.collectPoseChildren(val, depth+1, acc2, parentPose, topPose)
		}
	}
}

func (c *geometryCollector) acceptPoseGeometry(geom map[string]any, local Mat4, pose *PoseNode) {
	if geom == nil || isWireframeGeom(geom) {
		return
	}
	if uidv, ok := geom["UniqueID"]; ok {
		if uid, ok2 := asInt(uidv); ok2 {
			if c.seen[uid] {
				return
			}
			c.seen[uid] = true
		}
	}
	res, err := processGeometry(geom, c.polyBin, c.wireBin, c.axis, local, true)
	if err != nil {
		return
	}
	if (len(res.Indices) > 0 || res.Mode == "POINTS") && res.Attributes["POSITION"] != nil {
		res.Pose = pose
		c.out = append(c.out, res)
	}
}

func (c *geometryCollector) walk(v any, depth int, acc Mat4, skel *Skeleton) {
	if v == nil || depth > 60 {
		return
	}
	switch x := v.(type) {
	case []any:
		for _, item := range x {
			c.walk(item, depth+1, acc, skel)
		}
	case map[string]any:
		if alias, ok := animatedMatrixNode(x); ok && len(asSlice(x["Children"])) > 0 && !containsSkeletonOrRig(x) {
			local, _ := mat4FromSlice(x["Matrix"])
			if local == (Mat4{}) {
				local = identityMat4()
			}
			t, q, sc := decomposeMat4(local)
			pn := &PoseNode{
				Name:            asString(x["Name"]),
				Aliases:         []string{alias},
				Translation:     t,
				Rotation:        q,
				Scale:           sc,
				ParentPlacement: mat4Multiply(acc, mat4Inverse(local)),
				Axis:            c.axis,
			}
			if pn.Name == "" {
				pn.Name = alias
			}
			c.poses = append(c.poses, pn)
			c.collectPoseChildren(x["Children"], 0, identityMat4(), pn, pn)
			return
		}
		if skAny, ok := x["osgAnimation.Skeleton"]; ok {
			if skMap := asMap(skAny); skMap != nil {
				sk := parseSkeleton(skMap, acc)
				sk.Axis = c.axis
				c.skeletons = append(c.skeletons, sk)
				skel = sk
			}
		}
		if rigAny, ok := x["osgAnimation.RigGeometry"]; ok {
			if rig := asMap(rigAny); rig != nil {
				c.acceptRig(rig, acc, skel)
				return
			}
		}
		if g := asMap(x["osg.Geometry"]); g != nil {
			c.accept(g, acc)
		}
		for _, val := range x {
			acc2 := acc
			if vm := asMap(val); vm != nil {
				if mat, ok := mat4FromSlice(vm["Matrix"]); ok && (c.axisPtr == nil || reflect.ValueOf(vm).Pointer() != reflect.ValueOf(c.axisPtr).Pointer()) {
					acc2 = mat4Multiply(acc, mat)
				}
			}
			c.walk(val, depth+1, acc2, skel)
		}
	}
}

func (c *geometryCollector) accept(geom map[string]any, acc Mat4) {
	if geom == nil || isWireframeGeom(geom) {
		return
	}
	if uidv, ok := geom["UniqueID"]; ok {
		if uid, ok2 := asInt(uidv); ok2 {
			if c.seen[uid] {
				return
			}
			c.seen[uid] = true
		}
	}
	res, err := processGeometry(geom, c.polyBin, c.wireBin, c.axis, acc, false)
	if err != nil {
		return
	}
	if (len(res.Indices) > 0 || res.Mode == "POINTS") && res.Attributes["POSITION"] != nil {
		c.out = append(c.out, res)
	}
}

func (c *geometryCollector) acceptRig(rig map[string]any, acc Mat4, skel *Skeleton) {
	if rig == nil || skel == nil {
		return
	}
	srcWrap := asMap(rig["SourceGeometry"])
	if srcWrap == nil {
		return
	}
	src := asMap(srcWrap["osg.Geometry"])
	if src == nil {
		return
	}
	if uidv, ok := src["UniqueID"]; ok {
		if uid, ok2 := asInt(uidv); ok2 {
			if c.seen[uid] {
				return
			}
			c.seen[uid] = true
		}
	}
	res, err := processGeometry(src, c.polyBin, c.wireBin, c.axis, identityMat4(), true)
	if err != nil {
		return
	}
	if (len(res.Indices) == 0 && res.Mode != "POINTS") || res.Attributes["POSITION"] == nil {
		return
	}
	verts := res.Attributes["POSITION"].Count
	if verts == 0 {
		verts = len(res.Attributes["POSITION"].Data) / res.Attributes["POSITION"].ItemSize
	}
	vb := asMap(rig["VertexAttributeList"])
	bonesAttr := asMap(vb["Bones"])
	weightsAttr := asMap(vb["Weights"])
	if bonesAttr == nil || weightsAttr == nil {
		return
	}
	boneArr := asMap(bonesAttr["Array"])
	weightArr := asMap(weightsAttr["Array"])
	if boneArr == nil || weightArr == nil {
		return
	}
	boneType := firstKey(boneArr)
	weightType := firstKey(weightArr)
	boneItemSize := 4
	if n, ok := asInt(bonesAttr["ItemSize"]); ok && n > 0 {
		boneItemSize = n
	}
	weightItemSize := 4
	if n, ok := asInt(weightsAttr["ItemSize"]); ok && n > 0 {
		weightItemSize = n
	}
	boneIA, err := readAttrArray(c.polyBin, asMap(boneArr[boneType]), boneType, boneItemSize)
	if err != nil {
		return
	}
	weightIA, err := readAttrArray(c.polyBin, asMap(weightArr[weightType]), weightType, weightItemSize)
	if err != nil {
		return
	}
	boneVals := boneIA.asInts()
	weightVals := weightIA.asFloats()
	count := verts
	if len(boneVals)/boneItemSize < count {
		count = len(boneVals) / boneItemSize
	}
	if len(weightVals)/weightItemSize < count {
		count = len(weightVals) / weightItemSize
	}
	if count == 0 {
		return
	}
	boneMap := asMap(rig["BoneMap"])
	rev := map[int]string{}
	for name, iv := range boneMap {
		if idx, ok := asInt(iv); ok {
			rev[idx] = name
		}
	}
	joints := make([]uint16, count*4)
	weights := make([]float32, count*4)
	for i := 0; i < count; i++ {
		sum := float32(0)
		for j := 0; j < 4; j++ {
			rawIdx := 0
			if i*boneItemSize+j < len(boneVals) {
				rawIdx = int(boneVals[i*boneItemSize+j])
			}
			if boneItemSize > 4 {
				rawIdx = int(boneVals[i*boneItemSize+j])
			}
			joint := uint16(0)
			if name, ok := rev[rawIdx]; ok {
				if ji, ok2 := skel.BoneByName[name]; ok2 {
					joint = uint16(ji)
				}
			}
			w := float32(0)
			if weightItemSize == 4 && i*weightItemSize+j < len(weightVals) {
				w = weightVals[i*weightItemSize+j]
			} else if weightItemSize == 1 {
				w = weightVals[i]
			}
			if w < 0 || math.IsNaN(float64(w)) {
				w = 0
			}
			joints[i*4+j] = joint
			weights[i*4+j] = w
			sum += w
		}
		if sum <= 0 {
			joints[i*4] = 0
			weights[i*4] = 1
			weights[i*4+1], weights[i*4+2], weights[i*4+3] = 0, 0, 0
		} else if math.Abs(float64(sum)-1) > 1e-4 {
			for j := 0; j < 4; j++ {
				weights[i*4+j] /= sum
			}
		}
	}
	res.Skin = &SkinData{Skeleton: skel, Joints: joints, Weights: weights, VertexCount: count}
	c.out = append(c.out, res)
}

// CollectSceneData flattens drawable meshes, skeletons and rigs from the scene.
func CollectSceneData(doc map[string]any, polyBin, wireBin []byte, axis [9]float64, axisNode map[string]any) (*SceneData, error) {
	uidMap := map[int]map[string]any{}
	buildUIDMap(doc, uidMap)
	resolved := resolveRefs(doc, uidMap)
	doc2, ok := resolved.(map[string]any)
	if !ok {
		return nil, errors.New("osgjs root is not an object")
	}
	c := &geometryCollector{
		polyBin: polyBin,
		wireBin: wireBin,
		axis:    axis,
		axisPtr: axisNode,
		seen:    map[int]bool{},
	}
	c.walk(doc2, 0, identityMat4(), nil)
	if len(c.out) == 0 {
		return nil, errors.New("no triangle geometries found in osgjs")
	}
	return &SceneData{Geometries: c.out, Skeletons: c.skeletons, Poses: c.poses, Doc: doc2}, nil
}

// CollectGeometries flattens every drawable mesh in the osgjs scene.
func CollectGeometries(doc map[string]any, polyBin, wireBin []byte, axis [9]float64, axisNode map[string]any) ([]*ProcessedGeometry, error) {
	sd, err := CollectSceneData(doc, polyBin, wireBin, axis, axisNode)
	if err != nil {
		return nil, err
	}
	return sd.Geometries, nil
}
