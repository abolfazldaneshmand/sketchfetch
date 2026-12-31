# Sketchfetch

**Sketchfab → GLB.** One Go binary that pulls public Sketchfab models (including ones with the download button removed) straight out of the viewer cache and spits out a self-contained `.glb` ready for Blender, Unreal, or Unity.

```
sketchfetch https://sketchfab.com/3d-models/...  →  model.glb
```

No headless browser. No API key. Just Go + a tiny WASM decryptor.

## Features

- Works on models exposed only via the embed viewer
- Decrypts `file.binz` / `model_file.binz` with Sketchfab's in-viewer WASM
- Parses proprietary osgjs geometry (varint/fancode, spherical normals, delta indices)
- Writes glTF 2.0 with PBR materials and embedded textures
- Exports skeletal rigs, skin weights, inverse bind matrices and animation clips (skinned + transform animations)
- Descrambles `pk`-protected textures, flips DirectX normal maps
- Auto-refreshes the 40-char decrypt key if Sketchfab changes it

## Download

Prebuilt binaries (Linux amd64, Windows amd64, macOS arm64) are on the [Releases](https://github.com/abolfazldaneshmand/sketchfetch/releases) page.

## Build

```bash
go build -o sketchfetch .
```

## Usage

Interactive:

```bash
./sketchfetch
# Link> https://sketchfab.com/3d-models/...
```

One-shot:

```bash
./sketchfetch https://sketchfab.com/3d-models/sci-fi-city-fd7092ffbe88421dbbf9e19dd36894e9
./sketchfetch -o ./out "https://sketchfab.com/3d-models/..."
./sketchfetch -raw -save-textures "https://sketchfab.com/3d-models/..."
./sketchfetch -no-textures "https://sketchfab.com/models/<uid>/embed"
./sketchfetch -max-edge 2048 "..."
```

Accepts a full model URL, an embed URL, or a bare 32-char model UID.

| Flag | Description |
|---|---|
| `-o <dir>` | Output directory (default `./<model name>`) |
| `-no-textures` | Mesh only, skip texture download |
| `-raw` | Keep `file.osgjs.json`, `model_file.bin`, wireframe in `raw/` |
| `-save-textures` | Dump every texture to `textures/` |
| `-max-edge <n>` | Max texture edge: `0` (original), `2048`, `4096` |
| `-q` | Quiet mode |
| `-batch <file>` | File with one URL / model id per line (parallel batch mode) |
| `-jobs <n>` | Number of parallel downloads in batch mode (default 4) |
| `-cache <dir>` | HTTP cache directory (default: user cache dir; `off` disables) |

## Batch mode

```
sketchfetch -batch urls.txt -jobs 4 -o ./models
```

One URL or 32-char model id per line (`#` comments and blank lines ignored,
duplicates skipped). Each model is written to `<o>/<model uid>/`, and a summary
table is printed at the end.

HTTP responses (embed page, `.binz` payloads, textures) are cached on disk so a
re-run or an interrupted batch doesn't download everything again:

```
sketchfetch -batch urls.txt -cache ~/.cache/sketchfetch
sketchfetch -cache off <url>      # disable the cache
```

## Notes

- Public models using the modern `.binz` format only.
- Skinned meshes and skeletal/object transform animations are exported as glTF skins and animation clips. Morph-target-only animations are not yet exported.
- Textures with no valid `pk` (e.g. non-power-of-two uploads) are embedded as-is.

## License

No license yet — all rights reserved unless stated otherwise.
