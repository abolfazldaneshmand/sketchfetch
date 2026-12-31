package sketchfab

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const browserUA = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36"

var httpClient = &http.Client{
	Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		ResponseHeaderTimeout: 90 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ExpectContinueTimeout: time.Second,
		IdleConnTimeout:       90 * time.Second,
		ForceAttemptHTTP2:     true,
	},
}

// ModelFile describes one .binz payload in the viewer's prefetched data.
type ModelFile struct {
	UID           string      `json:"uid"`
	Flag          int         `json:"flag"`
	OsgjsURL      string      `json:"osgjsUrl"`
	ModelSize     int         `json:"modelSize"`
	OsgjsSize     int         `json:"osgjsSize"`
	WireframeSize int         `json:"wireframeSize"`
	P             []DiterPart `json:"p"`
}

type DiterPart struct {
	V int    `json:"v"`
	B string `json:"b"`
	D bool   `json:"d"`
}

type ModelOptions struct {
	Materials json.RawMessage `json:"materials"`
	Animation json.RawMessage `json:"animation"`
}

type ModelUser struct {
	DisplayName string `json:"displayName"`
	Username    string `json:"username"`
}

// ModelInfo is the public viewer record of a Sketchfab model.
type ModelInfo struct {
	UID          string       `json:"uid"`
	Name         string       `json:"name"`
	Description  string       `json:"description"`
	IsDownload   bool         `json:"isDownloadable"`
	DownloadType string       `json:"downloadType"`
	IsRestricted bool         `json:"isRestricted"`
	Status       any          `json:"status"`
	VertexCount  int          `json:"vertexCount"`
	FaceCount    int          `json:"faceCount"`
	ViewerURL    string       `json:"viewerUrl"`
	Files        []ModelFile  `json:"files"`
	Options      ModelOptions `json:"options"`
	User         ModelUser    `json:"user"`
	License      struct {
		FullName string `json:"fullname"`
	} `json:"license"`
}

type TextureImage struct {
	UID     string         `json:"uid"`
	Size    int            `json:"size"`
	Width   int            `json:"width"`
	Height  int            `json:"height"`
	URL     string         `json:"url"`
	Options map[string]any `json:"options"`
	PK      *int           `json:"pk"`
}

type TextureSet struct {
	UID    string         `json:"uid"`
	Name   string         `json:"name"`
	PK     *int           `json:"pk"`
	Images []TextureImage `json:"images"`
}

// ViewerData is everything scraped from the public embed page.
type AnimationInfo struct {
	UID       string  `json:"uid"`
	Name      string  `json:"name"`
	URL       string  `json:"url"`
	Size      int     `json:"size"`
	Duration  float64 `json:"duration"`
	IsLoop    bool    `json:"isLoop"`
	IsEnabled bool    `json:"isEnabled"`
}

type ViewerData struct {
	UID        string
	Info       *ModelInfo
	Textures   []TextureSet
	Animations []AnimationInfo
	EmbedHTML  string
	Prefetch   map[string]json.RawMessage
}

// ExtractUID pulls the 32-hex model id out of a URL or bare id.
func ExtractUID(s string) string {
	s = strings.TrimSpace(s)
	reURL := regexp.MustCompile(`(?i)sketchfab\.com/(?:3d-models/[^/?#]+-|models/)([a-f0-9]{32})`)
	if m := reURL.FindStringSubmatch(s); m != nil {
		return strings.ToLower(m[1])
	}
	reBare := regexp.MustCompile(`(?i)\b([a-f0-9]{32})\b`)
	if m := reBare.FindStringSubmatch(s); m != nil {
		return strings.ToLower(m[1])
	}
	return ""
}

