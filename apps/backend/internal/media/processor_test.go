package media

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

func testPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(x % 256), uint8(y % 256), 128, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestProcessValidPNG(t *testing.T) {
	data := testPNG(t, 800, 600)
	res, err := Process(data, "image/png")
	if err != nil {
		t.Fatalf("valid PNG rejected: %v", err)
	}
	if res.Width != 800 || res.Height != 600 {
		t.Fatalf("unexpected dims %dx%d", res.Width, res.Height)
	}
	if len(res.Image) == 0 || len(res.Thumb) == 0 {
		t.Fatal("empty processed output")
	}
	// Output must not contain metadata markers.
	if bytes.Contains(res.Image, []byte("Exif")) {
		t.Error("output contains Exif marker")
	}
}

func TestProcessCorrupt(t *testing.T) {
	if _, err := Process([]byte("not an image at all"), "image/png"); err == nil {
		t.Error("corrupt file should be rejected")
	}
	if _, err := Process([]byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A, 1, 2, 3}, "image/png"); err == nil {
		t.Error("truncated PNG should be rejected")
	}
}

func TestProcessWrongMIME(t *testing.T) {
	data := testPNG(t, 10, 10)
	if _, err := Process(data, "image/jpeg"); err == nil {
		t.Error("declared JPEG for a PNG file should be rejected")
	}
	if _, err := Process(data, "application/pdf"); err == nil {
		t.Error("declared PDF should be rejected")
	}
}

func TestProcessOversized(t *testing.T) {
	if _, err := Process(make([]byte, MaxUploadBytes+1), "image/png"); err == nil {
		t.Error("oversized upload should be rejected")
	}
}

// TestProcessDecompressionBomb crafts a PNG whose IHDR claims 10000x5000
// (50 MP) so the pixel-count guard fires before any full decode.
func TestProcessDecompressionBomb(t *testing.T) {
	var buf bytes.Buffer
	buf.Write([]byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A})
	// IHDR chunk: length 13, type IHDR, width 10000, height 5000.
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], 10000)
	binary.BigEndian.PutUint32(ihdr[4:8], 5000)
	ihdr[8] = 8 // bit depth
	ihdr[9] = 2 // colour type RGB
	var chunk bytes.Buffer
	_ = binary.Write(&chunk, binary.BigEndian, uint32(13))
	chunk.Write([]byte("IHDR"))
	chunk.Write(ihdr)
	crc := crc32.NewIEEE()
	crc.Write([]byte("IHDR"))
	crc.Write(ihdr)
	_ = binary.Write(&chunk, binary.BigEndian, crc.Sum32())
	buf.Write(chunk.Bytes())
	if _, err := Process(buf.Bytes(), "image/png"); err != ErrTooManyPx {
		t.Fatalf("expected ErrTooManyPx, got %v", err)
	}
}

// TestProcessStripsEXIF builds a JPEG with an APP1 Exif segment and
// asserts the processed output has no Exif marker.
func TestProcessStripsEXIF(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 40, 30))
	var raw bytes.Buffer
	if err := jpeg.Encode(&raw, img, nil); err != nil {
		t.Fatal(err)
	}
	jpegBytes := raw.Bytes()
	// Insert an APP1 (0xFFE1) Exif segment right after SOI (FF D8).
	exifPayload := []byte("Exif\x00\x00FAKE-GPS-DATA-HERE")
	segment := []byte{0xFF, 0xE1, byte((len(exifPayload) + 2) >> 8), byte((len(exifPayload) + 2) & 0xFF)}
	segment = append(segment, exifPayload...)
	withEXIF := append(append([]byte{jpegBytes[0], jpegBytes[1]}, segment...), jpegBytes[2:]...)
	if !bytes.Contains(withEXIF, []byte("Exif")) {
		t.Fatal("test setup: EXIF segment missing")
	}
	res, err := Process(withEXIF, "image/jpeg")
	if err != nil {
		t.Fatalf("JPEG with EXIF rejected: %v", err)
	}
	if bytes.Contains(res.Image, []byte("Exif")) || bytes.Contains(res.Image, []byte("FAKE-GPS")) {
		t.Error("processed output still contains EXIF data")
	}
}

func TestSniffFormat(t *testing.T) {
	if got := SniffFormat([]byte{0xFF, 0xD8, 0xFF, 0xE0}); got != "jpeg" {
		t.Errorf("jpeg sniff: %q", got)
	}
	if got := SniffFormat(testPNG(t, 2, 2)); got != "png" {
		t.Errorf("png sniff: %q", got)
	}
	if got := SniffFormat([]byte("RIFF\x00\x00\x00\x00WEBPVP8 ")); got != "webp" {
		t.Errorf("webp sniff: %q", got)
	}
	if got := SniffFormat([]byte("hello")); got != "" {
		t.Errorf("unknown sniff: %q", got)
	}
}
