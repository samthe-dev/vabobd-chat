// Package media validates and processes uploaded images (requirements §8).
//
// Production path: libvips (the `vips`/`vipsthumbnail` CLI, installed in the
// Docker image) proves the file is a real image, auto-orients, strips all
// metadata (EXIF/GPS), resizes the long edge to <=1600px and encodes WebP
// (quality ~80) plus a 320px WebP thumbnail.
//
// Fallback path (no libvips binary, e.g. local dev / unit tests): the Go
// standard library decodes the pixels and re-encodes them, which also
// strips all metadata by construction; output is JPEG quality 80 instead
// of WebP. The Dockerfile always installs libvips, so production output
// is WebP as specified.
package media

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // register WebP decoding
	_ "image/jpeg"
	_ "image/png"
)

const (
	MaxUploadBytes = 10 << 20   // 10 MB (§8)
	MaxPixels      = 40_000_000 // 40 megapixels, decompression-bomb guard (§8)
	MaxLongEdge    = 1600       // processed image long edge (§8)
	ThumbLongEdge  = 320        // thumbnail long edge (§8)
	WebPQuality    = 80         // (§8)
)

var (
	ErrTooLarge  = errors.New("upload exceeds 10 MB")
	ErrBadType   = errors.New("only JPEG, PNG and WebP images are allowed")
	ErrTooManyPx = errors.New("image exceeds 40 megapixels")
	ErrCorrupt   = errors.New("file is not a decodable image")
	ErrWrongMIME = errors.New("declared MIME does not match file content")
)

// SniffFormat returns "jpeg", "png" or "webp" from magic bytes, or "".
func SniffFormat(data []byte) string {
	switch {
	case len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF:
		return "jpeg"
	case len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}):
		return "png"
	case len(data) >= 12 && bytes.Equal(data[:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")):
		return "webp"
	default:
		return ""
	}
}

func mimeFor(format string) string {
	switch format {
	case "jpeg":
		return "image/jpeg"
	case "png":
		return "image/png"
	case "webp":
		return "image/webp"
	}
	return ""
}

// ValidateDeclaredMIME rejects a declared MIME that does not match the
// actual file content (never trust the extension or declared MIME, §8).
func ValidateDeclaredMIME(declared string, data []byte) error {
	format := SniffFormat(data)
	if format == "" {
		return ErrBadType
	}
	if declared != "" && declared != mimeFor(format) {
		return ErrWrongMIME
	}
	return nil
}

// Result is a processed image + thumbnail.
type Result struct {
	Image     []byte
	Thumb     []byte
	Format    string // "webp" (libvips) or "jpeg" (stdlib fallback)
	Width     int
	Height    int
	SizeBytes int64
}

// Process validates and processes raw uploaded bytes.
func Process(data []byte, declaredMIME string) (*Result, error) {
	if len(data) > MaxUploadBytes {
		return nil, ErrTooLarge
	}
	if err := ValidateDeclaredMIME(declaredMIME, data); err != nil {
		return nil, err
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	if int64(cfg.Width)*int64(cfg.Height) > MaxPixels {
		return nil, ErrTooManyPx
	}
	if img, err := tryVips(data, cfg); err == nil {
		return img, nil
	} else if errors.Is(err, errVipsMissing) {
		return processStdlib(data, cfg)
	} else {
		// vips present but failed on this file: treat as corrupt rather
		// than silently falling back.
		return nil, fmt.Errorf("%w: vips: %v", ErrCorrupt, err)
	}
}

var errVipsMissing = errors.New("libvips binary not found")

// tryVips converts via vipsthumbnail (or `vips thumbnail`). Returns
// errVipsMissing when no libvips binary is on PATH.
func tryVips(data []byte, cfg image.Config) (*Result, error) {
	useVipsCmd := false
	bin, err := exec.LookPath("vipsthumbnail")
	if err != nil {
		if _, err2 := exec.LookPath("vips"); err2 != nil {
			return nil, errVipsMissing
		}
		bin = "vips"
		useVipsCmd = true
	}
	tmp, err := os.CreateTemp("", "vabobd-src-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return nil, err
	}
	tmp.Close()

	out, err := os.CreateTemp("", "vabobd-out-*.webp")
	if err != nil {
		return nil, err
	}
	outPath := out.Name()
	out.Close()
	defer os.Remove(outPath)
	thumb, err := os.CreateTemp("", "vabobd-thumb-*.webp")
	if err != nil {
		return nil, err
	}
	thumbPath := thumb.Name()
	thumb.Close()
	defer os.Remove(thumbPath)

	// vipsthumbnail -s <long edge> -o 'out.webp[Q=80,strip]' input
	// -s constrains the long edge; strip removes all metadata (EXIF/GPS).
	run := func(size int, dest string) error {
		var cmd *exec.Cmd
		if useVipsCmd {
			// vips thumbnail <input> <output>[Q=80,strip] <size>
			cmd = exec.Command(bin, "thumbnail", tmp.Name(),
				dest+"[Q=80,strip]", fmt.Sprint(size))
		} else {
			// vipsthumbnail -s <long edge> -o 'out.webp[Q=80,strip]' <input>
			cmd = exec.Command(bin, "-s", fmt.Sprint(size), "-o",
				dest+"[Q=80,strip]", tmp.Name())
		}
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("%v: %s", err, stderr.String())
		}
		return nil
	}
	if err := run(MaxLongEdge, outPath); err != nil {
		return nil, err
	}
	if err := run(ThumbLongEdge, thumbPath); err != nil {
		return nil, err
	}
	imgBytes, err := os.ReadFile(outPath)
	if err != nil {
		return nil, err
	}
	thumbBytes, err := os.ReadFile(thumbPath)
	if err != nil {
		return nil, err
	}
	w, h := scaledSize(cfg.Width, cfg.Height, MaxLongEdge)
	return &Result{Image: imgBytes, Thumb: thumbBytes, Format: "webp",
		Width: w, Height: h, SizeBytes: int64(len(imgBytes))}, nil
}

// processStdlib decodes pixels (stripping metadata) and re-encodes as
// JPEG quality 80, resized so the long edge is <= MaxLongEdge.
func processStdlib(data []byte, cfg image.Config) (*Result, error) {
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	w, h := scaledSize(cfg.Width, cfg.Height, MaxLongEdge)
	resized := resize(img, w, h)
	tw, th := scaledSize(cfg.Width, cfg.Height, ThumbLongEdge)
	thumb := resize(img, tw, th)
	var imgBuf, thumbBuf bytes.Buffer
	if err := jpeg.Encode(&imgBuf, resized, &jpeg.Options{Quality: WebPQuality}); err != nil {
		return nil, err
	}
	if err := jpeg.Encode(&thumbBuf, thumb, &jpeg.Options{Quality: WebPQuality}); err != nil {
		return nil, err
	}
	// Keep PNG inputs lossless-ish in the fallback? No: one code path,
	// JPEG for all, documented in the package comment.
	_ = png.Encode
	return &Result{Image: imgBuf.Bytes(), Thumb: thumbBuf.Bytes(), Format: "jpeg",
		Width: w, Height: h, SizeBytes: int64(imgBuf.Len())}, nil
}

func scaledSize(w, h, maxEdge int) (int, int) {
	if w <= maxEdge && h <= maxEdge {
		return w, h
	}
	if w >= h {
		return maxEdge, h * maxEdge / w
	}
	return w * maxEdge / h, maxEdge
}

func resize(src image.Image, w, h int) image.Image {
	if w <= 0 {
		w = 1
	}
	if h <= 0 {
		h = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Over, nil)
	return dst
}