func doRequest(method, u string, headers map[string]string) ([]byte, int, error) {
	req, err := http.NewRequest(method, u, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("User-Agent", browserUA)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	body, rerr := io.ReadAll(resp.Body)
	if rerr != nil {
		return nil, resp.StatusCode, rerr
	}
	return body, resp.StatusCode, nil
}

func fetchText(u string) (string, error) {
	if b, ok := cacheGet(u); ok {
		return string(b), nil
	}
	b, code, err := doRequest(http.MethodGet, u, map[string]string{
		"Accept":  "text/html,application/xhtml+xml,application/json;q=0.9,*/*;q=0.8",
		"Referer": "https://sketchfab.com/",
	})
	if err != nil {
		return "", err
	}
	if code < 200 || code >= 300 {
		return "", fmt.Errorf("HTTP %d for %s", code, u)
	}
	cachePut(u, b)
	return string(b), nil
}

func fetchBytes(u string) ([]byte, error) {
	if b, ok := cacheGet(u); ok {
		return b, nil
	}
	b, code, err := doRequest(http.MethodGet, u, map[string]string{
		"Referer": "https://sketchfab.com/",
		"Accept":  "image/avif,image/webp,image/apng,image/*,*/*;q=0.8",
	})
	if err != nil {
		return nil, err
	}
	if code < 200 || code >= 300 {
		return nil, fmt.Errorf("HTTP %d for %s", code, u)
	}
	cachePut(u, b)
	return b, nil
}

var prefetchRe = regexp.MustCompile(`(?s)id="js-dom-data-prefetched-data">\s*<!--(.*?)-->`)

// FetchViewerData downloads the public embed page and extracts its prefetched
// viewer state (model record, materials, texture list).
func FetchViewerData(uid string) (*ViewerData, error) {
	embedURL := "https://sketchfab.com/models/" + uid + "/embed"
	embed, err := fetchText(embedURL)
	if err != nil {
		return nil, err
	}
	m := prefetchRe.FindStringSubmatch(embed)
	if m == nil {
		return nil, errors.New("could not read public viewer data (private or deleted model?)")
	}
	raw := html.UnescapeString(m[1])
	var prefetch map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &prefetch); err != nil {
		return nil, fmt.Errorf("prefetched json: %w", err)
	}
	modelKey := "/i/models/" + uid
	modelRaw, ok := prefetch[modelKey]
	if !ok {
		for k := range prefetch {
			if strings.HasPrefix(k, modelKey) {
				modelRaw = prefetch[k]
				ok = true
				break
			}
		}
	}
	if !ok {
		return nil, fmt.Errorf("model %s not in prefetched data", uid)
	}
	var info ModelInfo
	if err := json.Unmarshal(modelRaw, &info); err != nil {
		return nil, fmt.Errorf("model json: %w", err)
	}
	// The prefetched key `/i/models/{uid}/textures?optimized=1` isn't always
	// present in the map we just indexed; fall back to the public endpoint.
	texRaw, tok := prefetch[modelKey+"/textures?optimized=1"]
	if !tok {
		body, code, terr := doRequest(http.MethodGet,
			"https://sketchfab.com/i/models/"+uid+"/textures?optimized=1",
			map[string]string{"Referer": embedURL, "Accept": "application/json"})
		if terr != nil {
			return nil, terr
		}
		if code >= 200 && code < 300 {
			texRaw = body
		}
	}
	var textures []TextureSet
	if len(texRaw) > 0 {
		var wrap struct {
			Results []TextureSet `json:"results"`
		}
		if json.Unmarshal(texRaw, &wrap) == nil {
			textures = wrap.Results
		}
	}
	animRaw, aok := prefetch[modelKey+"/animations?optimized=1"]
	if !aok {
		body, code, aerr := doRequest(http.MethodGet,
			"https://sketchfab.com/i/models/"+uid+"/animations?optimized=1",
			map[string]string{"Referer": embedURL, "Accept": "application/json"})
		if aerr == nil && code >= 200 && code < 300 {
			animRaw = body
		}
	}
	var animations []AnimationInfo
	if len(animRaw) > 0 {
		var wrap struct {
			Results []AnimationInfo `json:"results"`
		}
		if json.Unmarshal(animRaw, &wrap) == nil {
			animations = wrap.Results
		}
	}
	return &ViewerData{
		UID:        uid,
		Info:       &info,
		Textures:   textures,
		Animations: animations,
		EmbedHTML:  embed,
		Prefetch:   prefetch,
	}, nil
}

