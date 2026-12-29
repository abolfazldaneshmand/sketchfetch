package sketchfab

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	"image/png"
	"math"
	"regexp"
	"strings"
	"sync"
)

// DownloadedTexture is one texture set resolved to a concrete image file.
type DownloadedTexture struct {
	UID         string
	ImageUIDs   []string
	Name        string // sanitized basename with extension
	Original    string
	Width       int
	Height      int
	Data        []byte
	Descrambled bool
	PK          *int
	// NormalData is the glTF-convention (green flipped) copy for normal maps.
	NormalData []byte
}

func sanitizeFilename(s string) string {
	re := regexp.MustCompile(`[^\w.\-]+`)
	out := re.ReplaceAllString(s, "_")
	if out == "" {
		out = "file"
	}
	return out
}

func textureBasename(p string) string {
	parts := strings.Split(p, "/")
	base := parts[len(parts)-1]
	re := regexp.MustCompile(`(?i)^[a-f0-9]{32}_`)
	return re.ReplaceAllString(base, "")
}

func imageExt(name, urlPath string) string {
	reExt := regexp.MustCompile(`(?i)\.(png|jpe?g|webp|gif)$`)
	if m := reExt.FindString(name); m != "" {
		return strings.ReplaceAll(strings.ToLower(m), ".jpeg", ".jpg")
	}
	if m := reExt.FindString(urlPath); m != "" {
		return strings.ReplaceAll(strings.ToLower(m), ".jpeg", ".jpg")
	}
	if strings.Contains(strings.ToLower(urlPath), ".png") {
		return ".png"
	}
	return ".jpg"
}

func isPowerOfTwo(n int) bool { return n > 0 && n&(n-1) == 0 }

func readPK(tex *TextureSet, im *TextureImage) *int {
	if im != nil && im.PK != nil {
		return im.PK
	}
	if tex != nil {
		return tex.PK
	}
	return nil
}

func isDescramblable(im *TextureImage, texPK *int) bool {
	pk := im.PK
	if pk == nil {
		pk = texPK
	}
	if pk == nil {
		return true
	}
	w, h := im.Width, im.Height
	if w == 0 || h == 0 {
		return true
	}
	return isPowerOfTwo(w) && isPowerOfTwo(h)
}

func imageEdge(im *TextureImage) int {
	if im.Width > im.Height {
		return im.Width
	}
	return im.Height
}

func scoreImage(im *TextureImage) float64 {
	area := float64(im.Width) * float64(im.Height)
	url := strings.ToLower(im.URL)
	isPng := strings.HasSuffix(url, ".png")
	if im.Options != nil {
		if _, hasQuality := im.Options["quality"]; !hasQuality {
			isPng = true
		}
	}
	score := area * 10
	if isPng {
		score += 5
	}
	size := im.Size
	if size > 1000000000 {
		size = 1000000000
	}
	score += float64(size) / 1e12
	return score
}

func pickBestImage(images []TextureImage, maxEdge int, texPK *int) *TextureImage {
	if len(images) == 0 {
		return nil
	}
	edge := 0
	if maxEdge == 2048 || maxEdge == 4096 {
		edge = maxEdge
	}
	var usable []TextureImage
	for _, im := range images {
		if im.Width > 0 && im.Height > 0 && (im.Width < 32 || im.Height < 32) {
			continue
		}
		usable = append(usable, im)
	}
	pool := usable
	if len(pool) == 0 {
		pool = images
	}
	var decodable []TextureImage
	for _, im := range pool {
		if isDescramblable(&im, texPK) {
			decodable = append(decodable, im)
		}
	}
	if len(decodable) > 0 {
		pool = decodable
	}
	pickBest := func(cands []TextureImage) *TextureImage {
		var best *TextureImage
		bestScore := -1.0
		for i := range cands {
			s := scoreImage(&cands[i])
			if best == nil || s > bestScore {
				best = &cands[i]
				bestScore = s
			}
		}
		return best
	}
	if edge == 0 {
		return pickBest(pool)
	}
	var atMost []TextureImage
	for _, im := range pool {
		if imageEdge(&im) <= edge {
			atMost = append(atMost, im)
		}
	}
	if len(atMost) > 0 {
		return pickBest(atMost)
	}
	var nearest *TextureImage
	for _, im := range pool {
		if imageEdge(&im) == 0 {
			continue
		}
		if nearest == nil || imageEdge(&im) < imageEdge(nearest) {
			cp := im
			nearest = &cp
		}
	}
	return nearest
}

