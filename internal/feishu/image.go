package feishu

import (
	"bytes"
	"encoding/binary"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"net/http"
)

const maxImageBytes = 10_000_000

// Choose the route before uploading. Never retry a failed image as a file.
// Inspect only the snapshot's headers, without decoding pixels or GIF frames.
func inlineImage(data []byte) bool {
	if len(data) > maxImageBytes {
		return false
	}
	switch http.DetectContentType(data) {
	case "image/png", "image/jpeg", "image/gif":
		cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
		limit := 12000
		if format == "gif" {
			limit = 2000
		}
		return err == nil && cfg.Width > 0 && cfg.Height > 0 && cfg.Width <= limit && cfg.Height <= limit
	case "image/webp":
		return len(data) >= 20 && (data[15] == ' ' || data[15] == 'L' || data[15] == 'X')
	case "image/bmp":
		// A two-byte BM signature alone also matches ordinary text.
		return len(data) >= 26 && int(binary.LittleEndian.Uint32(data[2:6])) == len(data)
	case "image/x-icon":
		return len(data) >= 22 && data[2] == 1 && binary.LittleEndian.Uint16(data[4:6]) > 0
	}
	return false
}
