// Package media validates and sanitises uploaded images (decisions/0011): it
// enforces the type/size limits, strips metadata (phone GPS lives in EXIF) in a
// format-preserving way, and reads the pixel dimensions. It depends on nothing
// else in the module.
package media

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"

	// Decoders, registered for image.DecodeConfig (dimensions + format sniff).
	_ "image/jpeg"
	_ "image/png"

	_ "golang.org/x/image/webp"
)

// Limits (v1 defaults, decisions/0011).
const (
	MaxBytes     = 10 << 20 // 10 MB per image
	MaxPerRecord = 12        // images per record
)

var (
	// ErrTooLarge is returned when the upload exceeds MaxBytes.
	ErrTooLarge = errors.New("media: image exceeds 10 MB")
	// ErrUnsupported is returned for anything but JPEG, PNG, or WebP.
	ErrUnsupported = errors.New("media: unsupported type — JPEG, PNG, and WebP only")
)

// Image is a validated, metadata-stripped image ready to store.
type Image struct {
	ContentType string // image/jpeg | image/png | image/webp
	Width       int
	Height      int
	Data        []byte // same format, pixels untouched, EXIF/XMP removed
}

// contentTypeFor maps a decoded format name to its MIME type.
var contentTypeFor = map[string]string{
	"jpeg": "image/jpeg",
	"png":  "image/png",
	"webp": "image/webp",
}

// Process validates data against the type and size limits, strips metadata, and
// returns the sanitised image with its dimensions. The size check runs first,
// so oversize junk never reaches the decoder.
func Process(data []byte) (*Image, error) {
	if len(data) > MaxBytes {
		return nil, ErrTooLarge
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, ErrUnsupported
	}
	ct, ok := contentTypeFor[format]
	if !ok {
		return nil, ErrUnsupported
	}

	var stripped []byte
	switch format {
	case "jpeg":
		stripped = stripJPEG(data)
	case "png":
		stripped = stripPNGChunks(data)
	case "webp":
		stripped = stripWebPChunks(data)
	default:
		return nil, ErrUnsupported
	}

	return &Image{ContentType: ct, Width: cfg.Width, Height: cfg.Height, Data: stripped}, nil
}

// Ext returns the canonical file extension for a processed image's content type.
func (im *Image) Ext() string {
	switch im.ContentType {
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	default:
		return ".jpg"
	}
}

// --- format-preserving metadata strippers -----------------------------------

// stripJPEG drops APP1 Exif and APP1 XMP segments, leaving the pixels and other
// segments (e.g. APP2 ICC) untouched. On any parse surprise it returns the
// input unchanged rather than corrupting the file.
func stripJPEG(data []byte) []byte {
	if len(data) < 2 || data[0] != 0xFF || data[1] != 0xD8 {
		return data
	}
	out := make([]byte, 0, len(data))
	out = append(out, 0xFF, 0xD8) // SOI
	i := 2
	for i+1 < len(data) {
		if data[i] != 0xFF {
			return data // not at a marker boundary; bail safely
		}
		marker := data[i+1]
		if marker == 0xD9 { // EOI
			out = append(out, data[i:]...)
			return out
		}
		if marker == 0xDA { // SOS — entropy-coded data runs to EOI; copy the rest
			out = append(out, data[i:]...)
			return out
		}
		if i+4 > len(data) {
			return data
		}
		segLen := int(binary.BigEndian.Uint16(data[i+2 : i+4]))
		segEnd := i + 2 + segLen
		if segLen < 2 || segEnd > len(data) {
			return data
		}
		payload := data[i+4 : segEnd]
		if marker == 0xE1 && (hasPrefix(payload, exifPrefix) || hasPrefix(payload, xmpPrefix)) {
			// drop this APP1 segment
		} else {
			out = append(out, data[i:segEnd]...)
		}
		i = segEnd
	}
	return out
}

var (
	exifPrefix = []byte("Exif\x00\x00")
	xmpPrefix  = []byte("http://ns.adobe.com/xap/1.0/\x00")
)

func hasPrefix(b, prefix []byte) bool { return bytes.HasPrefix(b, prefix) }

// stripPNGChunks removes ancillary metadata chunks (eXIf, tEXt, iTXt, zTXt,
// tIME), keeping critical and colour chunks. Returns the input unchanged on a
// parse surprise.
func stripPNGChunks(data []byte) []byte {
	const sigLen = 8
	if len(data) < sigLen {
		return data
	}
	drop := map[string]bool{"eXIf": true, "tEXt": true, "iTXt": true, "zTXt": true, "tIME": true}
	out := make([]byte, 0, len(data))
	out = append(out, data[:sigLen]...)
	i := sigLen
	for i+8 <= len(data) {
		length := int(binary.BigEndian.Uint32(data[i : i+4]))
		typ := string(data[i+4 : i+8])
		chunkEnd := i + 12 + length // length + type(4) + data + crc(4)
		if length < 0 || chunkEnd > len(data) {
			return data
		}
		if !drop[typ] {
			out = append(out, data[i:chunkEnd]...)
		}
		i = chunkEnd
		if typ == "IEND" {
			break
		}
	}
	return out
}

// stripWebPChunks removes EXIF and XMP chunks from a RIFF/WebP container and
// fixes the RIFF size. Returns the input unchanged on a parse surprise.
func stripWebPChunks(data []byte) []byte {
	if len(data) < 12 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
		return data
	}
	out := make([]byte, 0, len(data))
	out = append(out, data[0:12]...) // RIFF + size (fixed up at the end) + WEBP
	i := 12
	for i+8 <= len(data) {
		fourcc := string(data[i : i+4])
		size := int(binary.LittleEndian.Uint32(data[i+4 : i+8]))
		padded := size + (size & 1) // chunks are padded to an even length
		chunkEnd := i + 8 + padded
		if size < 0 || chunkEnd > len(data) {
			return data
		}
		if fourcc != "EXIF" && fourcc != "XMP " {
			out = append(out, data[i:chunkEnd]...)
		}
		i = chunkEnd
	}
	// RIFF chunk size = total bytes after the 8-byte RIFF header.
	binary.LittleEndian.PutUint32(out[4:8], uint32(len(out)-8))
	return out
}
