package sketchfab

import (
	"bytes"
	"compress/gzip"
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"strings"
	"sync"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

//go:embed decrypt.wasm
var decryptWasm []byte

const (
	exportAllocInput  = "heSBnb29kYnllCk5ldmVyIGdvbm5hIHRl"
	exportReset       = "mV2ZXIgZ29ubmEgbGV0IHlvdSBkb3duCk5l"
	exportRickRolled  = "Umlja1JvbGxlZDRV"
	exportAllocDiterB = "dmVyIGdvbm5hIHJ1biBhcm91bmQgYW5kI"
	exportProcess     = "GRlc2VydCB5b3UKTmV2ZXIgZ29ubmEgbW"
	exportAdvance     = "FrZSB5b3UgY3J5Ck5ldmVyIGdvbm5hIHN"
	exportGetInfo     = "bGwgYSBsaWUgYW5kIGh1cnQgeW91Cg"
	exportGetStart    = "TmV2ZXIgZ29ubmEgZ2l2ZSB5b3UgdXAKT"
)

// DefaultStaticKey is the current Sketchfab viewer key. It moves when Sketchfab
// rotates it; the live value is scraped from the viewer bundle on every run.
const DefaultStaticKey = "d53f47a98719cf79e0273d000bdf1bc24b54e279"

var (
	wasmOnce     sync.Once
	wasmRuntime  wazero.Runtime
	wasmCompile  wazero.CompiledModule
	wasmHostOnce sync.Once
	wasmHostErr  error
	wasmInitErr  error
	activeState  *decryptState
)

var decryptMu sync.Mutex

type wasmAbort struct{ msg string }

type decryptState struct {
	ctx     context.Context
	brk     uint32
	aborted string
	stage   string
}

func initWasm(ctx context.Context) error {
	wasmOnce.Do(func() {
		wasmRuntime = wazero.NewRuntime(ctx)
		wasmCompile, wasmInitErr = wasmRuntime.CompileModule(ctx, decryptWasm)
	})
	return wasmInitErr
}

// DecryptBinz decrypts one Sketchfab .binz payload.
func DecryptBinz(enc []byte, diterB string, staticKey string) ([]byte, error) {
	decryptMu.Lock()
	defer decryptMu.Unlock()
	ctx := context.Background()
	if err := initWasm(ctx); err != nil {
		return nil, fmt.Errorf("wasm init: %w", err)
	}
	st := &decryptState{ctx: ctx, brk: 83360}
	activeState = st

	wasmHostOnce.Do(func() {
		sbrk := func(ctx context.Context, m api.Module, inc uint32) uint32 {
			st := activeState
			if st == nil {
				return 0
			}
			old := st.brk
			next := old + inc
			mem := m.Memory()
			if uint32(mem.Size()) < next {
				needBytes := next - uint32(mem.Size())
				pages := (needBytes + 65535) / 65536
				if _, ok := mem.Grow(pages); !ok {
					st.aborted = "sbrk: memory grow failed"
					panic(wasmAbort{st.aborted})
				}
			}
			st.brk = next
			return old
		}
		abortFn := func(ctx context.Context, m api.Module) {
			msg := "wasm abort"
			if activeState != nil {
				msg = "wasm abort at " + activeState.stage
				activeState.aborted = msg
			}
			panic(wasmAbort{msg})
		}
		_, wasmHostErr = wasmRuntime.NewHostModuleBuilder("env").
			NewFunctionBuilder().WithFunc(abortFn).Export("abort").
			NewFunctionBuilder().WithFunc(sbrk).Export("sbrk").
			Instantiate(ctx)
	})
	if wasmHostErr != nil {
		return nil, fmt.Errorf("wasm host env: %w", wasmHostErr)
	}

	mod, err := wasmRuntime.InstantiateModule(ctx, wasmCompile, wazero.NewModuleConfig().WithStartFunctions().WithName(""))
	if err != nil {
		return nil, fmt.Errorf("wasm instantiate: %w", err)
	}
	defer mod.Close(ctx)

	var out []byte
	err = func() (err error) {
		defer func() {
			if r := recover(); r != nil {
				if a, ok := r.(wasmAbort); ok {
					err = errors.New("decrypt: " + a.msg)
				} else {
					err = fmt.Errorf("decrypt: %v", r)
				}
			}
		}()

		ex := func(name string) api.Function {
			f := mod.ExportedFunction(name)
			if f == nil {
				panic(wasmAbort{"missing export " + name})
			}
			return f
		}
		call := func(f api.Function, args ...uint64) uint64 {
			res, cerr := f.Call(ctx, args...)
			if cerr != nil {
				panic(wasmAbort{st.stage + ": " + cerr.Error()})
			}
			if len(res) == 0 {
				return 0
			}
			return res[0]
		}

		if ctors := mod.ExportedFunction("__wasm_call_ctors"); ctors != nil {
			st.stage = "ctors"
			call(ctors)
		}

		allocInput := ex(exportAllocInput)
		reset := ex(exportReset)
		rickRolled := ex(exportRickRolled)
		allocDiterB := ex(exportAllocDiterB)
		process := ex(exportProcess)
		advance := ex(exportAdvance)
		getInfo := ex(exportGetInfo)
		getStart := ex(exportGetStart)

		keyHex := strings.ToLower(strings.TrimSpace(staticKey))
		if len(keyHex) < 40 {
			keyHex = DefaultStaticKey
		}
		keyHex = keyHex[:40]

		seed := uint32(1314 + rand.Intn(9999))
		collected := make([]uint32, 0, 20)
		running := seed
		for i := 0; i < 10; i++ {
			v, derr := hex.DecodeString(keyHex[4*i : 4*i+4])
			if derr != nil {
				panic(wasmAbort{"bad key"})
			}
			g := uint32(v[0])<<8 | uint32(v[1])
			running ^= g
			collected = append(collected, g^seed, running)
		}
		xorAll := collected[19]
		for t := 0; t < 10; t++ {
			xorAll ^= collected[2*t]
		}
		keyArr := make([]uint32, 10)
		for t := 0; t < 10; t++ {
			keyArr[t] = collected[2*t] ^ xorAll
		}
		st.stage = "rickRolled"
		keyOff := uint32(call(rickRolled, uint64(seed), 40))
		mem := mod.Memory()
		for t := 0; t < 10; t++ {
			h := fmt.Sprintf("%04x", keyArr[t]&0xffff)
			if !mem.WriteString(keyOff+uint32(4*t), h) {
				return errors.New("decrypt: key write failed")
			}
		}

		diterBytes, derr := base64.StdEncoding.DecodeString(strings.TrimSpace(diterB))
		if derr != nil {
			return fmt.Errorf("diter.b: %w", derr)
		}
		st.stage = "reset"
		call(reset)
		st.stage = "allocDiterB"
		dOff := uint32(call(allocDiterB, uint64(len(diterBytes))))
		mem = mod.Memory()
		if len(diterBytes) > 0 && !mem.Write(dOff, diterBytes) {
			return errors.New("decrypt: diter write failed")
		}
		st.stage = "process-init"
		call(process)

		var chunks [][]byte
		for off := 0; off < len(enc); off += 10240 {
			n := len(enc) - off
			if n > 10240 {
				n = 10240
			}
			st.stage = "allocInput"
			iOff := uint32(call(allocInput, uint64(n)))
			mem = mod.Memory()
			if !mem.Write(iOff, enc[off:off+n]) {
				return errors.New("decrypt: input write failed")
			}
			st.stage = "process-input"
			more := call(process)
			for more != 0 {
				s := uint32(call(getStart))
				l := uint32(call(getInfo))
				buf, ok := mem.Read(s, l)
				if !ok {
					return errors.New("decrypt: output read failed")
				}
				cp := make([]byte, len(buf))
				copy(cp, buf)
				chunks = append(chunks, cp)
				call(advance)
				st.stage = "process-loop"
				more = call(process)
			}
		}
		if len(chunks) == 0 {
			return errors.New("decrypt: wasm produced no output")
		}
		for _, c := range chunks {
			out = append(out, c...)
		}
		return nil
	}()
	if err != nil {
		return nil, err
	}
	if len(out) > 2 && out[0] == 0x1f && out[1] == 0x8b {
		zr, zerr := gzip.NewReader(bytes.NewReader(out))
		if zerr != nil {
			return nil, zerr
		}
		out, zerr = io.ReadAll(zr)
		if zerr != nil {
			return nil, zerr
		}
	}
	return out, nil
}
