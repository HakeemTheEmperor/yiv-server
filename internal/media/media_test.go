package media

import (
	"bytes"
	"image"
	"image/jpeg"
	"testing"
)

// jpegWithExif encodes a wxh JPEG and injects an APP1 Exif segment (as a phone
// would, carrying GPS) right after the SOI marker.
func jpegWithExif(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatalf("encode base jpeg: %v", err)
	}
	base := buf.Bytes()

	payload := append([]byte("Exif\x00\x00"), []byte("II*\x00GPS-latitude-and-longitude-here")...)
	segLen := len(payload) + 2
	app1 := []byte{0xFF, 0xE1, byte(segLen >> 8), byte(segLen & 0xFF)}
	app1 = append(app1, payload...)

	out := make([]byte, 0, len(base)+len(app1))
	out = append(out, base[:2]...) // SOI
	out = append(out, app1...)     // injected APP1 Exif
	out = append(out, base[2:]...) // the rest
	return out
}

func TestProcessStripsJPEGExif(t *testing.T) {
	in := jpegWithExif(t, 120, 80)
	if !bytes.Contains(in, []byte("Exif\x00\x00")) {
		t.Fatal("test fixture should contain an Exif segment")
	}

	got, err := Process(in)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	if got.ContentType != "image/jpeg" {
		t.Errorf("contentType = %q, want image/jpeg", got.ContentType)
	}
	if got.Width != 120 || got.Height != 80 {
		t.Errorf("dimensions = %dx%d, want 120x80", got.Width, got.Height)
	}
	if bytes.Contains(got.Data, []byte("Exif\x00\x00")) {
		t.Error("Exif segment was not stripped")
	}
	if bytes.Contains(got.Data, []byte("GPS-latitude")) {
		t.Error("GPS payload survived stripping")
	}
	// The stripped output must still be a valid, same-size JPEG.
	cfg, format, err := image.DecodeConfig(bytes.NewReader(got.Data))
	if err != nil || format != "jpeg" {
		t.Fatalf("stripped output is not valid jpeg: format=%q err=%v", format, err)
	}
	if cfg.Width != 120 || cfg.Height != 80 {
		t.Errorf("stripped dimensions = %dx%d, want 120x80", cfg.Width, cfg.Height)
	}
}

func TestProcessRejectsOversize(t *testing.T) {
	_, err := Process(make([]byte, MaxBytes+1))
	if err != ErrTooLarge {
		t.Errorf("error = %v, want ErrTooLarge", err)
	}
}

func TestProcessRejectsUnsupported(t *testing.T) {
	_, err := Process([]byte("GIF89a this is not a supported image"))
	if err != ErrUnsupported {
		t.Errorf("error = %v, want ErrUnsupported", err)
	}
}