// DownloadTextures fetches every texture set's best image, descrambling those
// protected with a pk key.
func DownloadTextures(uid string, sets []TextureSet, maxEdge int, concurrency int, logf func(string, ...any)) ([]*DownloadedTexture, error) {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	if concurrency < 1 {
		concurrency = 3
	}
	type planEntry struct {
		tex   *TextureSet
		best  *TextureImage
		base  string
		pk    *int
		index int
	}
	usedNames := map[string]bool{}
	var plan []*planEntry
	for i := range sets {
		tex := &sets[i]
		best := pickBestImage(tex.Images, maxEdge, tex.PK)
		if best == nil || best.URL == "" {
			continue
		}
		base := sanitizeFilename(tex.Name)
		if base == "" {
			base = fmt.Sprintf("texture_%d", i+1)
		}
		urlPath := strings.Split(best.URL, "?")[0]
		ext := imageExt(base, urlPath)
		if !regexp.MustCompile(`(?i)\.(png|jpe?g|webp|gif)$`).MatchString(base) {
			base += ext
		}
		lower := strings.ToLower(base)
		if usedNames[lower] {
			stem := base
			if ext != "" && strings.HasSuffix(strings.ToLower(base), ext) {
				stem = base[:len(base)-len(ext)]
			}
			tu := strings.ToLower(tex.UID)
			if len(tu) > 8 {
				tu = tu[:8]
			}
			if tu == "" {
				tu = fmt.Sprintf("%d", i+1)
			}
			base = stem + "_" + tu + ext
		}
		usedNames[strings.ToLower(base)] = true
		plan = append(plan, &planEntry{tex: tex, best: best, base: base, pk: readPK(tex, best), index: i})
	}

	results := make([]*DownloadedTexture, len(plan))
	var wg sync.WaitGroup
	var mu sync.Mutex
	sem := make(chan struct{}, concurrency)
	var firstErr error
	for i, entry := range plan {
		wg.Add(1)
		go func(i int, e *planEntry) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			raw, err := DownloadBytes(e.best.URL)
			if err != nil {
				mu.Lock()
				if firstErr == nil {
					firstErr = err
				}
				mu.Unlock()
				return
			}
			if len(raw) < 32 {
				return
			}
			isPNG := raw[0] == 0x89 && raw[1] == 0x50 && raw[2] == 0x4e && raw[3] == 0x47
			isJPG := raw[0] == 0xff && raw[1] == 0xd8
			isWebp := len(raw) > 11 && string(raw[0:4]) == "RIFF" && string(raw[8:12]) == "WEBP"
			if !isPNG && !isJPG && !isWebp {
				logf("skip non-image: %s", e.base)
				return
			}
			descrambled := false
			if e.pk != nil && e.best.Width >= 64 && e.best.Height >= 64 {
				if out, derr := DescrambleImage(raw, int64(*e.pk)); derr == nil && len(out) > 64 {
					raw = out
					descrambled = true
					logf("descrambled %s (pk=%d)", e.base, *e.pk)
				} else if derr != nil {
					logf("descramble failed for %s: %v", e.base, derr)
				}
			}
			imgUIDs := []string{strings.ToLower(e.tex.UID)}
			seenUID := map[string]bool{imgUIDs[0]: true}
			addUID := func(id string) {
				id = strings.ToLower(id)
				if regexp.MustCompile(`^[a-f0-9]{32}$`).MatchString(id) && !seenUID[id] {
					seenUID[id] = true
					imgUIDs = append(imgUIDs, id)
				}
			}
			for _, im := range e.tex.Images {
				addUID(im.UID)
				fn := ""
				if p := strings.Split(strings.Split(im.URL, "?")[0], "/"); len(p) > 0 {
					fn = p[len(p)-1]
				}
				if fn != "" {
					addUID(regexp.MustCompile(`(?i)\.(png|jpe?g|webp|gif)$`).ReplaceAllString(fn, ""))
				}
			}
			w, h := e.best.Width, e.best.Height
			if w == 0 || h == 0 {
				if cfg, _, cerr := image.DecodeConfig(bytes.NewReader(raw)); cerr == nil {
					w, h = cfg.Width, cfg.Height
				}
			}
			dt := &DownloadedTexture{
				UID:         e.tex.UID,
				ImageUIDs:   imgUIDs,
				Name:        e.base,
				Original:    e.tex.Name,
				Width:       w,
				Height:      h,
				Data:        raw,
				Descrambled: descrambled,
				PK:          e.pk,
			}
			results[i] = dt
			logf("texture %s (%dx%d)", e.base, w, h)
		}(i, entry)
	}
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	var out []*DownloadedTexture
	for _, r := range results {
		if r != nil {
			out = append(out, r)
		}
	}
	return out, nil
}

