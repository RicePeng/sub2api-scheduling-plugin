package fingerprint

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"

	lmfpd "github.com/Ikaleio/dubias/sdk/go"
	"github.com/klauspost/compress/zstd"
)

//go:embed data/bundle.json
var bankJSON []byte

//go:embed data/shared_detector.bin.zst
var compressedDetector []byte

var bankCache struct {
	sync.Mutex
	detector *lmfpd.Detector
}

// Load initializes the offline detector on first use. A temporary directory
// failure must not disable fingerprinting for the rest of the plugin process.
func Load(ctx context.Context) (*lmfpd.Detector, error) {
	bankCache.Lock()
	defer bankCache.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if bankCache.detector == nil {
		detector, err := loadEmbeddedBank(ctx)
		if err != nil {
			return nil, errors.New("Dubias 指纹库加载失败，请检查插件安装和临时目录权限")
		}
		bankCache.detector = detector
	}
	return bankCache.detector, nil
}

func loadEmbeddedBank(ctx context.Context) (*lmfpd.Detector, error) {
	dir, err := os.MkdirTemp("", "sub2api-dubias-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	if err := os.WriteFile(filepath.Join(dir, "unified_bank.json"), bankJSON, 0o600); err != nil {
		return nil, err
	}
	reader, err := zstd.NewReader(bytes.NewReader(compressedDetector), zstd.WithDecoderConcurrency(1))
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	file, err := os.OpenFile(filepath.Join(dir, "shared_detector.bin"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	_, copyErr := io.Copy(file, reader)
	closeErr := file.Close()
	if copyErr != nil {
		return nil, copyErr
	}
	if closeErr != nil {
		return nil, closeErr
	}
	// A single local source selects the SDK's file-only path, bypassing its
	// default network sources, on-disk cache and background refresh.
	return lmfpd.Load(ctx, lmfpd.LoadOptions{Sources: []string{dir}})
}
