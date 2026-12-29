package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"pengu/internal/sketchfab"
)

const (
	cReset  = "\x1b[0m"
	cBold   = "\x1b[1m"
	cDim    = "\x1b[2m"
	cRed    = "\x1b[31m"
	cGreen  = "\x1b[32m"
	cYellow = "\x1b[33m"
	cBlue   = "\x1b[34m"
	cMag    = "\x1b[35m"
	cCyan   = "\x1b[36m"
	cGray   = "\x1b[90m"
)

var useColor = os.Getenv("NO_COLOR") == ""

func col(code, s string) string {
	if !useColor {
		return s
	}
	return code + s + cReset
}

var gArt = []string{
	"      ▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄",
	"    ▄█▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀█▄",
	"   █▀                    ▀▀",
	"  ▐█",
	"  ▐█        ▄▄▄▄▄▄▄▄▄▄▄▄▄▄",
	"  ▐█        ██████████████",
	"  ▐█                      ██",
	"   █▄                    ▄█",
	"    ▀█▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄▄█▀",
	"      ▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀",
}

var gColors = []int{51, 45, 39, 33, 63, 93, 129, 165, 201, 207}

func center(s string, width int) string {
	n := len([]rune(s))
	if n >= width {
		return s
	}
	pad := (width - n) / 2
	return strings.Repeat(" ", pad) + s
}

func printBanner() {
	const width = 66
	maxLen := 0
	for _, line := range gArt {
		if n := len([]rune(line)); n > maxLen {
			maxLen = n
		}
	}
	padLeft := (width - maxLen) / 2
	fmt.Println()
	for i, line := range gArt {
		c := gColors[i%len(gColors)]
		if useColor {
			fmt.Printf("\x1b[1;38;5;%dm%s%s\x1b[0m\n", c, strings.Repeat(" ", padLeft), line)
		} else {
			fmt.Println(strings.Repeat(" ", padLeft) + line)
		}
	}
	fmt.Println()
	if useColor {
		fmt.Printf("\x1b[38;5;51m%s\x1b[0m\n", center("S K E T C H F E T C H   ·   v 1 . 0", width))
		fmt.Printf("\x1b[38;5;207m%s\x1b[0m\n", center("Sketchfab   =>   GLB (PBR)", width))
	} else {
		fmt.Println(center("S K E T C H F E T C H   ·   v 1 . 0", width))
		fmt.Println(center("Sketchfab   =>   GLB (PBR)", width))
	}
	fmt.Println()
	fmt.Println(col(cCyan, "  ══════════════════════════════════════════════════════════════════"))
	fmt.Printf("  %s %s    %s %s\n", col(cYellow, "Prog  =>"), col(cBold, "Abolfazl Daneshmand"), col(cYellow, "Engine =>"), "Go + WebAssembly (wazero)")
	fmt.Printf("  %s %s\n", col(cYellow, "Out   =>"), ".glb  +  manifest.json  +  raw/  +  textures/  +  .log")
	fmt.Println(col(cCyan, "  ══════════════════════════════════════════════════════════════════"))
	fmt.Println()
}

func styleLogLine(msg string) string {
	lower := strings.ToLower(msg)
	switch {
	case strings.Contains(lower, "error"), strings.Contains(lower, "warning"), strings.Contains(lower, "failed"):
		return col(cRed, msg)
	case strings.Contains(lower, "descrambled"), strings.Contains(lower, "texture"), strings.Contains(lower, "ready"):
		return col(cGreen, msg)
	case strings.Contains(lower, "key"), strings.Contains(lower, "uid"), strings.Contains(lower, "model"):
		return col(cYellow, msg)
	default:
		return msg
	}
}

func makeLogger(quiet bool, sink *[]string) func(string, ...any) {
	return func(format string, args ...any) {
		msg := fmt.Sprintf(format, args...)
		line := fmt.Sprintf("%s %s %s", col(cGray, "["+time.Now().Format("15:04:05")+"]"), col(cCyan, "=>"), msg)
		*sink = append(*sink, fmt.Sprintf("[%s] %s", time.Now().Format("15:04:05"), msg))
		if !quiet {
			fmt.Fprintln(os.Stderr, styleLogLine(line))
		}
	}
}