// --- Descrambler: port of Sketchfab's texture-protection shader (pv=1) ---

func jsTrunc(f float64) int64 { return int64(f) }

func modI(i, u int) int {
	if u == 0 {
		return 0
	}
	q := i / u
	if i < 0 && i%u != 0 {
		q--
	}
	return i - q*u
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func f3(y, t, f int) int {
	x := minInt(y, t)
	n := maxInt(y, t)
	if f < x {
		return int((int64(f) * int64(f+1)) / 2)
	}
	if f < n {
		return int(int64(x*(x+1))/2) + x*(f-x)
	}
	r := f - n
	return int(int64(x*(x+1))/2) + x*(n-x) + (x-1)*r - int((int64(r-1)*int64(r))/2)
}

func i3(y, t, xx, xy int) int {
	r := minInt(y, t)
	n := maxInt(y, t)
	v := xx + xy
	h := modI(v, 2) == 0
	if v < r {
		if h {
			return f3(y, t, v) + v - xy
		}
		return f3(y, t, v) + xy
	}
	if v < n {
		s := t - xy - 1
		if y < t {
			s = r - (y - xx)
		}
		if h {
			return f3(y, t, v) + s
		}
		return f3(y, t, v) + r - s - 1
	}
	s := t - xy - 1
	e := r + n - v - 1
	if h {
		return f3(y, t, v) + s
	}
	return f3(y, t, v) + e - s - 1
}

func u3(y, t, x int) (int, int) {
	v := minInt(y, t)
	r := maxInt(y, t)
	tri := func(n int) int { return n * (n + 1) / 2 }
	if x < tri(v) {
		n := int((-1 + 1e-6 + math.Sqrt(float64(8*x+1))) / 2)
		h := x - f3(y, t, n)
		if modI(n, 2) == 0 {
			return h, n - h
		}
		return n - h, h
	}
	if x < tri(v)+v*(r-v) {
		x = x - tri(v)
		n := v + x/v
		s := modI(x, v)
		h := modI(n, 2) == 0
		g := n - v + s + 1
		e := v - s - 1
		S := n - s
		T := s
		if y > t {
			if h {
				return g, e
			}
			return S, T
		}
		if h {
			return T, S
		}
		return e, g
	}
	n := v*(v-1)/2 - (x - (tri(v) + v*(r-v))) - 1
	s := int((-1 + int64(math.Sqrt(float64(8*n+1)))) / 2)
	n = r + v - s - 2
	h := x - f3(y, t, n)
	g := modI(n, 2) == 0
	e := v + r - n - 1
	if g {
		h = e - h - 1
	}
	S := n + h - y + 1
	return n - S, S
}

func fVec(vx, vy, uSx, uSy int) int {
	y := uSx / 8
	t := uSy / 8
	x := i3(y, t, vx/8, vy/8)
	n := modI(x, 4)
	vx = modI(vx, 8)
	vy = modI(vy, 8)
	rx, ry := vx, vy
	switch n {
	case 1:
		rx = 7 - vx
	case 2:
		rx = vy
		ry = vx
	case 3:
		rx = 7 - vy
		ry = vx
	}
	return x*64 + rx + ry*8
}

func i1(i, uSx, uSy int) (int, int) {
	v := uSx * uSy
	if i < 0 {
		i += v
	}
	i = modI(i, v)
	y := uSx / 8
	n := uSy / 8
	h := i / 64
	r := i - h*64
	s := r / 8
	S := r - s*8
	e := modI(h, 4)
	gx, gy := u3(y, n, h)
	Tx := gx * 8
	Ty := gy * 8
	switch e {
	case 0:
		Tx += S
		Ty += s
	case 1:
		Tx += 7 - S
		Ty += s
	case 2:
		Tx += s
		Ty += S
	case 3:
		Tx += s
		Ty += 7 - S
	}
	return Tx, Ty
}

func tFn(yx, yy, off, uSx, uSy int) int {
	v := uSx * uSy
	n := fVec(yx, yy, uSx, uSy) + off
	if n > v {
		n -= v
	}
	if n < 0 {
		n += v
	}
	if n > v {
		return -1
	}
	if n < 0 {
		return -2
	}
	return n
}

func offsetFromPk(pk int64, w, h int) int {
	area := int64(w) * int64(h)
	if area == 0 {
		return 0
	}
	rem := (pk * 64) % area
	if rem < 0 {
		rem += area
	}
	return int(-rem)
}

// DescrambleRgba returns the unscrambled pixels.
func DescrambleRgba(src []byte, w, h int, pk int64, uY bool) []byte {
	out := make([]byte, w*h*4)
	offset := offsetFromPk(pk, w, h)
	for y := 0; y < h; y++ {
		yy := y
		if uY {
			yy = h - y - 1
		}
		for x := 0; x < w; x++ {
			n := tFn(x, yy, offset, w, h)
			di := (y*w + x) * 4
			if n >= 0 {
				sx, sy := i1(n, w, h)
				if sx >= 0 && sy >= 0 && sx < w && sy < h {
					si := (sy*w + sx) * 4
					copy(out[di:di+4], src[si:si+4])
					continue
				}
			}
			out[di], out[di+1], out[di+2], out[di+3] = 0, 0, 0, 0
		}
	}
	return out
}

func decodeToRGBA(data []byte) (*image.RGBA, error) {
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	rgba := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			rgba.Set(x, y, img.At(b.Min.X+x, b.Min.Y+y))
		}
	}
	return rgba, nil
}

// DescrambleImage decodes a PNG/JPEG, applies the protection permutation and
// returns PNG bytes.
func DescrambleImage(data []byte, pk int64) ([]byte, error) {
	rgba, err := decodeToRGBA(data)
	if err != nil {
		return nil, err
	}
	w, h := rgba.Bounds().Dx(), rgba.Bounds().Dy()
	if w < 64 || h < 64 {
		return nil, errors.New("image too small")
	}
	out := DescrambleRgba(rgba.Pix, w, h, pk, true)
	img := &image.RGBA{Pix: out, Stride: w * 4, Rect: image.Rect(0, 0, w, h)}
	var buf bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.DefaultCompression}).Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// FlipNormalGreen flips the green channel (DirectX -> OpenGL normal convention)
// and returns PNG bytes.
func FlipNormalGreen(data []byte) ([]byte, error) {
	rgba, err := decodeToRGBA(data)
	if err != nil {
		return nil, err
	}
	for i := 1; i < len(rgba.Pix); i += 4 {
		rgba.Pix[i] = 255 - rgba.Pix[i]
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, rgba); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