// StaticKeyCandidates returns every plausible 40-hex decrypt key scraped from
// the live viewer bundles, most likely first. Sketchfab rotates this key and
// occasionally changes how the bundle exports it, so callers should try each
// candidate until one decrypts the payload rather than trusting a single regex.
func StaticKeyCandidates(embedHTML string) []string {
	reScript := regexp.MustCompile(`<script[^>]+src="([^"]+)"`)
	matches := reScript.FindAllStringSubmatch(embedHTML, -1)
	seenURL := map[string]bool{}
	type jsFile struct {
		url string
		js  string
	}
	var files []jsFile
	for _, m := range matches {
		u := html.UnescapeString(m[1])
		if seenURL[u] {
			continue
		}
		seenURL[u] = true
		js, err := fetchText(u)
		if err != nil || len(js) < 200 {
			continue
		}
		files = append(files, jsFile{u, js})
	}
	var out []string
	seenKey := map[string]bool{}
	add := func(k string) {
		k = strings.ToLower(strings.TrimSpace(k))
		re := regexp.MustCompile(`^[0-9a-f]{40}$`)
		if !re.MatchString(k) || seenKey[k] {
			return
		}
		seenKey[k] = true
		out = append(out, k)
	}
	patterns := []*regexp.Regexp{
		regexp.MustCompile(`exports\.k:\(\)=>\w+\};const\s+\w+="([0-9a-f]{40})`),
		regexp.MustCompile(`\{k:\(\)=>\w+\}[^;]*;\s*const\s+\w+="([0-9a-f]{40})`),
		regexp.MustCompile(`const\s+\w+\s*=\s*"([0-9a-f]{40})`),
		regexp.MustCompile(`(?:exports|module\.exports|t\.exports)\s*=\s*"([0-9a-f]{40})(?:\\n)?"`),
	}
	// Pass 1: explicit export patterns in every bundle.
	for _, f := range files {
		for _, pat := range patterns {
			if m := pat.FindStringSubmatch(f.js); m != nil {
				add(m[1])
			}
		}
	}
	// Pass 2: unique quoted 40-hex constant in small bundles.
	reHex := regexp.MustCompile(`["'` + "`" + `]([0-9a-f]{40})(?:\\n)?["'` + "`" + `]`)
	for _, f := range files {
		if len(f.js) >= 250000 {
			continue
		}
		hexes := map[string]bool{}
		for _, hm := range reHex.FindAllStringSubmatch(f.js, -1) {
			hexes[strings.ToLower(hm[1])] = true
		}
		if len(hexes) == 1 {
			for k := range hexes {
				add(k)
			}
		}
	}
	// Pass 3: unique quoted 40-hex constant even in larger bundles.
	for _, f := range files {
		if len(f.js) < 250000 {
			continue
		}
		hexes := map[string]bool{}
		for _, hm := range reHex.FindAllStringSubmatch(f.js, -1) {
			hexes[strings.ToLower(hm[1])] = true
		}
		if len(hexes) == 1 {
			for k := range hexes {
				add(k)
			}
		}
	}
	add(DefaultStaticKey)
	return out
}

// DiterB returns the per-model decryption token.
func (v *ViewerData) DiterB() string {
	if v.Info == nil || len(v.Info.Files) == 0 || len(v.Info.Files[0].P) == 0 {
		return ""
	}
	return v.Info.Files[0].P[0].B
}

// BinzURLs returns the model payload URLs (osgjs scene, geometry, wireframe).
func (v *ViewerData) BinzURLs() (osgjs, model, wireframe string) {
	if v.Info == nil || len(v.Info.Files) == 0 {
		return "", "", ""
	}
	osg := v.Info.Files[0].OsgjsURL
	model = strings.Replace(osg, "file.binz", "model_file.binz", 1)
	wireframe = strings.Replace(osg, "file.binz", "model_file_wireframe.binz", 1)
	return osg, model, wireframe
}

// DownloadBytes fetches a media URL with a Referer, retrying and resuming
// partial transfers so large geometry payloads survive flaky CDN links.
func DownloadBytes(u string) ([]byte, error) {
	if _, err := url.Parse(u); err != nil {
		return nil, err
	}
	if b, ok := cacheGet(u); ok {
		return b, nil
	}
	var out []byte
	var lastErr error
	for attempt := 0; attempt < 6; attempt++ {
		req, err := http.NewRequest(http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", browserUA)
		req.Header.Set("Referer", "https://sketchfab.com/")
		req.Header.Set("Accept", "image/avif,image/webp,image/apng,image/*,*/*;q=0.8")
		if len(out) > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", len(out)))
		}
		resp, err := httpClient.Do(req)
		if err != nil {
			lastErr = err
			time.Sleep(time.Duration(attempt+1) * time.Second)
			continue
		}
		if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable && len(out) > 0 {
			resp.Body.Close()
			cachePut(u, out)
			return out, nil
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			resp.Body.Close()
			lastErr = fmt.Errorf("HTTP %d for %s", resp.StatusCode, u)
			if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusForbidden {
				return nil, lastErr
			}
			time.Sleep(time.Duration(attempt+1) * time.Second)
			continue
		}
		if resp.StatusCode == http.StatusOK && len(out) > 0 {
			// Server ignored our Range: restart from scratch.
			out = nil
		}
		buf := make([]byte, 256*1024)
		readErr := error(nil)
		for {
			n, rerr := resp.Body.Read(buf)
			if n > 0 {
				out = append(out, buf[:n]...)
			}
			if rerr != nil {
				if rerr.Error() == "EOF" {
					break
				}
				readErr = rerr
				break
			}
		}
		resp.Body.Close()
		if readErr == nil {
			cachePut(u, out)
			return out, nil
		}
		lastErr = readErr
		time.Sleep(time.Duration(attempt+1) * time.Second)
	}
	if lastErr == nil {
		lastErr = errors.New("download failed")
	}
	return nil, lastErr
}