func run(input string, opts sketchfab.Options, quiet bool) int {
	var logLines []string
	opts.Logf = makeLogger(quiet, &logLines)

	fmt.Println(col(cCyan, "  ┌─────────────────────────────────────────────────────────────"))
	fmt.Printf("  │ %s %s\n", col(cYellow, "Model  =>"), col(cDim, input))
	fmt.Println(col(cCyan, "  └─────────────────────────────────────────────────────────────"))
	fmt.Println()
	fmt.Printf("  %s Warming up the decrypt engine...\n", col(cYellow, "=>"))
	fmt.Printf("  %s Connecting to Sketchfab and scraping public viewer data...\n", col(cYellow, "=>"))
	fmt.Println()

	res, err := sketchfab.DownloadModel(input, opts)
	if err != nil {
		fmt.Println()
		fmt.Printf("  %s %s\n", col(cRed+cBold, "✗ ERROR =>"), col(cRed, err.Error()))
		fmt.Println(col(cRed, "  ══════════════════════════════════════════════════════════════"))
		return 1
	}

	fmt.Println()
	fmt.Println(col(cGreen+cBold, "  ╔══════════════════════════════════════════════════════════════╗"))
	fmt.Println(col(cGreen+cBold, "  ║                    ✓  DONE  —  MODEL READY                   ║"))
	fmt.Println(col(cGreen+cBold, "  ╚══════════════════════════════════════════════════════════════╝"))
	fmt.Println()
	fmt.Printf("  %s %s\n", col(cYellow, "Model        =>"), col(cBold, res.Name))
	fmt.Printf("  %s %s\n", col(cYellow, "GLB          =>"), col(cGreen, res.GLBPath)+col(cDim, fmt.Sprintf("  (%d bytes)", res.Bytes)))
	fmt.Printf("  %s %d   %s %d   %s %d   %s %d\n",
		col(cYellow, "Meshes       =>"), res.MeshCount,
		col(cYellow, "Skipped =>"), res.SkippedCount,
		col(cYellow, "Textures =>"), res.TextureCount,
		col(cYellow, "Images embedded =>"), res.ImageCount)
	if opts.KeepRaw {
		fmt.Printf("  %s %s\n", col(cYellow, "Raw payloads =>"), filepath.Join(res.OutDir, "raw"))
	}
	if opts.SaveTextures {
		fmt.Printf("  %s %s\n", col(cYellow, "Textures     =>"), filepath.Join(res.OutDir, "textures"))
	}
	fmt.Printf("  %s %s\n", col(cYellow, "Manifest     =>"), filepath.Join(res.OutDir, "manifest.json"))
	fmt.Println(col(cCyan, "  ══════════════════════════════════════════════════════════════"))

	summary := fmt.Sprintf("model: %s\nglb: %s\nbytes: %d\nmeshes: %d\nskipped: %d\ntextures: %d\nembedded images: %d\n",
		res.Name, res.GLBPath, res.Bytes, res.MeshCount, res.SkippedCount, res.TextureCount, res.ImageCount)
	logPath := strings.TrimSuffix(res.GLBPath, filepath.Ext(res.GLBPath)) + ".log"
	if werr := os.WriteFile(logPath, []byte(strings.Join(logLines, "\n")+"\n\n"+summary), 0o644); werr != nil {
		fmt.Fprintf(os.Stderr, "log write warning: %v\n", werr)
	}
	return 0
}

func runInteractive(quiet bool, outDir string) int {
	printBanner()
	reader := bufio.NewReader(os.Stdin)
	fmt.Println(col(cCyan, "  ┌─────────────────────────────────────────────────────────────"))
	fmt.Printf("  │ %s\n", col(cBold, "Paste the Sketchfab model link (URL or 32-char model ID)"))
	fmt.Printf("  │ %s\n", col(cDim, "then press Enter to start."))
	fmt.Println(col(cCyan, "  └─────────────────────────────────────────────────────────────"))
	fmt.Print(col(cMag+cBold, "  ❯ "))
	line, err := reader.ReadString('\n')
	if err != nil && strings.TrimSpace(line) == "" {
		fmt.Println()
		fmt.Printf("  %s no input received.\n", col(cRed, "✗"))
		return 1
	}
	input := strings.TrimSpace(line)
	if input == "" {
		fmt.Println()
		fmt.Printf("  %s empty link, aborting.\n", col(cRed, "✗"))
		return 1
	}
	fmt.Println()
	fmt.Printf("  %s Link accepted.\n", col(cGreen, "✓"))
	fmt.Printf("  %s Starting pipeline...\n", col(cYellow, "=>"))
	opts := sketchfab.Options{
		OutDir:         outDir,
		NoTextures:     false,
		KeepRaw:        true,
		SaveTextures:   true,
		MaxTextureEdge: 0,
	}
	return run(input, opts, quiet)
}

func main() {
	outDir := flag.String("o", "", "output directory (default: ./<model name>)")
	noTextures := flag.Bool("no-textures", false, "skip texture download (mesh only GLB)")
	keepRaw := flag.Bool("raw", false, "also keep decrypted osgjs/bin payloads under <out>/raw")
	saveTextures := flag.Bool("save-textures", false, "also save every texture as a separate file under <out>/textures")
	maxEdge := flag.Int("max-edge", 0, "maximum texture edge (0 = original, 2048 or 4096)")
	quiet := flag.Bool("q", false, "suppress progress output")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "usage: sketchfetch [flags] <sketchfab-url-or-model-id>\n\nRun without arguments for the interactive terminal mode.\n\n")
		flag.PrintDefaults()
	}
	flag.Parse()

	if flag.NArg() < 1 {
		os.Exit(runInteractive(*quiet, *outDir))
	}
	opts := sketchfab.Options{
		OutDir:         *outDir,
		NoTextures:     *noTextures,
		KeepRaw:        *keepRaw,
		SaveTextures:   *saveTextures,
		MaxTextureEdge: *maxEdge,
	}
	os.Exit(run(flag.Arg(0), opts, *quiet))
}
